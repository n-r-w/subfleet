package gitops

import (
	"bytes"
	"context"
	"errors"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// CommittedDiff returns metadata and one bounded comparison section for a base-compared file.
func (s *Service) CommittedDiff(
	ctx context.Context,
	root, baseRef, path string,
) (gitops.CommittedFile, review.ComparisonSection, error) {
	if err := s.pathError(root, path); err != nil {
		return gitops.CommittedFile{}, review.ComparisonSection{}, err
	}
	c, err := s.committedComparison(ctx, root, baseRef)
	if err != nil {
		return gitops.CommittedFile{}, review.ComparisonSection{}, err
	}
	return s.historicalDiff(ctx, root, path, c, committedSection)
}

// CommitFileDiff returns metadata and one bounded comparison section for a file in a single commit.
func (s *Service) CommitFileDiff(
	ctx context.Context,
	root, commit, path string,
) (gitops.CommittedFile, review.ComparisonSection, error) {
	if err := s.pathError(root, path); err != nil {
		return gitops.CommittedFile{}, review.ComparisonSection{}, err
	}
	c, err := s.commitComparison(ctx, root, commit)
	if err != nil {
		return gitops.CommittedFile{}, review.ComparisonSection{}, err
	}
	return s.historicalDiff(ctx, root, path, c, commitSection)
}

// historicalDiff admits a single path, inspects raw metadata/stats, and builds one exclusive section.
func (s *Service) historicalDiff(
	ctx context.Context,
	root, path string,
	c comparison,
	layerName string,
) (gitops.CommittedFile, review.ComparisonSection, error) {
	file, err := s.admittedFile(ctx, root, path, c)
	if err != nil {
		return gitops.CommittedFile{}, review.ComparisonSection{}, err
	}
	entry, err := rawDiffEntry(ctx, root, c, file)
	if err != nil {
		return inaccessibleSection(layerName, file, err)
	}
	preview, err := blobPreview(ctx, root, entry)
	if err != nil {
		return inaccessibleSection(layerName, file, err)
	}
	file.Preview = preview
	if preview != review.Text {
		return file, review.UnavailableSection(layerName, preview, ""), nil
	}

	raw, err := output(ctx, root, read|literal, append(c.args(numstat, zero), diffPaths(file)...)...)
	if err != nil {
		return inaccessibleSection(layerName, file, err)
	}
	row, _, ok := strings.Cut(raw, "\x00")
	if !ok {
		return gitops.CommittedFile{}, review.ComparisonSection{}, review.ErrStale
	}
	if err = applyStat(&file, row); err != nil {
		return inaccessibleSection(layerName, file, err)
	}
	if file.Preview != review.Text {
		return file, review.UnavailableSection(layerName, file.Preview, ""), nil
	}

	oldName := mo.TupleToOption(file.OldPath.OrElse(file.Path), hasBlob(entry.oldOID))
	newName := mo.TupleToOption(file.Path, hasBlob(entry.newOID))
	if file.Status == typeChangeStatus || entry.oldMode == symlinkMode || entry.newMode == symlinkMode {
		note := review.BuildMetadataNote(oldName, newName, entry.oldMode, entry.newMode)
		return historicalMetadataResult(ctx, root, c, file, review.MetadataSection(layerName, oldName, newName, note))
	}
	return historicalBlobSection(ctx, root, c, file, entry, layerName, oldName, newName)
}

// historicalBlobSection loads both bounded historical blobs and delegates classification to domain/review.
func historicalBlobSection(
	ctx context.Context,
	root string,
	c comparison,
	file gitops.CommittedFile,
	entry rawEntry,
	layerName string,
	oldName, newName mo.Option[string],
) (gitops.CommittedFile, review.ComparisonSection, error) {
	oldBytes, oldPreview, err := readHistoricalBlob(ctx, root, entry.oldOID)
	var newBytes mo.Option[[]byte]
	newPreview := review.Text
	if err == nil && oldPreview == review.Text {
		newBytes, newPreview, err = readHistoricalBlob(ctx, root, entry.newOID)
	}
	if err != nil {
		return inaccessibleSection(layerName, file, err)
	}
	if oldPreview != review.Text {
		file.Preview = oldPreview
		return file, review.UnavailableSection(layerName, oldPreview, ""), nil
	}
	if newPreview != review.Text {
		file.Preview = newPreview
		return file, review.UnavailableSection(layerName, newPreview, ""), nil
	}

	section := review.ClassifyTextComparison(review.TextComparisonInput{
		Layer:      layerName,
		OldName:    oldName,
		NewName:    newName,
		OldMode:    entry.oldMode,
		NewMode:    entry.newMode,
		OldContent: oldBytes,
		NewContent: newBytes,
	})
	if section.Kind == review.SectionMetadata {
		return historicalMetadataResult(ctx, root, c, file, section)
	}
	if section.Kind == review.SectionUnavailable {
		file.Preview = section.Preview
	}
	return file, section, nil
}

// historicalMetadataResult attaches a bounded patch fallback to a metadata section or replaces it with unavailable.
func historicalMetadataResult(
	ctx context.Context,
	root string,
	c comparison,
	file gitops.CommittedFile,
	section review.ComparisonSection,
) (gitops.CommittedFile, review.ComparisonSection, error) {
	patch, preview, err := readHistoricalPatch(ctx, root, c, file)
	if err != nil {
		if errors.Is(err, review.ErrStale) {
			return gitops.CommittedFile{}, review.ComparisonSection{}, err
		}
		return inaccessibleSection(section.Layer, file, err)
	}
	if preview != review.Text {
		file.Preview = preview
		return file, review.UnavailableSection(section.Layer, preview, ""), nil
	}
	section.PlainPatch = mo.Some(patch)
	return file, section, nil
}

// readHistoricalBlob distinguishes an absent revision from a stored empty blob.
func readHistoricalBlob(ctx context.Context, root, oid string) (mo.Option[[]byte], review.Preview, error) {
	if !hasBlob(oid) {
		return mo.None[[]byte](), review.Text, nil
	}
	const blob = "blob"
	data := cappedOutput{
		buf:       bytes.Buffer{},
		limit:     previewBlobBytes,
		truncated: false,
	}
	if err := run(ctx, root, read, nil, &data, catFile, blob, oid); err != nil {
		return mo.None[[]byte](), "", err
	}
	switch {
	case data.truncated:
		return mo.None[[]byte](), review.Oversized, nil
	case review.IsBinaryContent(data.buf.Bytes()):
		return mo.None[[]byte](), review.Binary, nil
	default:
		return mo.Some(data.buf.Bytes()), review.Text, nil
	}
}
