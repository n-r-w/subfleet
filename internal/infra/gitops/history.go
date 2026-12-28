package gitops

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// History log formats and bounds are independent of working-tree diffs.
const (
	maxRecent    = 50
	logCommand   = "log"
	logFormat    = "--format=%H%x00%h%x00%s%x00%an%x00%ct"
	limitCount   = "-n"
	formatFields = 5
)

// RecentCommits returns bounded history; a checkout without its first commit has no records.
func (s *Service) RecentCommits(ctx context.Context, root string, limit int) ([]gitops.CommitSummary, error) {
	if limit <= 0 {
		return []gitops.CommitSummary{}, nil
	}
	tip, err := s.worktrees.ResolveCommitOID(ctx, root, head)
	if exited(err, gitFatal) && unbornHEAD(ctx, root) {
		return []gitops.CommitSummary{}, nil
	}
	if err != nil {
		return nil, err
	}
	return historyLog(ctx, root, tip, min(limit, maxRecent))
}

// historyLog parses Git's NUL-delimited commit metadata without parsing human-facing date formats.
func historyLog(ctx context.Context, root, ref string, limit int) ([]gitops.CommitSummary, error) {
	raw, err := output(ctx, root, read, logCommand, zero, logFormat, limitCount, strconv.Itoa(limit), ref, endOptions)
	if err != nil {
		return nil, err
	}
	fields := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	if len(fields)%formatFields != 0 {
		return nil, fmt.Errorf("invalid Git log record count: %d fields", len(fields))
	}
	commits := make([]gitops.CommitSummary, 0, len(fields)/formatFields)
	for i := 0; i < len(fields); i += formatFields {
		timestamp, parseErr := strconv.ParseInt(fields[i+4], 10, 64)
		if parseErr != nil {
			return nil, fmt.Errorf("invalid Git commit timestamp: %w", parseErr)
		}
		commits = append(commits, gitops.CommitSummary{
			OID:           fields[i],
			ShortOID:      fields[i+1],
			Subject:       fields[i+2],
			Author:        fields[i+3],
			CommittedAtMs: time.Unix(timestamp, 0).UnixMilli(),
		})
	}
	return commits, nil
}

// CommittedChanges lists admitted file changes relative to the selected base's merge base with HEAD.
func (s *Service) CommittedChanges(ctx context.Context, root, baseRef string) (gitops.CommittedChanges, error) {
	base, tip, err := s.resolvePair(ctx, root, baseRef, head)
	if err != nil {
		return gitops.CommittedChanges{}, err
	}
	span := comparison{
		revision: base + threeDots + tip,
		kind:     compareTrees,
	}
	files, err := s.comparisonFiles(ctx, root, span)
	if err != nil {
		return gitops.CommittedChanges{}, err
	}
	count, err := countCommits(ctx, root, base, tip)
	if err != nil {
		return gitops.CommittedChanges{}, err
	}
	return gitops.CommittedChanges{
		BaseRef:     baseRef,
		CommitCount: count,
		Files:       files,
	}, nil
}

// CommitDetail returns the selected commit and admitted files changed by that commit.
func (s *Service) CommitDetail(ctx context.Context, root, oid string) (gitops.CommitDetail, error) {
	oid, err := s.ResolveRefOID(ctx, root, oid)
	if err != nil {
		return gitops.CommitDetail{}, err
	}
	commits, err := historyLog(ctx, root, oid, 1)
	if err != nil {
		return gitops.CommitDetail{}, err
	}
	span := comparison{
		revision: oid,
		kind:     compareCommit,
	}
	files, err := s.comparisonFiles(ctx, root, span)
	if err != nil {
		return gitops.CommitDetail{}, err
	}
	return gitops.CommitDetail{
		CommitSummary: commits[0],
		Files:         files,
	}, nil
}

// comparisonKind selects a staged, historical range or individual commit Git diff.
type comparisonKind uint8

// Comparison kinds encode the Git invocation and scope for a diff.
const (
	compareTrees comparisonKind = iota
	compareCommit
	compareIndex
)

// comparison describes the fixed revision scope used for metadata, statistics and patches.
type comparison struct {
	revision string         // Trusted commit OID or range of OIDs, empty for an index comparison.
	kind     comparisonKind // Defines the command and baseline.
}

// args builds a diff that cannot use external diff programs or text conversions.
func (c comparison) args(options ...string) []string {
	const diffTree, rootCommit, omitCommit, recursive = "diff-tree", "--root", "--no-commit-id", "-r"
	const firstParent = "--diff-merges=first-parent"
	const noColor, noRelative, findRenames = "--no-color", "--no-relative", "-M"
	const srcPrefix, dstPrefix = "--src-prefix=a/", "--dst-prefix=b/"
	const fixedOptions = 14
	args := make([]string, 0, fixedOptions+len(options))
	switch c.kind {
	case compareCommit:
		args = append(args, diffTree, rootCommit, firstParent, omitCommit, recursive)
	case compareIndex:
		args = append(args, diffCommand, cached)
	case compareTrees:
		args = append(args, diffCommand)
	}
	args = append(args, noExternal, noTextconv, noColor, noRelative, findRenames, srcPrefix, dstPrefix)
	args = append(args, options...)
	if c.revision != "" {
		args = append(args, c.revision)
	}
	return append(args, endOptions)
}

