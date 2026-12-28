package projectdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
)

// Git diff arguments and numstat markers.
const (
	diffCommand       = "diff"
	sourcePrefix      = "--src-prefix=a/"
	destinationPrefix = "--dst-prefix=b/"
	noExternal        = "--no-ext-diff"
	noTextconv        = "--no-textconv"
	noColor           = "--no-color"
	noRelative        = "--no-relative"
	numstat           = "--numstat"
	endOptions        = "--"
	binaryMarker      = "-"
)

// inspectFile classifies worktree previewability and counts lines for untracked text files.
func inspectFile(dir *os.Root, file *review.Change) {
	if file.Preview != review.Text || file.Worktree.Status == "" || file.Worktree.Status == deleted {
		return
	}
	data, err := regularBytes(dir, file.Path)
	switch {
	case errors.Is(err, errOutputLimit):
		file.Preview = review.Oversized
	case err != nil:
		file.Preview = review.Inaccessible
		file.Diagnostic = err.Error()
	case binaryData(data):
		file.Preview = review.Binary
	case file.Worktree.Status == untracked:
		lines := bytes.Count(data, []byte{'\n'})
		if len(data) > 0 && data[len(data)-1] != '\n' {
			lines++
		}
		file.Worktree.Lines = mo.Some(review.Lines{
			Added:   lines,
			Removed: 0,
		})
	}
}

// binaryData reports whether data contains a NUL byte or invalid UTF-8.
func binaryData(data []byte) bool { return bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) }

// diffArgs builds standard Git diff flags for index or worktree inspection.
func diffArgs(index, counts bool) []string {
	args := []string{
		diffCommand,
		noExternal,
		noTextconv,
		noColor,
		noRelative,
		sourcePrefix,
		destinationPrefix,
		findRenames,
	}
	if index {
		args = append(args, cached)
	}
	if counts {
		args = append(args, numstat, zeroTerminated)
	}
	return append(args, endOptions)
}

// layerPaths returns the literal Git paths required to diff file in the selected layer.
func layerPaths(file *review.Change, index bool) []string {
	if file.Preview != review.Text {
		return nil
	}
	if index {
		if file.Index.Status == "" {
			return nil
		}
	} else if file.Worktree.Status == "" || file.Worktree.Status == untracked {
		return nil
	}
	if old, ok := layerOriginal(file, index).Get(); ok {
		return []string{old, file.Path}
	}
	return []string{file.Path}
}

// layerOriginal returns the rename source only for the section that renamed it.
func layerOriginal(file *review.Change, index bool) mo.Option[string] {
	if index || file.Index.Status == "" && file.Worktree.Status == renamedStatus {
		return file.Original
	}
	return mo.None[string]()
}

// Batch only the paths admitted for this layer. In particular, never run an
// unrestricted content diff to obtain counts for a partially protected tree.
func countLines(ctx context.Context, root string, files []review.Change, index bool) error {
	const maxArgs = 64 << 10
	batch := make(map[string]*review.Change)
	args := diffArgs(index, true)
	size := 0
	for i := range files {
		file := &files[i]
		paths := layerPaths(file, index)
		if len(paths) == 0 {
			continue
		}
		for _, path := range paths {
			size += len(path) + 1
		}
		batch[file.Path] = file
		args = append(args, paths...)
		if size >= maxArgs {
			if err := readCounts(ctx, root, args, batch, index); err != nil {
				return err
			}
			clear(batch)
			args = diffArgs(index, true)
			size = 0
		}
	}
	if size == 0 {
		return nil
	}
	return readCounts(ctx, root, args, batch, index)
}

// readCounts runs git diff --numstat and attaches line counts to matching batch entries.
func readCounts(ctx context.Context, root string, args []string, batch map[string]*review.Change, index bool) error {
	out, err := gitOutput(ctx, root, nil, maxGitOutput, args...)
	if err != nil {
		return err
	}
	raw := string(out)
	for raw != "" {
		row, rest, _ := strings.Cut(raw, "\x00")
		raw = rest
		added, rest, _ := strings.Cut(row, "\t")
		removed, path, _ := strings.Cut(rest, "\t")
		if path == "" {
			_, raw, _ = strings.Cut(raw, "\x00")
			path, raw, _ = strings.Cut(raw, "\x00")
		}
		file, ok := batch[path]
		if !ok {
			return review.ErrStale
		}
		if added == binaryMarker || removed == binaryMarker {
			file.Preview = review.Binary
			continue
		}
		a, addErr := strconv.Atoi(added)
		d, delErr := strconv.Atoi(removed)
		if addErr != nil || delErr != nil {
			return fmt.Errorf("invalid numstat row %q: %w", row, errors.Join(addErr, delErr))
		}
		layer := &file.Worktree
		if index {
			layer = &file.Index
		}
		layer.Lines = mo.Some(review.Lines{
			Added:   a,
			Removed: d,
		})
	}
	return nil
}

// Patch never uses a requested path as a pathspec until fresh status confirms it.
func (s *Review) Patch(ctx context.Context, root, path string) (review.Diff, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	status, err := s.changes(ctx, root, mo.Some(path))
	if err != nil {
		return review.Diff{}, err
	}
	file := status.Files[0]
	var result review.Diff
	result.File = file
	if file.Preview != review.Text {
		return result, nil
	}
	for _, index := range []bool{true, false} {
		data, readErr := layerPatch(ctx, root, &file, index)
		if errors.Is(readErr, errOutputLimit) {
			file.Preview = review.Oversized
			break
		}
		if readErr != nil {
			return review.Diff{}, readErr
		}
		if binaryData(data) {
			file.Preview = review.Binary
			break
		}
		if index {
			result.Index = string(data)
		} else {
			result.Worktree = string(data)
		}
	}
	if file.Preview != review.Text {
		return review.Diff{
			File:     file,
			Index:    "",
			Worktree: "",
		}, nil
	}
	return result, nil
}

// layerPatch reads the unified diff for file in the index or worktree layer.
func layerPatch(ctx context.Context, root string, file *review.Change, index bool) ([]byte, error) {
	if !index && file.Worktree.Status == untracked {
		return addition(ctx, root, file.Path)
	}
	paths := layerPaths(file, index)
	if len(paths) == 0 {
		return nil, nil
	}
	args := append(diffArgs(index, false), paths...)
	data, err := gitOutput(ctx, root, nil, maxPatch, args...)
	if err == nil && len(data) == 0 {
		return nil, review.ErrStale
	}
	return data, err
}

// Give Git the checked bytes over stdin, not a second opportunity to open a
// path that could have become a symlink. Restore the actual path in its header.
func addition(ctx context.Context, root, path string) (_ []byte, err error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	data, err := regularBytes(dir, path)
	if err != nil {
		return nil, err
	}
	if binaryData(data) {
		return nil, review.ErrStale
	}
	const stdin = "-"
	patch, err := gitOutput(
		ctx,
		root,
		bytes.NewReader(data),
		maxPatch,
		diffCommand,
		noExternal,
		noTextconv,
		noColor,
		sourcePrefix, destinationPrefix,
		noIndex,
		endOptions,
		os.DevNull,
		stdin,
	)
	if err != nil {
		return nil, err
	}
	const header = "diff --git a/- b/-\n"
	const to = "+++ b/-\n"
	const heading = "diff --git %s %s\n"
	const destination = "+++ %s\n"
	a, b := strconv.Quote("a/"+path), strconv.Quote("b/"+path)
	text := strings.Replace(string(patch), header, fmt.Sprintf(heading, a, b), 1)
	return []byte(strings.Replace(text, to, fmt.Sprintf(destination, b), 1)), nil
}
