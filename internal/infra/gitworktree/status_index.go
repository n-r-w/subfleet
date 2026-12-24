package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// Index flags and entry modes interpreted by the removal preview.
const (
	indexFlags = "-v"
	indexStage = "--stage"
	skipFlag   = 'S'
	linkMode   = "120000"
	gitlink    = "160000"
	execMode   = "100755"
)

// inspectStatusIndex validates tracked paths before status and detects edits Git's index flags can hide.
func (s *Service) inspectStatusIndex(ctx context.Context, root string) (map[string]struct{}, error) {
	out, err := gitAt(ctx, localTimeout, root, listFiles, zeroTerminated, indexFlags, indexStage, endOptions)
	if err != nil {
		return nil, err
	}
	hidden := make(map[string]struct{})
	var missingSkipped []string
	for record := range strings.SplitSeq(out, "\x00") {
		if record == "" {
			continue
		}
		meta, path, ok := strings.Cut(record, "\t")
		if !ok || s.statusPathDenied(root, path) {
			return nil, workspace.ErrWorktreeStatusRestricted
		}
		fields := strings.Fields(meta)
		const fieldCount = 4
		if len(fields) != fieldCount || len(fields[0]) != 1 {
			return nil, errors.New("malformed Git index record")
		}
		flag := rune(fields[0][0])
		skip := unicode.ToUpper(flag) == skipFlag
		if !skip && !unicode.IsLower(flag) {
			continue
		}
		changed, compareErr := s.hiddenTrackedChange(ctx, root, path, fields[1], fields[2])
		if errors.Is(compareErr, fs.ErrNotExist) {
			if skip {
				missingSkipped = append(missingSkipped, path)
				continue
			}
			changed, compareErr = true, nil
		}
		if compareErr != nil {
			return nil, compareErr
		}
		if changed {
			hidden[path] = struct{}{}
		}
	}
	return hidden, addMissingTrackedPaths(ctx, root, missingSkipped, hidden)
}

// hiddenTrackedChange compares the live file to the index using Git's checkout filters for ordinary files.
func (s *Service) hiddenTrackedChange(
	ctx context.Context, root, path, mode, indexedOID string,
) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	full := filepath.Join(root, path)
	info, err := os.Lstat(full)
	if err != nil {
		return false, err
	}
	// Never read through an intermediate link or a newly denied physical path.
	parent, err := filepath.EvalSymlinks(filepath.Dir(full))
	if err != nil {
		return false, err
	}
	if parent != filepath.Dir(full) || s.files.IsDenied(filepath.Join(parent, filepath.Base(full))) {
		return false, workspace.ErrWorktreeStatusRestricted
	}
	return compareFlaggedBlob(ctx, root, path, mode, indexedOID, info.Mode())
}

// compareFlaggedBlob checks type, executable bit and filtered content against the flagged index entry.
func compareFlaggedBlob(ctx context.Context, root, path, mode, indexedOID string, fileMode fs.FileMode) (bool, error) {
	if mode == gitlink {
		// Git skipped this populated gitlink; refuse to assert cleanliness without submodule status.
		return false, fmt.Errorf("%w: index flags hide submodule %q", workspace.ErrWorktreeStatusRestricted, path)
	}
	if mode == linkMode && fileMode&os.ModeSymlink != 0 {
		target, err := os.Readlink(filepath.Join(root, path))
		if err != nil {
			return false, err
		}
		const catFile, blob = "cat-file", "blob"
		stored, err := gitAt(ctx, localTimeout, root, catFile, blob, indexedOID)
		return target != stored, err
	}
	if mode == linkMode || !fileMode.IsRegular() {
		return true, nil
	}
	if (mode == execMode) != (fileMode&0o100 != 0) {
		const coreFileMode = "core.filemode"
		if enabled, err := gitConfigBool(ctx, root, coreFileMode); err != nil || enabled {
			return enabled, err
		}
	}
	const hashObject = "hash-object"
	observed, err := gitAt(ctx, localTimeout, root, hashObject, endOptions, path)
	return stripLineEnding(observed) != indexedOID, err
}

// addMissingTrackedPaths counts skipped deletions only if Git's sparse rules expect them on disk.
func addMissingTrackedPaths(ctx context.Context, root string, paths []string, hidden map[string]struct{}) error {
	if len(paths) == 0 {
		return nil
	}
	const sparseCheckout, checkRules, sparseCheckoutKey = "sparse-checkout", "check-rules", "core.sparseCheckout"
	enabled, err := gitConfigBool(ctx, root, sparseCheckoutKey)
	if err != nil {
		return err
	}
	if !enabled {
		for _, path := range paths {
			hidden[path] = struct{}{}
		}
		return nil
	}
	input := strings.NewReader(strings.Join(paths, "\x00") + "\x00")
	matched, err := runGitInput(ctx, localTimeout, []string{gitChangeDirectory, root},
		[]string{sparseCheckout, checkRules, zeroTerminated}, input)
	if err != nil {
		return err
	}
	for path := range strings.SplitSeq(matched, "\x00") {
		if path != "" {
			hidden[path] = struct{}{}
		}
	}
	return nil
}

// gitConfigBool resolves an effective Git boolean setting, defaulting to false when absent.
func gitConfigBool(ctx context.Context, root, key string) (bool, error) {
	const boolOption = "--bool"
	out, err := gitAt(ctx, localTimeout, root, configCommand, boolOption, configGet, key)
	if gitExit(err, 1) {
		return false, nil
	}
	return stripLineEnding(out) == gitTrue, err
}
