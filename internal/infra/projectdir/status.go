package projectdir

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
)

// Git status porcelain v2 flags, headers, markers, and blob-inspection arguments.
const (
	statusCommand = "status"
	porcelain     = "--porcelain=v2"
	branchFlag    = "--branch"
	untrackedAll  = "--untracked-files=all"
	findRenames   = "--find-renames"
	branchHeader  = "# branch.head "
	unbornHeader  = "# branch.oid (initial)"
	detached      = "(detached)"
	untracked     = "?"
	deleted       = "D"
	typeChange    = "T"
	unchanged     = "."
	gitlink       = "160000"
	symlinkMode   = "120000"
	catFile       = "cat-file"
	batchSize     = "--batch-check=%(objectname) %(objectsize)"
)

// statusModes retains Git octal modes from one porcelain v2 status record.
type statusModes struct {
	head     string // Octal mode in HEAD, or "000000" when absent.
	index    string // Octal mode in the index, or "000000" when absent.
	worktree string // Octal mode in the working tree, or "000000" when absent.
}

// statusMeta retains porcelain v2 modes and pinned Git blob object IDs for one changed path.
type statusMeta struct {
	modes    statusModes // Git octal modes for HEAD, index, and worktree.
	headOID  string      // Git blob OID in HEAD, or all zeroes when absent.
	indexOID string      // Git blob OID in the index, or all zeroes when absent.
}

// hasBlobOID reports whether a porcelain v2 object ID references an existing Git object.
func hasBlobOID(oid string) bool {
	return oid != "" && strings.Trim(oid, "0") != ""
}

// Status reads one checkout. Even a clean result includes branch metadata.
func (s *Review) Status(ctx context.Context, root string) (_ review.Status, err error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if dirErr := s.directory(root); dirErr != nil {
		return review.Status{}, dirErr
	}
	status, blobs, _, err := s.readStatus(ctx, root, mo.None[string](), true)
	if err != nil {
		return review.Status{}, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return review.Status{}, err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	if sizeErr := checkBlobSizes(ctx, root, status.Files, blobs); sizeErr != nil {
		return review.Status{}, sizeErr
	}
	for i := range status.Files {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return review.Status{}, ctxErr
		}
		inspectFile(dir, &status.Files[i])
	}
	for _, index := range []bool{true, false} {
		if countErr := countLines(ctx, root, status.Files, index); countErr != nil {
			return review.Status{}, countErr
		}
	}
	return status, nil
}

// readStatus runs git status with protected-path exclusions and parses porcelain v2 output.
// When only is set, meta returns the single admitted path's metadata; blobs is built only when indexBlobs is true.
func (s *Review) readStatus(
	ctx context.Context,
	root string,
	only mo.Option[string],
	indexBlobs bool,
) (status review.Status, blobs map[string][]int, meta statusMeta, err error) {
	if path, ok := only.Get(); ok && fs.ValidPath(path) && s.browser.files.IsDenied(filepath.Join(root, path)) {
		return review.Status{}, nil, statusMeta{}, review.ErrProtected
	}
	excluded, err := s.exclusions(ctx, root)
	if err != nil {
		return review.Status{}, nil, statusMeta{}, err
	}
	args := []string{statusCommand, porcelain, zeroTerminated, branchFlag, untrackedAll, findRenames, endOptions}
	out, err := gitOutput(ctx, root, nil, maxGitOutput, append(args, excluded...)...)
	if err != nil {
		return review.Status{}, nil, statusMeta{}, err
	}
	status, blobs, meta, err = s.parseStatus(root, string(out), only, indexBlobs)
	status.Restricted = status.Restricted || len(excluded) > 0
	return status, blobs, meta, err
}

// Git may read tracked content even during status (for example to run a
// clean filter). Exclude protected names from the index before that comparison.
func (s *Review) exclusions(ctx context.Context, root string) ([]string, error) {
	const literalExclude = ":(exclude,literal)"
	var paths []string
	err := readGit(ctx, root, nil, func(r io.Reader) error {
		return scanPaths(r, func(path string) error {
			if s.blocked(root, path) {
				paths = append(paths, literalExclude+path)
			}
			return nil
		})
	}, listFiles, zeroTerminated, cached)
	return paths, err
}

// parseHeader updates branch and unborn metadata from a porcelain v2 header line.
func parseHeader(status *review.Status, record string) {
	if name, ok := strings.CutPrefix(record, branchHeader); ok {
		status.Branch = mo.TupleToOption(name, name != detached)
	}
	if record == unbornHeader {
		status.Unborn = true
	}
}

