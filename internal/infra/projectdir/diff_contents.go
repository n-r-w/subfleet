package projectdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
)

// Git status, layer names, and blob-inspection constants for local diff sections.
const (
	addedStatus     = "A"
	renamedStatus   = "R"
	stagedSection   = "staged"
	unstagedSection = "unstaged"
	blobSize        = "-s"
	blobType        = "blob"
)

// Diff reads layer-exact bounded local sections from one admitted Git status snapshot,
// classifying each selected comparison pair independently and reusing the pinned index blob read.
func (s *Review) Diff(
	ctx context.Context,
	root, path string,
	selection review.LayerSelection,
) (review.Diff, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if dirErr := s.directory(root); dirErr != nil {
		return review.Diff{}, dirErr
	}
	status, _, meta, err := readStatus(ctx, root, mo.Some(path), false)
	if err != nil {
		return review.Diff{}, err
	}
	if len(status.Files) == 0 {
		return review.Diff{}, review.ErrStale
	}
	file := status.Files[0]

	layers, err := selectedLocalLayers(&file, selection)
	if err != nil {
		return review.Diff{}, err
	}

	reader := localDiffReader{
		root:        root,
		unborn:      status.Unborn,
		file:        &file,
		meta:        meta,
		indexLoaded: false,
		indexBytes:  nil,
		indexErr:    nil,
	}

	sections := make([]review.ComparisonSection, 0, len(layers))
	allUnavailable := true
	for _, staged := range layers {
		sec, secErr := reader.buildSection(ctx, staged)
		if secErr != nil {
			return review.Diff{}, secErr
		}
		if sec.Kind != review.SectionUnavailable {
			allUnavailable = false
		}
		sections = append(sections, sec)
	}
	if allUnavailable && len(sections) > 0 {
		file.Preview = sections[0].Preview
		if file.Diagnostic == "" && sections[0].Preview == review.Inaccessible {
			file.Diagnostic = sections[0].Diagnostic.OrEmpty()
		}
	} else if !allUnavailable {
		file.Preview = review.Text
		file.Diagnostic = ""
	}
	return review.Diff{
		File:     file,
		Sections: sections,
	}, nil
}

// localDiffReader caches the pinned index blob across staged and unstaged sections of one Diff call.
type localDiffReader struct {
	root        string         // Verified physical checkout root.
	unborn      bool           // Whether HEAD has no initial commit yet.
	file        *review.Change // Admitted status entry updated with selected-layer line counts.
	meta        statusMeta     // Porcelain v2 modes and pinned HEAD/index blob OIDs.
	indexLoaded bool           // Whether indexOID has already been read during this Diff call.
	indexBytes  []byte         // Cached immutable index blob bytes.
	indexErr    error          // Cached error from reading indexOID.
}

// buildSection builds one exclusive text, metadata, or unavailable section for staged or unstaged changes.
func (r *localDiffReader) buildSection(ctx context.Context, staged bool) (review.ComparisonSection, error) {
	layerName, layerStatus, oldMode, newMode := localLayerMeta(r.file, r.meta.modes, staged)
	if r.file.Preview == review.Conflict || r.file.Preview == review.Submodule ||
		!staged && r.file.Preview == review.Directory {
		return review.UnavailableSection(layerName, r.file.Preview, r.file.Diagnostic), nil
	}
	if layerStatus == typeChange || oldMode == symlinkMode || newMode == symlinkMode {
		oldName, newName := localSectionNames(r.file, staged)
		note := review.BuildMetadataNote(oldName, newName, oldMode, newMode)
		return localMetadataSection(
			ctx,
			r.root,
			r.file,
			review.MetadataSection(layerName, oldName, newName, note),
			staged,
		)
	}
	return r.buildContentSection(ctx, layerName, oldMode, newMode, staged)
}

