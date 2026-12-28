package gitops

import (
	"bytes"
	"context"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
)

// Draft output includes a stat summary followed by a unified patch excerpt.
const (
	statOption  = "--stat"
	patchOption = "--patch"
)

// StagedDiffForDraft assembles bounded input from the expected index, never the working tree.
func (s *Service) StagedDiffForDraft(
	ctx context.Context, root, expectedIndexHash string, maxBytes int,
) (text, indexHash string, truncated bool, err error) {
	before, err := s.draftIndexHash(ctx, root)
	if err != nil {
		return "", "", false, err
	}
	if before != expectedIndexHash {
		return "", "", false, gitops.ErrStaleIndex
	}
	if before == "" {
		return "", "", false, gitops.ErrNothingStaged
	}
	result, cut, err := s.draftComparison(ctx, root, maxBytes, comparison{
		revision: "",
		kind:     compareIndex,
	}, "")
	if err != nil {
		return "", "", false, err
	}
	// The stat and patch are separate Git commands. Do not label their output with a stale snapshot.
	after, err := s.draftIndexHash(ctx, root)
	if err != nil {
		return "", "", false, err
	}
	if before != after {
		return "", "", false, gitops.ErrStaleIndex
	}
	return result, before, cut, nil
}

// draftIndexHash observes the same staged projection used by checkout inspection.
func (s *Service) draftIndexHash(ctx context.Context, root string) (string, error) {
	index, state, err := s.readTrackedStatus(ctx, root)
	if err != nil {
		return "", err
	}
	return s.indexHash(ctx, root, index, state)
}

// ReviewDiffForDraft assembles bounded committed input from the selected target and source.
func (s *Service) ReviewDiffForDraft(
	ctx context.Context, root, sourceRef, targetRef string, maxBytes int,
) (text string, truncated bool, err error) {
	target, source, err := s.resolvePair(ctx, root, targetRef, sourceRef)
	if err != nil {
		return "", false, err
	}
	count, err := s.CommitCountBetween(ctx, root, target, source)
	if err != nil {
		return "", false, err
	}
	if count == 0 {
		return "", false, gitops.ErrReviewNotReady
	}
	span := comparison{
		revision: target + threeDots + source,
		kind:     compareTrees,
	}
	return s.draftComparison(ctx, root, maxBytes, span, target+twoDots+source)
}

// draftComparison applies the same path exclusions and shared byte budget to every section.
func (s *Service) draftComparison(
	ctx context.Context, root string, maxBytes int, c comparison, history string,
) (text string, truncated bool, err error) {
	_, excluded, err := s.changedPaths(ctx, root, c)
	if err != nil {
		return "", false, err
	}
	buf := cappedOutput{
		buf:       bytes.Buffer{},
		limit:     maxBytes,
		truncated: false,
	}
	if history != "" {
		const oneLine, noDecorate = "--oneline", "--no-decorate"
		args := append([]string{logCommand, oneLine, noDecorate, history, endOptions}, excluded...)
		if logErr := run(ctx, root, read, nil, &buf, args...); logErr != nil {
			return "", false, logErr
		}
	}
	for _, format := range []string{statOption, patchOption} {
		if buf.truncated {
			break
		}
		args := append(c.args(format), excluded...)
		if diffErr := run(ctx, root, read, nil, &buf, args...); diffErr != nil {
			return "", false, diffErr
		}
	}
	// A byte boundary can fall inside a UTF-8 code point; don't inflate the cap with replacement bytes.
	return strings.ToValidUTF8(buf.buf.String(), ""), buf.truncated, nil
}