// changedPaths reads name/status records, then separates admitted pairs from excluded endpoints.
func (s *Service) changedPaths(
	ctx context.Context, root string, c comparison,
) (files []gitops.CommittedFile, excluded []string, err error) {
	const nameStatus = "--name-status"
	raw, err := output(ctx, root, read, c.args(nameStatus, zero)...)
	if err != nil {
		return nil, nil, err
	}
	files = make([]gitops.CommittedFile, 0)
	for raw != "" {
		var file gitops.CommittedFile
		file, raw, err = parseNameStatus(raw)
		if err != nil {
			return nil, nil, err
		}
		paths := diffPaths(file)
		if s.deniedPair(root, paths) {
			for _, path := range paths {
				excluded = append(excluded, literalExclude+path)
			}
			continue
		}
		files = append(files, file)
	}
	return files, excluded, nil
}

// deniedPair rejects a rename or copy in its entirety if either endpoint is denied.
func (s *Service) deniedPair(root string, paths []string) bool {
	for _, path := range paths {
		if s.pathError(root, path) != nil {
			return true
		}
	}
	return false
}

// parseNameStatus decodes one record including both endpoints of renames and copies.
func parseNameStatus(raw string) (gitops.CommittedFile, string, error) {
	status, tail, ok := strings.Cut(raw, "\x00")
	if !ok {
		return gitops.CommittedFile{}, "", fmt.Errorf("invalid Git name-status record %q", status)
	}
	return nameStatusPaths(status, tail)
}

// nameStatusPaths decodes the paths common to NUL-delimited name-status and raw records.
func nameStatusPaths(status, tail string) (gitops.CommittedFile, string, error) {
	path, tail, pathOK := strings.Cut(tail, "\x00")
	if status == "" || !pathOK || path == "" {
		return gitops.CommittedFile{}, "", fmt.Errorf("invalid Git name-status record %q", status)
	}
	var old mo.Option[string]
	if status[0] == 'R' || status[0] == 'C' {
		old = mo.Some(path)
		path, tail, pathOK = strings.Cut(tail, "\x00")
		if !pathOK || path == "" {
			return gitops.CommittedFile{}, "", fmt.Errorf("invalid Git rename endpoint for %q", old.OrEmpty())
		}
	}
	return gitops.CommittedFile{
		Path:       path,
		OldPath:    old,
		Status:     status[:1],
		Added:      mo.None[int](),
		Removed:    mo.None[int](),
		Preview:    review.Text,
		Diagnostic: mo.None[string](),
	}, tail, nil
}

// diffPaths returns all endpoints necessary to preserve Git's rename pairing.
func diffPaths(file gitops.CommittedFile) []string {
	if old, ok := file.OldPath.Get(); ok {
		return []string{old, file.Path}
	}
	return []string{file.Path}
}

// comparisonFiles computes stats only after protected pairs are excluded.
func (s *Service) comparisonFiles(
	ctx context.Context, root string, c comparison,
) ([]gitops.CommittedFile, error) {
	files, excluded, err := s.changedPaths(ctx, root, c)
	if err != nil || len(files) == 0 {
		return files, err
	}
	raw, err := output(ctx, root, read, append(c.args(numstat, zero), excluded...)...)
	if err != nil {
		return nil, err
	}
	positions := make(map[string]int, len(files))
	for i := range files {
		positions[files[i].Path] = i
	}
	for raw != "" {
		row, tail, ok := strings.Cut(raw, "\x00")
		if !ok {
			return nil, fmt.Errorf("unterminated Git numstat record %q", row)
		}
		var path string
		path, raw, err = statPath(row, tail)
		if err != nil {
			return nil, err
		}
		if i, found := positions[path]; found {
			if statErr := applyStat(&files[i], row); statErr != nil {
				return nil, statErr
			}
		}
	}
	return files, nil
}

// Numstat's binary sentinel replaces both line counts for non-textual changes.
const (
	numstat    = "--numstat"
	binaryStat = "-"
)

// statPath locates the destination path and leaves the next numstat record unread.
func statPath(row, tail string) (path, remaining string, err error) {
	_, rest, _ := strings.Cut(row, "\t")
	_, path, ok := strings.Cut(rest, "\t")
	if ok && path != "" {
		return path, tail, nil
	}
	_, rest, oldOK := strings.Cut(tail, "\x00")
	path, tail, newOK := strings.Cut(rest, "\x00")
	if !ok || !oldOK || !newOK || path == "" {
		return "", "", fmt.Errorf("invalid Git numstat record %q", row)
	}
	return path, tail, nil
}

// applyStat attaches textual line counts or Git's binary classification.
func applyStat(file *gitops.CommittedFile, row string) error {
	added, rest, _ := strings.Cut(row, "\t")
	removed, _, _ := strings.Cut(rest, "\t")
	if added == binaryStat || removed == binaryStat {
		file.Preview = review.Binary
		return nil
	}
	n, err := strconv.Atoi(added)
	if err != nil {
		return fmt.Errorf("invalid Git added lines: %w", err)
	}
	m, err := strconv.Atoi(removed)
	if err != nil {
		return fmt.Errorf("invalid Git removed lines: %w", err)
	}
	file.Added, file.Removed = mo.Some(n), mo.Some(m)
	return nil
}