// buildContentSection reads bounded side bytes for one pair, checks pair-specific Git binary indication,
// and delegates classification to the shared domain comparison rules.
func (r *localDiffReader) buildContentSection(
	ctx context.Context,
	layerName, oldMode, newMode string,
	staged bool,
) (review.ComparisonSection, error) {
	oldName, newName, oldBytes, newBytes, err := r.sides(ctx, staged)
	switch {
	case ctx.Err() != nil:
		return review.ComparisonSection{}, ctx.Err()
	case errors.Is(err, review.ErrStale):
		return review.ComparisonSection{}, err
	case errors.Is(err, errOutputLimit):
		return review.UnavailableSection(layerName, review.Oversized, ""), nil
	case err != nil:
		return review.UnavailableSection(layerName, review.Inaccessible, err.Error()), nil
	}

	section := review.ClassifyTextComparison(review.TextComparisonInput{
		Layer:      layerName,
		OldName:    oldName,
		NewName:    newName,
		OldMode:    oldMode,
		NewMode:    newMode,
		OldContent: oldBytes,
		NewContent: newBytes,
	})
	if section.Kind == review.SectionUnavailable {
		return section, nil
	}

	isBinary, statErr := r.attachLayerStats(ctx, staged, newBytes)
	if statErr != nil {
		return review.ComparisonSection{}, statErr
	}
	if isBinary {
		return review.UnavailableSection(layerName, review.Binary, ""), nil
	}

	if section.Kind == review.SectionMetadata {
		return localMetadataSection(ctx, r.root, r.file, section, staged)
	}
	return section, nil
}

// attachLayerStats records line counts and checks Git's per-layer binary marker for tracked diffs.
func (r *localDiffReader) attachLayerStats(
	ctx context.Context,
	staged bool,
	newBytes mo.Option[[]byte],
) (bool, error) {
	if !staged && r.file.Worktree.Status == untracked {
		if data, ok := newBytes.Get(); ok {
			r.file.Worktree.Lines = mo.Some(countUntrackedLines(data))
		}
		return false, nil
	}
	isBinary, lines, err := readLayerNumstat(ctx, r.root, r.file, staged)
	if err != nil || isBinary {
		return isBinary, err
	}
	if staged {
		r.file.Index.Lines = lines
	} else {
		r.file.Worktree.Lines = lines
	}
	return false, nil
}

// sides loads the pinned Git blob OIDs or single bounded working-tree file for each present side of this layer.
func (r *localDiffReader) sides(ctx context.Context, staged bool) (
	oldName, newName mo.Option[string], oldBytes, newBytes mo.Option[[]byte], err error,
) {
	layer, hasOld := r.file.Worktree, r.file.Worktree.Status != untracked
	if staged {
		layer, hasOld = r.file.Index, !r.unborn
	}
	if hasOld && layer.Status != addedStatus {
		path := layerOriginal(r.file, staged).OrElse(r.file.Path)
		oldName = mo.Some(path)
		var data []byte
		if staged {
			data, err = r.readHeadBlob(ctx)
		} else {
			data, err = r.readIndexBlob(ctx)
		}
		if err != nil {
			return oldName, newName, mo.None[[]byte](), mo.None[[]byte](), err
		}
		oldBytes = mo.Some(data)
	}
	if layer.Status != deleted {
		newName = mo.Some(r.file.Path)
		var data []byte
		if staged {
			data, err = r.readIndexBlob(ctx)
		} else {
			data, err = worktreeBytes(r.root, r.file.Path)
		}
		if err != nil {
			return oldName, newName, oldBytes, mo.None[[]byte](), err
		}
		newBytes = mo.Some(data)
	}
	return oldName, newName, oldBytes, newBytes, nil
}

// readHeadBlob reads the pinned HEAD blob OID from the porcelain status snapshot.
func (r *localDiffReader) readHeadBlob(ctx context.Context) ([]byte, error) {
	if !hasBlobOID(r.meta.headOID) {
		return nil, review.ErrStale
	}
	return localBlob(ctx, r.root, r.meta.headOID)
}

