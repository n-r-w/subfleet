package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// Historical previews use the same blob and patch limits as local file previews.
const (
	previewBlobBytes  = review.MaxPreviewBlobBytes
	previewPatchBytes = 2 << 20
	catFile           = "cat-file"
	typeChangeStatus  = "T"
	symlinkMode       = "120000"
	committedSection  = "committed"
	commitSection     = "commit"
)

// committedComparison fixes the merge-base comparison to resolved commits for this request.
func (s *Service) committedComparison(ctx context.Context, root, baseRef string) (comparison, error) {
	base, tip, err := s.resolvePair(ctx, root, baseRef, head)
	if err != nil {
		return comparison{}, err
	}
	return comparison{
		revision: base + threeDots + tip,
		kind:     compareTrees,
	}, nil
}

// commitComparison resolves a commit for a first-parent or root comparison.
func (s *Service) commitComparison(ctx context.Context, root, ref string) (comparison, error) {
	oid, err := s.ResolveRefOID(ctx, root, ref)
	if err != nil {
		return comparison{}, err
	}
	return comparison{
		revision: oid,
		kind:     compareCommit,
	}, nil
}

// admittedFile finds a comparison entry only after both of its endpoints pass policy.
func (s *Service) admittedFile(ctx context.Context, root, path string, c comparison) (gitops.CommittedFile, error) {
	files, excluded, err := s.changedPaths(ctx, root, c)
	if err != nil {
		return gitops.CommittedFile{}, err
	}
	if slices.Contains(excluded, literalExclude+path) {
		return gitops.CommittedFile{}, review.ErrProtected
	}
	for i := range files {
		if files[i].Path == path {
			return files[i], nil
		}
	}
	return gitops.CommittedFile{}, review.ErrStale
}

// readHistoricalPatch reads a bounded Git patch for metadata-only or type-change historical entries.
func readHistoricalPatch(
	ctx context.Context,
	root string,
	c comparison,
	file gitops.CommittedFile,
) (string, review.Preview, error) {
	data := cappedOutput{
		buf:       bytes.Buffer{},
		limit:     previewPatchBytes,
		truncated: false,
	}
	if err := run(ctx, root, read|literal, nil, &data, append(c.args(patchOption), diffPaths(file)...)...); err != nil {
		return "", "", err
	}
	switch {
	case data.truncated:
		return "", review.Oversized, nil
	case review.IsBinaryContent(data.buf.Bytes()):
		return "", review.Binary, nil
	case data.buf.Len() == 0:
		return "", "", review.ErrStale
	default:
		return data.buf.String(), review.Text, nil
	}
}

// inaccessibleSection records the original Git error unless cancellation invalidates the response.
func inaccessibleSection(
	layerName string,
	file gitops.CommittedFile,
	err error,
) (gitops.CommittedFile, review.ComparisonSection, error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return gitops.CommittedFile{}, review.ComparisonSection{}, err
	}
	file.Preview = review.Inaccessible
	file.Diagnostic = mo.Some(err.Error())
	return file, review.UnavailableSection(layerName, review.Inaccessible, err.Error()), nil
}

// rawEntry records both Git object IDs and modes for a changed file.
type rawEntry struct {
	// oldMode and newMode identify each side's object type.
	oldMode, newMode string
	// oldOID and newOID name each side, or contain zeroes for an absent object.
	oldOID, newOID string
}

// rawDiffEntry verifies the literal selection yields only the admitted file.
func rawDiffEntry(ctx context.Context, root string, c comparison, file gitops.CommittedFile) (rawEntry, error) {
	const rawDiff, noAbbrev = "--raw", "--no-abbrev"
	raw, err := output(ctx, root, read|literal, append(c.args(rawDiff, noAbbrev, zero), diffPaths(file)...)...)
	if err != nil {
		return rawEntry{}, err
	}
	var entry rawEntry
	var records, matches int
	for raw != "" {
		var header string
		var ok bool
		header, raw, ok = strings.Cut(raw, "\x00")
		fields := strings.Fields(header)
		const rawFields = 5
		if !ok || len(fields) != rawFields || !strings.HasPrefix(fields[0], ":") {
			return rawEntry{}, fmt.Errorf("invalid Git raw diff record %q", header)
		}
		paths, remaining, parseErr := nameStatusPaths(fields[4], raw)
		if parseErr != nil {
			return rawEntry{}, parseErr
		}
		raw = remaining
		records++
		if paths.Path == file.Path && paths.OldPath == file.OldPath && paths.Status == file.Status {
			matches++
			entry = rawEntry{
				oldMode: fields[0][1:],
				newMode: fields[1],
				oldOID:  fields[2],
				newOID:  fields[3],
			}
		}
	}
	// Even a literal directory path can also select descendants after a file-to-directory replacement.
	if matches != 1 || records != 1 {
		return rawEntry{}, fmt.Errorf(
			"raw Git diff for %q has %d matching entries out of %d",
			file.Path,
			matches,
			records,
		)
	}
	return entry, nil
}

// hasBlob reports whether a Git diff OID refers to an object rather than a missing side.
func hasBlob(oid string) bool { return strings.Trim(oid, "0") != "" }

// blobPreview checks both object sizes even when a small patch would fit in the transfer budget.
func blobPreview(ctx context.Context, root string, entry rawEntry) (review.Preview, error) {
	const gitlink = "160000"
	if entry.oldMode == gitlink || entry.newMode == gitlink {
		return review.Submodule, nil
	}
	var input strings.Builder
	for _, oid := range [...]string{entry.oldOID, entry.newOID} {
		if hasBlob(oid) {
			input.WriteString(oid + "\n")
		}
	}
	if input.Len() == 0 {
		return review.Text, nil
	}
	return checkBlobSizes(ctx, root, input.String())
}

// checkBlobSizes classifies inadmissibly large revisions without reading their content.
func checkBlobSizes(ctx context.Context, root, input string) (review.Preview, error) {
	const batchSizes = "--batch-check=%(objectsize)"
	out := cappedOutput{
		buf:       bytes.Buffer{},
		limit:     maxOutput,
		truncated: false,
	}
	if err := run(ctx, root, read, strings.NewReader(input), &out, catFile, batchSizes); err != nil {
		return "", err
	}
	for row := range strings.SplitSeq(gitLine(out.buf.String()), "\n") {
		size, err := strconv.ParseInt(row, 10, 64)
		if err != nil {
			return "", fmt.Errorf("read Git blob size: %w", err)
		}
		if size > previewBlobBytes {
			return review.Oversized, nil
		}
	}
	return review.Text, nil
}
