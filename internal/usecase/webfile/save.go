package webfile

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// diffSaveLimitMessage explains the 1 MiB diff editing cap and points users to FileViewer for larger files up to 2 MiB.
const diffSaveLimitMessage = "diff edits are limited to 1 MiB; open the file in FileViewer to edit files up to 2 MiB"

// SaveFile re-verifies grant provenance, atomically replaces the target file, and builds the acknowledged
// FileInspectView directly from admitted grant metadata and the committed WriteOutcome without re-reading disk.
func (s *Service) SaveFile(ctx context.Context, cmd web.SaveFileCommand) (web.FileInspectView, error) {
	key, ok := s.grants.lookup(cmd.Token)
	if !ok || key.readOnly() {
		return web.FileInspectView{}, web.ErrFileGrantInvalid
	}
	if strings.TrimSpace(cmd.ExpectedHash) == "" {
		return web.FileInspectView{}, web.ErrBrowserInvalidInput
	}
	content := []byte(cmd.Content)
	if len(content) > maxTextPreviewBytes {
		return web.FileInspectView{}, fmt.Errorf(
			"%w: exceeds %d bytes",
			web.ErrFilePayloadTooLarge,
			maxTextPreviewBytes,
		)
	}
	if !validTextBytes(content) {
		return web.FileInspectView{}, web.ErrFileInvalidContent
	}

	var outcome WriteOutcome
	var err error
	switch key.admission {
	case grantAdmissionProject:
		outcome, err = s.saveProjectGrant(ctx, key, content, cmd.ExpectedHash)
	case grantAdmissionReview:
		outcome, err = s.saveReviewGrant(ctx, key, content, cmd.ExpectedHash)
	case grantAdmissionHost:
		outcome, err = s.saveHostGrant(ctx, key, content, cmd.ExpectedHash)
	default:
		return web.FileInspectView{}, web.ErrFileGrantInvalid
	}
	if err != nil {
		return web.FileInspectView{}, err
	}

	resolvedPath := cmp.Or(outcome.ResolvedPath, key.path)
	format := classify(key.path, resolvedPath)
	if format.isSource() && format.media == fallbackMedia {
		format.media = textMedia
	}
	source := sourceSnapshot{
		path:   resolvedPath,
		size:   outcome.Size,
		format: format,
		data:   content,
	}
	return s.buildInspectView(cmd.Token, key, source, mo.Some(outcome.ContentHash)), nil
}

// SaveCheckoutFile validates a checkout-relative working-tree save and replaces the file atomically under root.
func (s *Service) SaveCheckoutFile(
	ctx context.Context,
	root, relPath string,
	content []byte,
	expectedHash string,
) (workbench.SavedFile, error) {
	if strings.TrimSpace(expectedHash) == "" {
		return workbench.SavedFile{}, web.ErrBrowserInvalidInput
	}
	if len(content) > review.MaxPreviewBlobBytes {
		return workbench.SavedFile{}, fmt.Errorf("%w: %s", web.ErrFilePayloadTooLarge, diffSaveLimitMessage)
	}
	if !validTextBytes(content) {
		return workbench.SavedFile{}, web.ErrFileInvalidContent
	}
	policy := WriteTargetPolicy{
		MaxTargetBytes: review.MaxPreviewBlobBytes,
		AllowTarget:    nil,
	}
	outcome, err := s.projectWriter.WriteProjectFile(ctx, root, relPath, content, expectedHash, policy)
	if err != nil {
		return workbench.SavedFile{}, mapCheckoutWriteError(err)
	}
	return workbench.SavedFile{
		ContentHash: outcome.ContentHash,
		Size:        outcome.Size,
	}, nil
}

// saveReviewGrant verifies the live task or session checkout before a rooted write.
func (s *Service) saveReviewGrant(
	ctx context.Context,
	key grantKey,
	content []byte,
	expectedHash string,
) (WriteOutcome, error) {
	err := s.checkouts.VerifyFileRoot(ctx, key.reviewCheckout())
	switch {
	case err == nil:
		return s.writeRootedGrant(ctx, key, content, expectedHash)
	case errors.Is(err, review.ErrStale),
		errors.Is(err, review.ErrNotRepository),
		errors.Is(err, review.ErrMissingDirectory):
		return WriteOutcome{}, errors.Join(workspace.ErrStaleCheckout, err)
	case errors.Is(err, review.ErrUnknownSession),
		errors.Is(err, review.ErrUnknownTask),
		errors.Is(err, review.ErrUnknownDirectory):
		return WriteOutcome{}, errors.Join(web.ErrFileGrantInvalid, err)
	case errors.Is(err, review.ErrProtected):
		return WriteOutcome{}, errors.Join(web.ErrFileProtectedPath, err)
	default:
		return WriteOutcome{}, err
	}
}

// saveProjectGrant re-verifies the project checkout binding before writing through the rooted project writer.
func (s *Service) saveProjectGrant(
	ctx context.Context,
	key grantKey,
	content []byte,
	expectedHash string,
) (WriteOutcome, error) {
	if err := s.verifyProjectGrant(ctx, key); err != nil {
		return WriteOutcome{}, projectSaveAdmissionError(key, err)
	}
	return s.writeRootedGrant(ctx, key, content, expectedHash)
}

