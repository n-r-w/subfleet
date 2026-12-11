// Package gitproject identifies local repositories across linked worktrees.
package gitproject

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/samber/mo"
)

const (
	gitBinary  = "git"           // gitBinary names the Git executable used for discovery.
	gitTimeout = 2 * time.Second // gitTimeout bounds a local repository lookup.
)

// outsideRepository recognizes Git's non-repository diagnostic, including its mount-boundary form.
var outsideRepository = regexp.MustCompile(
	`^fatal: not a git repository \((or any of the parent directories\): \.git|` +
		`or any parent up to mount point [^\n]+\)\nStopping at filesystem boundary ` +
		`\(GIT_DISCOVERY_ACROSS_FILESYSTEM not set\)\.)\s*$`,
)

// CommonDir returns the physical Git common directory, or no value outside a repository.
func CommonDir(ctx context.Context, cwd string) (mo.Option[string], error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	const revParse, absolute, commonDir, locale = "rev-parse", "--path-format=absolute", "--git-common-dir", "LC_ALL=C"
	cmd := exec.CommandContext(ctx, gitBinary, revParse, absolute, commonDir)
	cmd.Dir = cwd
	cmd.Env = append(cmd.Environ(), locale)
	out, err := cmd.Output()
	if err != nil {
		if failed, ok := errors.AsType[*exec.ExitError](err); ok && failed.ExitCode() == 128 {
			if outsideRepository.Match(failed.Stderr) {
				return mo.None[string](), nil
			}
			return mo.None[string](), fmt.Errorf(
				"discover Git common directory: %w: %s",
				err,
				strings.TrimSpace(string(failed.Stderr)),
			)
		}
		return mo.None[string](), fmt.Errorf("discover Git common directory: %w", errors.Join(err, ctx.Err()))
	}
	path, err := filepath.EvalSymlinks(strings.TrimSuffix(string(out), "\n"))
	if err != nil {
		return mo.None[string](), fmt.Errorf("resolve Git common directory: %w", err)
	}
	return mo.Some(path), nil
}
