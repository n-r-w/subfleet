package hostfile

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"syscall"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// Temporary file naming constants for same-directory atomic replacement inside an os.Root.
const (
	rootTempPrefix      = ".subfleet-save-"
	rootTempRandomBytes = 8
	rootTempAttempts    = 16
)

// VerifiedTarget describes the re-verified replacement destination observed under the shared write lock.
type VerifiedTarget struct {
	// RelPath is the current slash-relative target path inside ReplaceRequest.Root when MovedDir is false.
	RelPath string
	// Info holds the re-verified filesystem metadata of the current target.
	Info os.FileInfo
	// ResolvedPath is the canonical physical path of the target on disk.
	ResolvedPath string
	// MovedDir reports that symlink resolution moved the target outside ReplaceRequest.Root,
	// requiring conflict reporting after target eligibility validation.
	MovedDir bool
}

// ReplaceRequest defines one conditional, eligibility-checked atomic replacement inside an admitted os.Root.
type ReplaceRequest struct {
	// Root confines staging, target verification, chmod, and atomic rename to one admitted directory tree.
	Root *os.Root
	// RelPath is the initial slash-relative path of the target inside Root.
	RelPath string
	// InitialResolvedPath is the canonical target path observed before taking the write lock.
	InitialResolvedPath string
	// InitialPerm holds the target permission bits observed before taking the write lock.
	InitialPerm os.FileMode
	// InitialSize is the target byte size observed before taking the write lock.
	InitialSize int64
	// Content holds the exact validated replacement bytes.
	Content []byte
	// ExpectedHash is the lowercase hex SHA-256 expected on disk before replacement.
	ExpectedHash string
	// Policy constrains target size and scope-specific format eligibility under the write lock.
	Policy webfile.WriteTargetPolicy
	// Reverify re-checks path admission and metadata under the shared write lock before reading the target.
	Reverify func() (VerifiedTarget, error)
	// MapError translates filesystem errors into webfile write sentinels.
	MapError func(error) error
}

// HashBytes computes the lowercase hex SHA-256 digest of data.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// WriteHostFile enforces host path policy across symlink hops, validates target eligibility and expectedHash,
// and atomically replaces the resolved regular target file.
func (s *Service) WriteHostFile(
	ctx context.Context,
	targetPath string,
	content []byte,
	expectedHash string,
	policy webfile.WriteTargetPolicy,
) (_ webfile.WriteOutcome, err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return webfile.WriteOutcome{}, ctxErr
	}
	resolved, info, err := s.ResolvePath(targetPath)
	if err != nil {
		return webfile.WriteOutcome{}, err
	}
	if !info.Mode().IsRegular() {
		return webfile.WriteOutcome{}, webfile.ErrNonRegular
	}

	parentDir := filepath.Dir(resolved)
	parentRoot, err := os.OpenRoot(parentDir)
	if err != nil {
		return webfile.WriteOutcome{}, hostError(err)
	}
	defer func() { err = errors.Join(err, parentRoot.Close()) }()

	return s.ReplaceInRoot(ctx, ReplaceRequest{
		Root:                parentRoot,
		RelPath:             filepath.Base(resolved),
		InitialResolvedPath: resolved,
		InitialPerm:         info.Mode().Perm(),
		InitialSize:         info.Size(),
		Content:             content,
		ExpectedHash:        expectedHash,
		Policy:              policy,
		Reverify: func() (VerifiedTarget, error) {
			currentPath, currentInfo, resolveErr := s.ResolvePath(targetPath)
			if resolveErr != nil {
				return VerifiedTarget{}, resolveErr
			}
			movedDir := filepath.Dir(currentPath) != parentDir
			rel := ""
			if !movedDir {
				rel = filepath.Base(currentPath)
			}
			return VerifiedTarget{
				RelPath:      rel,
				Info:         currentInfo,
				ResolvedPath: currentPath,
				MovedDir:     movedDir,
			}, nil
		},
		MapError: hostError,
	})
}

// ReplaceInRoot stages replacement bytes beside the target, serializes target eligibility validation
// and SHA-256 comparison under the shared write mutex, preserves permissions, and renames atomically.
func (s *Service) ReplaceInRoot(ctx context.Context, req ReplaceRequest) (webfile.WriteOutcome, error) {
	if err := ctx.Err(); err != nil {
		return webfile.WriteOutcome{}, err
	}
	if req.Policy.MaxTargetBytes <= 0 {
		return webfile.WriteOutcome{}, webfile.ErrInvalidPath
	}
	if req.Policy.AllowTarget != nil && !req.Policy.AllowTarget(req.InitialResolvedPath) {
		return webfile.WriteOutcome{}, webfile.ErrBinaryFile
	}
	if req.InitialSize > req.Policy.MaxTargetBytes {
		return webfile.WriteOutcome{}, webfile.ErrFileTooLarge
	}

	// Stage the complete replacement beside the target inside Root before taking the shared write lock.
	tmpRel, err := stageRootTempFile(req.Root, path.Dir(req.RelPath), req.Content, req.InitialPerm)
	if err != nil {
		return webfile.WriteOutcome{}, req.MapError(err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = req.Root.Remove(tmpRel)
		}
	}()

	resolvedPath, err := s.commitInRoot(ctx, req, tmpRel, &committed)
	if err != nil {
		return webfile.WriteOutcome{}, err
	}
	return webfile.WriteOutcome{
		ContentHash:  HashBytes(req.Content),
		Size:         int64(len(req.Content)),
		ResolvedPath: resolvedPath,
	}, nil
}

