package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// patchVersion hashes the entire patch projection, not the checkout or request identity.
func patchVersion(diff web.ReviewDiff) string {
	h := sha256.New()
	number := func(n uint64) {
		var buf [binary.MaxVarintLen64]byte
		_, _ = h.Write(binary.AppendUvarint(buf[:0], n))
	}
	text := func(s string) {
		number(uint64(len(s)))
		_, _ = io.WriteString(h, s)
	}
	present := func(ok bool) bool {
		if ok {
			number(1)
		} else {
			number(0)
		}
		return ok
	}
	optionalText := func(opt mo.Option[string]) {
		if value, ok := opt.Get(); present(ok) {
			text(value)
		}
	}
	layer := func(l review.Layer) {
		text(l.Status)
		if lines, ok := l.Lines.Get(); present(ok) {
			var buf [binary.MaxVarintLen64]byte
			_, _ = h.Write(binary.AppendVarint(buf[:0], int64(lines.Added)))
			_, _ = h.Write(binary.AppendVarint(buf[:0], int64(lines.Removed)))
		}
	}

	file := diff.File
	text(file.Path)
	optionalText(file.Original)
	text(string(file.Preview))
	text(file.Diagnostic)
	layer(file.Index)
	layer(file.Worktree)
	if committedLayer, ok := diff.CommittedLayer.Get(); present(ok) {
		layer(committedLayer)
	}
	text(diff.Index)
	text(diff.Worktree)
	optionalText(diff.Committed)
	return hex.EncodeToString(h.Sum(nil))
}

// validContentsRequest defines which concrete sections belong to each parent comparison.
func validContentsRequest(
	root, path string,
	layer, section gitops.DiffLayer,
	commit mo.Option[string],
	version string,
) bool {
	if strings.TrimSpace(root) == "" || path == "" || strings.TrimSpace(version) == "" {
		return false
	}
	switch layer {
	case gitops.DiffLayerLocal:
		return section == gitops.DiffLayerStaged || section == gitops.DiffLayerUnstaged
	case gitops.DiffLayerStaged, gitops.DiffLayerUnstaged, gitops.DiffLayerCommitted:
		return section == layer
	case gitops.DiffLayerCommit:
		return section == layer && strings.TrimSpace(commit.OrEmpty()) != ""
	default:
		return false
	}
}

// DiffContents reads the bounded sides of one section while its parent patch remains current.
func (s *Reviewer) DiffContents(ctx context.Context, target web.ReviewTarget, root, path string,
	layer, section gitops.DiffLayer, base, commit mo.Option[string], expectedVersion string,
) (review.DiffContents, error) {
	if !validContentsRequest(root, path, layer, section, commit, expectedVersion) {
		return review.DiffContents{}, workspace.ErrInvalidRequest
	}
	before, selected, resolvedBase, err := s.diffResolved(ctx, target, root, path, layer, base, commit)
	if err != nil {
		return review.DiffContents{}, err
	}
	if before.Version != expectedVersion ||
		section == gitops.DiffLayerStaged && before.File.Index.Status == "" ||
		section == gitops.DiffLayerUnstaged && before.File.Worktree.Status == "" {
		return review.DiffContents{}, review.ErrStale
	}
	if before.File.Preview != review.Text {
		return review.DiffContents{
			Preview:    before.File.Preview,
			Diagnostic: mo.EmptyableToOption(before.File.Diagnostic),
			OldName:    mo.None[string](),
			OldContent: mo.None[string](),
			NewName:    mo.None[string](),
			NewContent: mo.None[string](),
		}, nil
	}

	contents, err := s.readDiffSection(ctx, selected.path, path, section, resolvedBase, base, commit)
	if err != nil {
		return review.DiffContents{}, err
	}
	// Recheck authorization as well as patch continuity after reading the sides.
	after, _, _, err := s.diffResolved(ctx, target, root, path, layer, base, commit)
	if err != nil {
		return review.DiffContents{}, err
	}
	if after.Version != expectedVersion {
		return review.DiffContents{}, review.ErrStale
	}
	return contents, nil
}

// readDiffSection sends an already validated section to its matching comparison adapter.
func (s *Reviewer) readDiffSection(
	ctx context.Context,
	root, path string,
	section gitops.DiffLayer,
	resolvedBase string,
	base, commit mo.Option[string],
) (review.DiffContents, error) {
	if section == gitops.DiffLayerCommitted {
		contents, err := s.git.CommittedContents(ctx, root, resolvedBase, path)
		return contents, stalePinnedBase(base, err)
	}
	if section == gitops.DiffLayerCommit {
		return s.git.CommitFileContents(ctx, root, commit.OrEmpty(), path)
	}
	return s.files.Contents(ctx, root, path, section == gitops.DiffLayerStaged)
}