// readIndexBlob reads the pinned index blob OID at most once and reuses it across staged and unstaged sections.
func (r *localDiffReader) readIndexBlob(ctx context.Context) ([]byte, error) {
	if !r.indexLoaded {
		r.indexLoaded = true
		if !hasBlobOID(r.meta.indexOID) {
			r.indexErr = review.ErrStale
		} else {
			r.indexBytes, r.indexErr = localBlob(ctx, r.root, r.meta.indexOID)
		}
	}
	return r.indexBytes, r.indexErr
}

// selectedLocalLayers resolves which local sections (staged, unstaged, or both) match the request.
func selectedLocalLayers(file *review.Change, selection review.LayerSelection) ([]bool, error) {
	const maxLocalSections = 2
	switch selection {
	case review.LayerStaged:
		if file.Index.Status == "" {
			return nil, review.ErrStale
		}
		return []bool{true}, nil
	case review.LayerUnstaged:
		if file.Worktree.Status == "" {
			return nil, review.ErrStale
		}
		return []bool{false}, nil
	case review.LayerLocal:
		layers := make([]bool, 0, maxLocalSections)
		if file.Index.Status != "" {
			layers = append(layers, true)
		}
		if file.Worktree.Status != "" {
			layers = append(layers, false)
		}
		if len(layers) == 0 {
			return nil, review.ErrStale
		}
		return layers, nil
	default:
		return nil, review.ErrStale
	}
}

// localLayerMeta selects the section name, status flag, and octal modes for staged vs unstaged layers.
func localLayerMeta(
	file *review.Change,
	modes statusModes,
	staged bool,
) (layerName, layerStatus, oldMode, newMode string) {
	if staged {
		return stagedSection, file.Index.Status, modes.head, modes.index
	}
	return unstagedSection, file.Worktree.Status, modes.index, modes.worktree
}

// localMetadataSection attaches a bounded Git patch fallback to a metadata section or replaces it with unavailable.
func localMetadataSection(
	ctx context.Context,
	root string,
	file *review.Change,
	section review.ComparisonSection,
	staged bool,
) (review.ComparisonSection, error) {
	patch, err := layerPatch(ctx, root, file, staged)
	switch {
	case errors.Is(err, errOutputLimit):
		return review.UnavailableSection(section.Layer, review.Oversized, ""), nil
	case err != nil:
		return review.ComparisonSection{}, err
	case review.IsBinaryContent(patch):
		return review.UnavailableSection(section.Layer, review.Binary, ""), nil
	}
	section.PlainPatch = mo.Some(string(patch))
	return section, nil
}

// localSectionNames computes before/after paths for metadata sections without reading blob content.
func localSectionNames(file *review.Change, staged bool) (oldName, newName mo.Option[string]) {
	layerStatus := file.Worktree.Status
	if staged {
		layerStatus = file.Index.Status
	}
	if layerStatus != addedStatus && layerStatus != untracked {
		oldName = mo.Some(layerOriginal(file, staged).OrElse(file.Path))
	}
	if layerStatus != deleted {
		newName = mo.Some(file.Path)
	}
	return oldName, newName
}

// localBlob checks the byte limit before reading an immutable Git blob by object ID.
func localBlob(ctx context.Context, root, oid string) ([]byte, error) {
	out, err := gitOutput(ctx, root, nil, maxContent, catFile, blobSize, oid)
	if err != nil {
		return nil, err
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("read Git blob size: %w", err)
	}
	if size > maxContent {
		return nil, errOutputLimit
	}
	return gitOutput(ctx, root, nil, maxContent, catFile, blobType, oid)
}

// worktreeBytes reads a bounded regular file without following a final symlink.
func worktreeBytes(root, path string) (_ []byte, err error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	return regularBytes(dir, path)
}
