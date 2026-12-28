package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// Historical previews use the same blob and patch limits as local file previews.
const (
	previewBlobBytes  = review.MaxPreviewBlobBytes
	previewPatchBytes = 2 << 20
)

// catFile is Git's object inspection command.
const catFile = "cat-file"

// CommittedPatch returns a single admitted file's patch from the selected base comparison.
func (s *Service) CommittedPatch(
	ctx context.Context, root, baseRef, path string,
) (gitops.CommittedFile, string, error) {
	if err := s.pathError(root, path); err != nil {
		return gitops.CommittedFile{}, "", err
	}
	c, err := s.committedComparison(ctx, root, baseRef)
	if err != nil {
		return gitops.CommittedFile{}, "", err
	}
	return s.patch(ctx, root, path, c)
}

// CommitFilePatch returns a single admitted file's patch from the selected commit.
func (s *Service) CommitFilePatch(ctx context.Context, root, oid, path string) (gitops.CommittedFile, string, error) {
	if err := s.pathError(root, path); err != nil {
		return gitops.CommittedFile{}, "", err
	}
	c, err := s.commitComparison(ctx, root, oid)
	if err != nil {
		return gitops.CommittedFile{}, "", err
	}
	return s.patch(ctx, root, path, c)
}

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

// patch checks the whole rename pair before requesting a single file's stats or content.
func (s *Service) patch(ctx context.Context, root, path string, c comparison) (gitops.CommittedFile, string, error) {
	file, err := s.admittedFile(ctx, root, path, c)
	if err != nil {
		return gitops.CommittedFile{}, "", err
	}
	return previewPatch(ctx, root, c, file)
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

// previewPatch distinguishes opaque content, oversized input and inaccessible Git objects.
func previewPatch(
	ctx context.Context, root string, c comparison, file gitops.CommittedFile,
) (gitops.CommittedFile, string, error) {
	paths := diffPaths(file)
	entry, err := rawDiffEntry(ctx, root, c, file)
	if err != nil {
		return inaccessible(file, err)
	}
	preview, err := blobPreview(ctx, root, entry)
	if err != nil {
		return inaccessible(file, err)
	}
	file.Preview = preview
	if preview != review.Text {
		return file, "", nil
	}
	raw, err := output(ctx, root, read|literal, append(c.args(numstat, zero), paths...)...)
	if err != nil {
		return inaccessible(file, err)
	}
	row, _, ok := strings.Cut(raw, "\x00")
	if !ok {
		return gitops.CommittedFile{}, "", review.ErrStale
	}
	if err = applyStat(&file, row); err != nil {
		return inaccessible(file, err)
	}
	if file.Preview != review.Text {
		return file, "", nil
	}
	data := cappedOutput{
		buf:       bytes.Buffer{},
		limit:     previewPatchBytes,
		truncated: false,
	}
	err = run(ctx, root, read|literal, nil, &data, append(c.args(patchOption), paths...)...)
	if err != nil {
		return inaccessible(file, err)
	}
	switch {
	case data.truncated:
		file.Preview = review.Oversized
	case binaryPreviewData(data.buf.Bytes()):
		file.Preview = review.Binary
	case data.buf.Len() == 0:
		return gitops.CommittedFile{}, "", review.ErrStale
	default:
		return file, data.buf.String(), nil
	}
	return file, "", nil
}

// binaryPreviewData rejects byte sequences that cannot be returned as text.
func binaryPreviewData(data []byte) bool { return bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) }

// inaccessible records the original Git error unless cancellation invalidates the response.
func inaccessible(file gitops.CommittedFile, err error) (gitops.CommittedFile, string, error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return gitops.CommittedFile{}, "", err
	}
	file.Preview = review.Inaccessible
	file.Diagnostic = mo.Some(err.Error())
	return file, "", nil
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
