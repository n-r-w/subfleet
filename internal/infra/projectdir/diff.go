package projectdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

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
	if file.Preview != review.Text ||
		file.Worktree.Status == "" ||
		file.Worktree.Status == deleted ||
		file.Worktree.Status == typeChange {
		return
	}
	data, err := regularBytes(dir, file.Path)
	switch {
	case errors.Is(err, errOutputLimit):
		file.Preview = review.Oversized
	case err != nil:
		file.Preview = review.Inaccessible
		file.Diagnostic = err.Error()
	case review.IsBinaryContent(data):
		file.Preview = review.Binary
	case file.Worktree.Status == untracked:
		file.Worktree.Lines = mo.Some(countUntrackedLines(data))
	}
}

// countUntrackedLines counts newline-delimited lines for an untracked regular text file.
func countUntrackedLines(data []byte) review.Lines {
	lines := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	return review.Lines{
		Added:   lines,
		Removed: 0,
	}
}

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

// layerDiffPaths returns the literal Git paths required to diff file in the selected layer,
// independent of aggregate list-level preview flags.
func layerDiffPaths(file *review.Change, index bool) []string {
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

// layerPaths filters layerDiffPaths by aggregate file previewability for status list counting.
func layerPaths(file *review.Change, index bool) []string {
	if file.Preview != review.Text {
		return nil
	}
	return layerDiffPaths(file, index)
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
		path, binary, lines, rest, parseErr := nextNumstatRow(raw)
		if parseErr != nil {
			return parseErr
		}
		raw = rest
		file, ok := batch[path]
		if !ok {
			return review.ErrStale
		}
		if binary {
			file.Preview = review.Binary
			continue
		}
		layer := &file.Worktree
		if index {
			layer = &file.Index
		}
		layer.Lines = mo.Some(lines)
	}
	return nil
}

// readLayerNumstat inspects Git's per-layer binary indication and line counts for one selected file and layer.
func readLayerNumstat(
	ctx context.Context,
	root string,
	file *review.Change,
	staged bool,
) (binary bool, lines mo.Option[review.Lines], err error) {
	paths := layerDiffPaths(file, staged)
	if len(paths) == 0 {
		return false, mo.None[review.Lines](), nil
	}
	out, err := gitOutput(ctx, root, nil, maxGitOutput, append(diffArgs(staged, true), paths...)...)
	if err != nil {
		return false, mo.None[review.Lines](), err
	}
	raw := string(out)
	matched := false
	for raw != "" {
		path, rowBinary, rowLines, rest, parseErr := nextNumstatRow(raw)
		if parseErr != nil {
			return false, mo.None[review.Lines](), parseErr
		}
		raw = rest
		if path != file.Path {
			continue
		}
		matched = true
		if rowBinary {
			return true, mo.None[review.Lines](), nil
		}
		lines = mo.Some(rowLines)
	}
	if !matched {
		return false, mo.None[review.Lines](), review.ErrStale
	}
	return false, lines, nil
}

// nextNumstatRow decodes one NUL-terminated git diff --numstat -z record.
func nextNumstatRow(raw string) (path string, binary bool, lines review.Lines, rest string, err error) {
	row, remaining, _ := strings.Cut(raw, "\x00")
	added, afterAdded, _ := strings.Cut(row, "\t")
	removed, entryPath, _ := strings.Cut(afterAdded, "\t")
	if entryPath == "" {
		_, remaining, _ = strings.Cut(remaining, "\x00")
		entryPath, remaining, _ = strings.Cut(remaining, "\x00")
	}
	if added == binaryMarker || removed == binaryMarker {
		return entryPath, true, review.Lines{}, remaining, nil
	}
	a, addErr := strconv.Atoi(added)
	d, delErr := strconv.Atoi(removed)
	if addErr != nil || delErr != nil {
		return "", false, review.Lines{}, "", fmt.Errorf("invalid numstat row %q: %w", row, errors.Join(addErr, delErr))
	}
	return entryPath, false, review.Lines{
		Added:   a,
		Removed: d,
	}, remaining, nil
}

// layerPatch reads the unified diff for file in the index or worktree layer.
func layerPatch(ctx context.Context, root string, file *review.Change, index bool) ([]byte, error) {
	paths := layerDiffPaths(file, index)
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
