package gitops

import (
	"bytes"
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// CommittedContents reads bounded sides for one file in a base comparison.
func (s *Service) CommittedContents(ctx context.Context, root, baseRef, path string) (review.DiffContents, error) {
	if err := s.pathError(root, path); err != nil {
		return review.DiffContents{}, err
	}
	c, err := s.committedComparison(ctx, root, baseRef)
	if err != nil {
		return review.DiffContents{}, err
	}
	return s.contents(ctx, root, path, c)
}

// CommitFileContents reads bounded sides for one changed file in a commit.
func (s *Service) CommitFileContents(ctx context.Context, root, commit, path string) (review.DiffContents, error) {
	if err := s.pathError(root, path); err != nil {
		return review.DiffContents{}, err
	}
	c, err := s.commitComparison(ctx, root, commit)
	if err != nil {
		return review.DiffContents{}, err
	}
	return s.contents(ctx, root, path, c)
}

// contents admits a single path and checks Git's before and after objects without loading a patch.
func (s *Service) contents(ctx context.Context, root, path string, c comparison) (review.DiffContents, error) {
	file, err := s.admittedFile(ctx, root, path, c)
	if err != nil {
		return review.DiffContents{}, err
	}
	contents, err := historicalSides(ctx, root, c, file)
	if err == nil {
		return contents, nil
	}
	file, _, err = inaccessible(file, err)
	if err != nil {
		return review.DiffContents{}, err
	}
	contents.Preview, contents.Diagnostic = file.Preview, file.Diagnostic
	return contents, nil
}

// historicalSides checks the admitted raw entry before reading any blob bodies.
func historicalSides(
	ctx context.Context,
	root string,
	c comparison,
	file gitops.CommittedFile,
) (review.DiffContents, error) {
	contents := review.DiffContents{
		Preview:    review.Text,
		Diagnostic: mo.None[string](),
		OldName:    mo.None[string](),
		OldContent: mo.None[string](),
		NewName:    mo.None[string](),
		NewContent: mo.None[string](),
	}
	entry, err := rawDiffEntry(ctx, root, c, file)
	if err != nil {
		return contents, err
	}
	contents.Preview, err = blobPreview(ctx, root, entry)
	if err != nil || contents.Preview != review.Text {
		return contents, err
	}
	old, preview, err := readHistoricalBlob(ctx, root, entry.oldOID)
	var newer mo.Option[string]
	if err == nil && preview == review.Text {
		newer, preview, err = readHistoricalBlob(ctx, root, entry.newOID)
	}
	if err != nil {
		return contents, err
	}
	contents.Preview = preview
	if preview == review.Text {
		contents.OldContent, contents.NewContent = old, newer
		contents.OldName = mo.TupleToOption(file.OldPath.OrElse(file.Path), old.IsSome())
		contents.NewName = mo.TupleToOption(file.Path, newer.IsSome())
	}
	return contents, nil
}

// readHistoricalBlob distinguishes an absent revision from a stored empty blob.
func readHistoricalBlob(ctx context.Context, root, oid string) (mo.Option[string], review.Preview, error) {
	if !hasBlob(oid) {
		return mo.None[string](), review.Text, nil
	}
	const blob = "blob"
	data := cappedOutput{
		buf:       bytes.Buffer{},
		limit:     previewBlobBytes,
		truncated: false,
	}
	if err := run(ctx, root, read, nil, &data, catFile, blob, oid); err != nil {
		return mo.None[string](), "", err
	}
	switch {
	case data.truncated:
		return mo.None[string](), review.Oversized, nil
	case binaryPreviewData(data.buf.Bytes()):
		return mo.None[string](), review.Binary, nil
	default:
		return mo.Some(data.buf.String()), review.Text, nil
	}
}
