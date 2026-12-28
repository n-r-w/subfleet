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
	previewBlobBytes  = 1 << 20
	previewPatchBytes = 2 << 20
)

// CommittedPatch returns a single admitted file's patch from the selected base comparison.
func (s *Service) CommittedPatch(
	ctx context.Context, root, baseRef, path string,
) (gitops.CommittedFile, string, error) {
	if err := s.pathError(root, path); err != nil {
		return gitops.CommittedFile{}, "", err
	}
	base, tip, err := s.resolvePair(ctx, root, baseRef, head)
	if err != nil {
		return gitops.CommittedFile{}, "", err
	}
	return s.patch(ctx, root, path, comparison{
		revision: base + threeDots + tip,
		kind:     compareTrees,
	})
}

// CommitFilePatch returns a single admitted file's patch from the selected commit.
func (s *Service) CommitFilePatch(ctx context.Context, root, oid, path string) (gitops.CommittedFile, string, error) {
	if err := s.pathError(root, path); err != nil {
		return gitops.CommittedFile{}, "", err
	}
	oid, err := s.ResolveRefOID(ctx, root, oid)
	if err != nil {
		return gitops.CommittedFile{}, "", err
	}
	return s.patch(ctx, root, path, comparison{
		revision: oid,
		kind:     compareCommit,
	})
}

// patch checks the whole rename pair before requesting a single file's stats or content.
func (s *Service) patch(ctx context.Context, root, path string, c comparison) (gitops.CommittedFile, string, error) {
	files, excluded, err := s.changedPaths(ctx, root, c)
	if err != nil {
		return gitops.CommittedFile{}, "", err
	}
	if slices.Contains(excluded, literalExclude+path) {
		return gitops.CommittedFile{}, "", review.ErrProtected
	}
	for i := range files {
		if files[i].Path == path {
			return previewPatch(ctx, root, c, files[i])
		}
	}
	return gitops.CommittedFile{}, "", review.ErrStale
}

// previewPatch distinguishes opaque content, oversized input and inaccessible Git objects.
func previewPatch(
	ctx context.Context, root string, c comparison, file gitops.CommittedFile,
) (gitops.CommittedFile, string, error) {
	paths := diffPaths(file)
	preview, err := blobPreview(ctx, root, c, paths)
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
	case bytes.IndexByte(data.buf.Bytes(), 0) >= 0 || !utf8.Valid(data.buf.Bytes()):
		file.Preview = review.Binary
	case data.buf.Len() == 0:
		return gitops.CommittedFile{}, "", review.ErrStale
	default:
		return file, data.buf.String(), nil
	}
	return file, "", nil
}

// inaccessible records the original Git error unless cancellation invalidates the response.
func inaccessible(file gitops.CommittedFile, err error) (gitops.CommittedFile, string, error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return gitops.CommittedFile{}, "", err
	}
	file.Preview = review.Inaccessible
	file.Diagnostic = mo.Some(err.Error())
	return file, "", nil
}

// blobPreview checks both object sizes even when a small patch would fit in the transfer budget.
func blobPreview(ctx context.Context, root string, c comparison, paths []string) (review.Preview, error) {
	const rawDiff, noAbbrev = "--raw", "--no-abbrev"
	raw, err := output(ctx, root, read|literal, append(c.args(rawDiff, noAbbrev, zero), paths...)...)
	if err != nil {
		return "", err
	}
	header, _, ok := strings.Cut(raw, "\x00")
	fields := strings.Fields(header)
	const rawFields = 5
	if !ok || len(fields) != rawFields {
		return "", fmt.Errorf("invalid Git raw diff record %q", header)
	}
	const gitlink = "160000"
	if strings.TrimPrefix(fields[0], ":") == gitlink || fields[1] == gitlink {
		return review.Submodule, nil
	}
	var input strings.Builder
	for _, oid := range fields[2:4] {
		if strings.Trim(oid, "0") != "" {
			input.WriteString(oid + "\n")
		}
	}
	return checkBlobSizes(ctx, root, input.String())
}

// checkBlobSizes classifies inadmissibly large revisions without reading their content.
func checkBlobSizes(ctx context.Context, root, input string) (review.Preview, error) {
	const catFile, batchSizes = "cat-file", "--batch-check=%(objectsize)"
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
