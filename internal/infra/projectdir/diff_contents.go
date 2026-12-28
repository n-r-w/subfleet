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

// Git status, revision and cat-file syntax for reading a single selected side.
const (
	addedStatus     = "A"
	renamedStatus   = "R"
	headBlobPrefix  = "HEAD:"
	indexBlobPrefix = ":0:"
	blobSize        = "-s"
	blobType        = "blob"
)

// Contents reads bounded sides for one index or worktree change admitted by fresh status.
func (s *Review) Contents(ctx context.Context, root, path string, staged bool) (review.DiffContents, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	status, err := s.changes(ctx, root, mo.Some(path))
	if err != nil {
		return review.DiffContents{}, err
	}
	file := status.Files[0]
	if staged && file.Index.Status == "" || !staged && file.Worktree.Status == "" {
		return review.DiffContents{}, review.ErrStale
	}
	contents := review.DiffContents{
		Preview:    file.Preview,
		Diagnostic: mo.EmptyableToOption(file.Diagnostic),
		OldName:    mo.None[string](),
		OldContent: mo.None[string](),
		NewName:    mo.None[string](),
		NewContent: mo.None[string](),
	}
	if file.Preview != review.Text {
		return contents, nil
	}

	// Absent sides do not refer to an empty blob. In particular, intent-to-add
	// uses no before side unless the worktree comparison detects a rename.
	oldName, newName, old, newer, err := localSides(ctx, root, status.Unborn, &file, staged)
	switch {
	case ctx.Err() != nil:
		return review.DiffContents{}, ctx.Err()
	case errors.Is(err, errOutputLimit):
		contents.Preview = review.Oversized
	case err != nil:
		contents.Preview, contents.Diagnostic = review.Inaccessible, mo.Some(err.Error())
	case binaryData(old) || binaryData(newer):
		contents.Preview = review.Binary
	default:
		contents.OldName, contents.NewName = oldName, newName
		contents.OldContent = mo.TupleToOption(string(old), oldName.IsSome())
		contents.NewContent = mo.TupleToOption(string(newer), newName.IsSome())
	}
	return contents, nil
}

// localSides reads the Git revision or regular worktree file represented by each present side.
func localSides(ctx context.Context, root string, unborn bool, file *review.Change, staged bool) (
	oldName, newName mo.Option[string], old, newer []byte, err error,
) {
	layer, prefix, hasOld := file.Worktree, indexBlobPrefix, file.Worktree.Status != untracked
	if staged {
		layer, prefix, hasOld = file.Index, headBlobPrefix, !unborn
	}
	if hasOld && layer.Status != addedStatus {
		path := layerOriginal(file, staged).OrElse(file.Path)
		oldName = mo.Some(path)
		old, err = localBlob(ctx, root, prefix+path)
		if err != nil {
			return oldName, newName, nil, nil, err
		}
	}
	if layer.Status != deleted {
		newName = mo.Some(file.Path)
		if staged {
			newer, err = localBlob(ctx, root, indexBlobPrefix+file.Path)
		} else {
			newer, err = worktreeBytes(root, file.Path)
		}
	}
	return oldName, newName, old, newer, err
}

// localBlob checks the byte limit before reading a blob. Passing one revision
// argument keeps tabs and newlines in filenames out of any line-based protocol.
func localBlob(ctx context.Context, root, revision string) ([]byte, error) {
	out, err := gitOutput(ctx, root, nil, maxContent, catFile, blobSize, revision)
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
	return gitOutput(ctx, root, nil, maxContent, catFile, blobType, revision)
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