// writeRootedGrant confines an authorized replacement to the original checkout and relative path.
func (s *Service) writeRootedGrant(
	ctx context.Context,
	key grantKey,
	content []byte,
	expectedHash string,
) (WriteOutcome, error) {
	outcome, err := s.projectWriter.WriteProjectFile(
		ctx,
		key.root,
		key.relativePath,
		content,
		expectedHash,
		grantWriteTargetPolicy(key.path),
	)
	if err != nil {
		return WriteOutcome{}, saveGrantError(key, err)
	}
	return outcome, nil
}

// saveHostGrant checks lexical host denial policy before delegating to the host atomic writer.
func (s *Service) saveHostGrant(
	ctx context.Context,
	key grantKey,
	content []byte,
	expectedHash string,
) (WriteOutcome, error) {
	if s.reader.IsDenied(key.path) {
		return WriteOutcome{}, web.ErrFileProtectedPath
	}
	outcome, err := s.hostWriter.WriteHostFile(
		ctx,
		key.path,
		content,
		expectedHash,
		grantWriteTargetPolicy(key.path),
	)
	if err != nil {
		return WriteOutcome{}, saveGrantError(key, err)
	}
	return outcome, nil
}

// grantWriteTargetPolicy enforces the 2 MiB grant ceiling and rejects non-source media targets
// on both the granted path and the canonical resolved path.
func grantWriteTargetPolicy(grantPath string) WriteTargetPolicy {
	return WriteTargetPolicy{
		MaxTargetBytes: maxTextPreviewBytes,
		AllowTarget: func(resolvedPath string) bool {
			return classify(grantPath, resolvedPath).isSource() && classify(resolvedPath, resolvedPath).isSource()
		},
	}
}

// validTextBytes verifies UTF-8 encoding without embedded NUL bytes.
func validTextBytes(data []byte) bool {
	return utf8.Valid(data) && bytes.IndexByte(data, 0) < 0
}

// projectSaveAdmissionError maps re-verification failures for a project-scoped grant save.
func projectSaveAdmissionError(key grantKey, err error) error {
	switch {
	case errors.Is(err, review.ErrProtected),
		errors.Is(err, ErrDenied),
		errors.Is(err, workspace.ErrWorkingDirectoryProtected):
		return web.ErrFileProtectedPath
	case errors.Is(err, review.ErrStale),
		errors.Is(err, review.ErrNotRepository),
		errors.Is(err, workspace.ErrNotGitProject):
		return errors.Join(workspace.ErrStaleCheckout, err)
	case errors.Is(err, review.ErrMissingDirectory):
		return errors.Join(workspace.ErrMissingWorkingDirectory, err)
	case errors.Is(err, workspace.ErrStaleCheckout):
		return err
	case errors.Is(err, workspace.ErrMissingWorkingDirectory):
		return err
	case errors.Is(err, web.ErrUnknownSession),
		errors.Is(err, review.ErrUnknownSession),
		errors.Is(err, review.ErrUnknownTask):
		return err
	case errors.Is(err, web.ErrUnknownProject),
		errors.Is(err, workspace.ErrProjectNotFound),
		errors.Is(err, web.ErrUnknownWorktree),
		errors.Is(err, workspace.ErrWorktreeNotFound),
		errors.Is(err, web.ErrUnknownTask),
		errors.Is(err, chat.ErrUnknown):
		return web.ErrFileGrantInvalid
	case errors.Is(err, ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return key.hostError(ErrNotFound)
	case errors.Is(err, ErrPermission), errors.Is(err, fs.ErrPermission):
		return key.hostError(ErrPermission)
	case errors.Is(err, ErrNonRegular):
		return key.hostError(ErrNonRegular)
	default:
		return err
	}
}

// saveGrantError maps writer errors into controller file-save errors while preserving
// conflict hashes and policy privacy.
func saveGrantError(key grantKey, err error) error {
	if conflict, ok := errors.AsType[*ConflictError](err); ok {
		return &web.FileConflictError{
			CurrentHash: conflict.CurrentHash,
			Message:     conflict.Error(),
		}
	}
	switch {
	case errors.Is(err, ErrDenied):
		return web.ErrFileProtectedPath
	case errors.Is(err, ErrInvalidPath):
		return errors.Join(web.ErrBrowserInvalidInput, err)
	case errors.Is(err, ErrFileTooLarge):
		return errors.Join(web.ErrFileTooLarge, err)
	case errors.Is(err, ErrBinaryFile):
		return errors.Join(web.ErrBinaryFile, err)
	default:
		return key.hostError(err)
	}
}

// mapCheckoutWriteError translates rooted project writer failures into DiffView save error sentinels.
func mapCheckoutWriteError(err error) error {
	if conflict, ok := errors.AsType[*ConflictError](err); ok {
		return &web.FileConflictError{
			CurrentHash: conflict.CurrentHash,
			Message:     conflict.Error(),
		}
	}
	switch {
	case errors.Is(err, ErrDenied):
		return review.ErrProtected
	case errors.Is(err, ErrInvalidPath):
		return errors.Join(web.ErrBrowserInvalidInput, err)
	case errors.Is(err, ErrNotFound):
		return errors.Join(web.ErrFileNotFound, err)
	case errors.Is(err, ErrPermission):
		return errors.Join(web.ErrFilePermissionDenied, err)
	case errors.Is(err, ErrNonRegular):
		return errors.Join(web.ErrFileNonRegular, err)
	case errors.Is(err, ErrFileTooLarge):
		return errors.Join(web.ErrFileTooLarge, err)
	case errors.Is(err, ErrBinaryFile):
		return errors.Join(web.ErrBinaryFile, err)
	default:
		return err
	}
}