// Porcelain and numstat both encode the second half of a rename as a
// separate NUL record. Never trim, unquote or split a path on whitespace.
func (s *Review) parseStatus(
	root, raw string,
	only mo.Option[string],
	indexBlobs bool,
) (status review.Status, blobs map[string][]int, meta statusMeta, err error) {
	status.Root = root
	if indexBlobs && only.IsNone() {
		blobs = make(map[string][]int)
	}
	positions := make(map[string]int)
	for raw != "" {
		var record string
		record, raw, _ = strings.Cut(raw, "\x00")
		if strings.HasPrefix(record, "#") {
			parseHeader(&status, record)
			continue
		}
		file, entryMeta, parseErr := parseEntry(record, &raw)
		if parseErr != nil {
			return review.Status{}, nil, statusMeta{}, parseErr
		}
		if path, selected := only.Get(); selected && path != file.Path {
			continue
		}
		if s.blocked(root, file.Path) || file.Original.IsSome() && s.blocked(root, file.Original.OrEmpty()) {
			if only.IsSome() {
				return review.Status{}, nil, statusMeta{}, review.ErrProtected
			}
			status.Restricted = true
			continue
		}
		// A staged deletion may have a new, untracked replacement at the same path.
		if i, ok := positions[file.Path]; ok {
			status.Files[i].Worktree = file.Worktree
			continue
		}
		positions[file.Path] = len(status.Files)
		if only.IsSome() {
			meta = entryMeta
		} else {
			indexEntryBlobs(blobs, entryMeta, file.Preview, len(status.Files))
		}
		status.Files = append(status.Files, file)
	}
	return status, blobs, meta, nil
}

// indexEntryBlobs records HEAD and index blob OIDs for full status size checks when blob indexing is enabled.
func indexEntryBlobs(blobs map[string][]int, entryMeta statusMeta, preview review.Preview, pos int) {
	if blobs == nil || preview != review.Text {
		return
	}
	for _, id := range [...]string{entryMeta.headOID, entryMeta.indexOID} {
		if hasBlobOID(id) {
			blobs[id] = append(blobs[id], pos)
		}
	}
}

// blocked reports whether path is invalid, the checkout root, or denied by hostfile policy.
func (s *Review) blocked(root, path string) bool {
	return !fs.ValidPath(path) || path == "." || s.browser.files.IsDenied(filepath.Join(root, path))
}

// parseEntry decodes one porcelain v2 status record and any following rename source path.
func parseEntry(record string, remaining *string) (review.Change, statusMeta, error) {
	var file review.Change
	file.Preview = review.Text
	kind, _, _ := strings.Cut(record, " ")
	const ordinary, renamed, unmerged = "1", "2", "u"
	const normalFields, renameFields, conflictFields = 9, 10, 11
	var count int
	switch kind {
	case untracked:
		file.Path = strings.TrimPrefix(record, "? ")
		file.Worktree.Status = untracked
		return file, statusMeta{}, nil
	case ordinary:
		count = normalFields
	case renamed:
		count = renameFields
	case unmerged:
		count = conflictFields
	default:
		return review.Change{}, statusMeta{}, fmt.Errorf("unknown status record: %q", record)
	}
	fields := strings.SplitN(record, " ", count)
	if len(fields) != count || len(fields[1]) != 2 {
		return review.Change{}, statusMeta{}, fmt.Errorf("invalid status record: %q", record)
	}
	file.Path = fields[count-1]
	file.Index.Status = strings.Trim(fields[1][:1], unchanged)
	file.Worktree.Status = strings.Trim(fields[1][1:], unchanged)
	if kind == renamed {
		original, rest, ok := strings.Cut(*remaining, "\x00")
		if !ok {
			return review.Change{}, statusMeta{}, errors.New("incomplete status rename")
		}
		file.Original = mo.Some(original)
		*remaining = rest
	}
	var entryMeta statusMeta
	if kind == ordinary || kind == renamed {
		entryMeta = statusMeta{
			modes: statusModes{
				head:     fields[3],
				index:    fields[4],
				worktree: fields[5],
			},
			headOID:  fields[6],
			indexOID: fields[7],
		}
	}
	switch {
	case kind == unmerged:
		file.Preview = review.Conflict
	case strings.HasPrefix(fields[2], "S") || fields[3] == gitlink || fields[4] == gitlink:
		file.Preview = review.Submodule
	}
	return file, entryMeta, nil
}

// Check stored objects too: deleting a huge file leaves no worktree file to stat.
func checkBlobSizes(ctx context.Context, root string, files []review.Change, blobs map[string][]int) error {
	if len(blobs) == 0 {
		return nil
	}
	var input strings.Builder
	for id := range blobs {
		input.WriteString(id)
		input.WriteByte('\n')
	}
	out, err := gitOutput(ctx, root, strings.NewReader(input.String()), maxGitOutput, catFile, batchSize)
	if err != nil {
		return err
	}
	for row := range strings.SplitSeq(strings.TrimSuffix(string(out), "\n"), "\n") {
		id, value, _ := strings.Cut(row, " ")
		size, parseErr := strconv.ParseInt(value, 10, 64)
		if parseErr != nil {
			return fmt.Errorf("read Git object size %q: %w", row, parseErr)
		}
		if size > maxContent {
			for _, i := range blobs[id] {
				files[i].Preview = review.Oversized
			}
		}
	}
	return nil
}