// commitInRoot runs the serialized re-verification, bounded target eligibility check, digest match,
// permission sync, and atomic rename inside the shared write mutex.
func (s *Service) commitInRoot(
	ctx context.Context,
	req ReplaceRequest,
	tmpRel string,
	committed *bool,
) (string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if err := ctx.Err(); err != nil {
		return "", err
	}
	target, err := req.Reverify()
	if err != nil {
		return "", err
	}
	if !target.Info.Mode().IsRegular() {
		return "", webfile.ErrNonRegular
	}
	if req.Policy.AllowTarget != nil && !req.Policy.AllowTarget(target.ResolvedPath) {
		return "", webfile.ErrBinaryFile
	}
	if target.Info.Size() > req.Policy.MaxTargetBytes {
		return "", webfile.ErrFileTooLarge
	}

	// Validate bounded target bytes before comparing expectedHash so ineligible files never report conflict.
	currentHash, err := readAndHashEligibleTarget(req.Root, target, req.Policy.MaxTargetBytes, req.MapError)
	if err != nil {
		return "", err
	}
	if currentHash != req.ExpectedHash || target.MovedDir {
		return "", &webfile.ConflictError{CurrentHash: currentHash}
	}
	if currentPerm := target.Info.Mode().Perm(); currentPerm != req.InitialPerm {
		if chmodErr := req.Root.Chmod(tmpRel, currentPerm); chmodErr != nil {
			return "", req.MapError(chmodErr)
		}
	}
	if renameErr := req.Root.Rename(tmpRel, target.RelPath); renameErr != nil {
		return "", req.MapError(renameErr)
	}
	*committed = true
	return target.ResolvedPath, nil
}

// readAndHashEligibleTarget opens the verified regular file without following a swapped leaf,
// reads at most limit+1 bytes, rejects oversized or non-UTF-8/NUL targets, and returns its SHA-256 digest.
func readAndHashEligibleTarget(
	root *os.Root,
	target VerifiedTarget,
	limit int64,
	mapErr func(error) error,
) (string, error) {
	const flags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	var f *os.File
	var err error
	if target.MovedDir {
		f, err = os.OpenFile(target.ResolvedPath, flags, 0)
	} else {
		f, err = root.OpenFile(target.RelPath, flags, 0)
	}
	if err != nil {
		return "", mapErr(err)
	}
	info, statErr := f.Stat()
	if statErr != nil {
		return "", mapErr(errors.Join(statErr, f.Close()))
	}
	if !info.Mode().IsRegular() {
		return "", errors.Join(webfile.ErrNonRegular, f.Close())
	}
	if info.Size() > limit {
		return "", errors.Join(webfile.ErrFileTooLarge, f.Close())
	}
	data, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if joinErr := errors.Join(readErr, closeErr); joinErr != nil {
		return "", mapErr(joinErr)
	}
	if int64(len(data)) > limit {
		return "", webfile.ErrFileTooLarge
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return "", webfile.ErrBinaryFile
	}
	return HashBytes(data), nil
}

// stageRootTempFile creates and writes a unique sibling temp file inside root preserving exact permissions.
func stageRootTempFile(root *os.Root, parentRel string, content []byte, perm os.FileMode) (string, error) {
	var raw [rootTempRandomBytes]byte
	for range rootTempAttempts {
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		name := rootTempPrefix + hex.EncodeToString(raw[:])
		rel := name
		if parentRel != "." && parentRel != "" {
			rel = parentRel + "/" + name
		}
		tmp, err := root.OpenFile(rel, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		cleanup := func(cause error) (string, error) {
			return "", errors.Join(cause, tmp.Close(), root.Remove(rel))
		}
		if _, err = tmp.Write(content); err != nil {
			return cleanup(err)
		}
		if err = tmp.Chmod(perm); err != nil {
			return cleanup(err)
		}
		if err = tmp.Close(); err != nil {
			return "", errors.Join(err, root.Remove(rel))
		}
		return rel, nil
	}
	return "", os.ErrExist
}
