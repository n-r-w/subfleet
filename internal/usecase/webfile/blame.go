package webfile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// CheckFileBlameStatus validates the grant and checks Git eligibility.
func (s *Service) CheckFileBlameStatus(ctx context.Context, token string) (web.FileBlameStatusView, error) {
	key, source, err := s.openBlameSource(ctx, token)
	if err != nil {
		return web.FileBlameStatusView{}, err
	}
	status, err := s.blame.CheckBlameAvailability(ctx, source.path)
	if err != nil {
		return web.FileBlameStatusView{}, key.hostError(mapBlameError(err))
	}
	return web.FileBlameStatusView{
		Status:  string(status.Status),
		HeadOID: status.HeadOID,
	}, nil
}

// BlameFile attributes exact source rows for a valid file grant.
func (s *Service) BlameFile(ctx context.Context, token string) (web.FileBlameView, error) {
	key, source, err := s.openBlameSource(ctx, token)
	if err != nil {
		return web.FileBlameView{}, err
	}
	if hasLoneCR(source.data) {
		return web.FileBlameView{}, key.hostError(web.ErrBlameIncompatibleContent)
	}
	result, err := s.blame.BlameFile(ctx, source.path, source.data)
	if err != nil {
		return web.FileBlameView{}, key.hostError(mapBlameError(err))
	}
	return blameView(sha256Hex(source.data), result), nil
}

// openBlameSource restricts Git operations to files eligible for inline source previews.
func (s *Service) openBlameSource(ctx context.Context, token string) (grantKey, sourceSnapshot, error) {
	key, source, err := s.openSourceBytes(ctx, token)
	if err != nil {
		return grantKey{}, sourceSnapshot{}, err
	}
	if !source.format.isSource() {
		return grantKey{}, sourceSnapshot{}, key.hostError(web.ErrBlameUnsupportedFile)
	}
	return key, source, nil
}

// sha256Hex identifies the exact inline source bytes used by inspection and attribution.
func sha256Hex(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// hasLoneCR identifies viewer row separators that Git does not treat as newlines.
func hasLoneCR(data []byte) bool {
	for i, b := range data {
		if b == '\r' && (i+1 == len(data) || data[i+1] != '\n') {
			return true
		}
	}
	return false
}

// blameView translates verified attribution into the File Viewer contract.
func blameView(hash string, result BlameResult) web.FileBlameView {
	commits := make([]web.FileBlameCommitView, len(result.Commits))
	for i, c := range result.Commits {
		commits[i] = web.FileBlameCommitView(c)
	}
	blocks := make([]web.FileBlameBlockView, len(result.Blocks))
	for i, b := range result.Blocks {
		blocks[i] = web.FileBlameBlockView(b)
	}
	return web.FileBlameView{
		ContentHash: hash,
		LineCount:   result.LineCount,
		Commits:     commits,
		Blocks:      blocks,
	}
}

// mappedBlameError adds a controller classification without rewriting the adapter diagnostic.
type mappedBlameError struct {
	kind  error // Controller classification.
	cause error // Complete adapter error.
}

// Error reports the original diagnostic.
func (e mappedBlameError) Error() string { return e.cause.Error() }

// Unwrap exposes the classification and the original cause.
func (e mappedBlameError) Unwrap() []error { return []error{e.kind, e.cause} }

// mapBlameError classifies adapter failures for the controller.
func mapBlameError(err error) error {
	var kind error
	switch {
	case errors.Is(err, errBlameNotInRepository):
		kind = web.ErrBlameNotInRepository
	case errors.Is(err, errBlameUntracked):
		kind = web.ErrBlameUntracked
	case errors.Is(err, errBlameNoCommits):
		kind = web.ErrBlameNoCommits
	case errors.Is(err, ErrBlameGitUnavailable):
		kind = web.ErrBlameGitUnavailable
	case errors.Is(err, ErrBlameIncompatibleContent):
		kind = web.ErrBlameIncompatibleContent
	case errors.Is(err, ErrBlameTimeout), errors.Is(err, context.DeadlineExceeded):
		kind = web.ErrBlameTimeout
	case errors.Is(err, ErrBlameCommandFailed):
		kind = web.ErrBlameCommandFailed
	default:
		return err
	}
	return mappedBlameError{
		kind:  kind,
		cause: err,
	}
}
