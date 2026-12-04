// Package watch observes the local Operator API in an interactive terminal.
package watch

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	gitBinary     = "git"           // gitBinary names the Git executable used to discover linked checkouts.
	gitTimeout    = 2 * time.Second // gitTimeout bounds startup discovery.
	worktreeField = "worktree "     // worktreeField prefixes the path in a porcelain record.
	bareField     = "bare"          // bareField marks the administrative repository without a checkout.
)

// outsideRepository recognizes Git's non-repository diagnostic, including its mount-boundary form.
var outsideRepository = regexp.MustCompile(
	`^fatal: not a git repository \((or any of the parent directories\): \.git|` +
		`or any parent up to mount point [^\n]+\)\nStopping at filesystem boundary ` +
		`\(GIT_DISCOVERY_ACROSS_FILESYSTEM not set\)\.)\s*$`,
)

// discoverProject uses physical checkout paths, or the physical invocation directory outside Git.
func discoverProject(ctx context.Context, cwd string) ([]string, error) {
	physical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, fmt.Errorf("resolve watch directory: %w", err)
	}
	query, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(query, gitBinary, "worktree", "list", "--porcelain", "-z")
	cmd.Dir = physical
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		if failed, ok := errors.AsType[*exec.ExitError](err); ok && failed.ExitCode() == 128 {
			if outsideRepository.Match(failed.Stderr) {
				return []string{physical}, nil
			}
			return nil, fmt.Errorf("list Git worktrees: %w: %s", err, strings.TrimSpace(string(failed.Stderr)))
		}
		return nil, fmt.Errorf("list Git worktrees: %w", errors.Join(err, query.Err()))
	}
	roots, err := parseWorktrees(string(out))
	if err != nil {
		return nil, err
	}
	for i, root := range roots {
		roots[i], err = filepath.EvalSymlinks(root)
		if err != nil {
			return nil, fmt.Errorf("resolve Git worktree %q: %w", root, err)
		}
	}
	return slices.Compact(roots), nil
}

// parseWorktrees reads unquoted paths and skips bare and prunable worktree records.
func parseWorktrees(out string) ([]string, error) {
	var roots []string
	for record := range strings.SplitSeq(out, "\x00\x00") {
		path, tail, _ := strings.Cut(record, "\x00")
		root, ok := strings.CutPrefix(path, worktreeField)
		if !ok || !filepath.IsAbs(root) {
			continue
		}
		fields := strings.Split(tail, "\x00")
		if slices.ContainsFunc(fields, func(field string) bool {
			const prunableField = "prunable"
			return field == bareField || field == prunableField || strings.HasPrefix(field, prunableField+" ")
		}) {
			continue
		}
		roots = append(roots, root)
	}
	if len(roots) == 0 {
		return nil, errors.New("no working trees reported by git")
	}
	return roots, nil
}
