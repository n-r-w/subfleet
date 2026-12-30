// Package gitops implements checkout Git operations using the Git CLI.
package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	gituc "github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Service operates on a checkout authorized by the calling use case.
type Service struct {
	files     *hostfile.Service
	worktrees *gitworktree.Service
}

// Service implements the read-only and mutating checkout ports.
var (
	_ gituc.GitExecutor       = (*Service)(nil)
	_ workbench.GitInspector  = (*Service)(nil)
	_ webfile.FileBlameReader = (*Service)(nil)
)

// New builds the Git adapter with the host file policy and shared worktree operations.
func New(files *hostfile.Service, worktrees *gitworktree.Service) *Service {
	return &Service{
		files:     files,
		worktrees: worktrees,
	}
}

// Git command options and output limits used by checkout operations.
const (
	gitBinary      = "git"
	endOptions     = "--"
	zero           = "-z"
	heads          = "refs/heads/"
	head           = "HEAD"
	noRenames      = "--no-renames"
	noExternal     = "--no-ext-diff"
	noTextconv     = "--no-textconv"
	maxOutput      = 8 << 20
	readTimeout    = 5 * time.Second
	writeTimeout   = 30 * time.Second
	pipeDrain      = 250 * time.Millisecond
	literalExclude = ":(exclude,literal)"
)

// commandMode controls index locks and how Git interprets path arguments.
type commandMode uint8

// Modes distinguish reads from writes and literal path arguments from explicit pathspec magic.
const (
	read    commandMode = 0
	write   commandMode = 1 << 0
	literal commandMode = 1 << 1
)

// cappedOutput retains a prefix without interrupting Git or hiding an actual command failure.
type cappedOutput struct {
	buf       bytes.Buffer // Retained output.
	limit     int          // Byte budget for the prefix.
	truncated bool         // More data was written than fits in the budget.
}

// cappedOutput accepts Git stdout as a writer.
var _ io.Writer = (*cappedOutput)(nil)

// Write retains only the prefix within the byte budget.
func (b *cappedOutput) Write(p []byte) (int, error) {
	remaining := max(0, b.limit-b.buf.Len())
	b.truncated = b.truncated || len(p) > remaining
	_, _ = b.buf.Write(p[:min(len(p), remaining)])
	return len(p), nil
}

// gitEnv strips inherited Git overrides before applying the checkout command environment.
func gitEnv(env []string, mode commandMode) []string {
	const gitPrefix, cLocale, noPrompt, noLocks = "GIT_", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"
	env = slices.DeleteFunc(env, func(v string) bool { return strings.HasPrefix(v, gitPrefix) })
	env = append(env, cLocale, noPrompt)
	if mode&write == 0 {
		env = append(env, noLocks)
	}
	return env
}

// gitCommand builds a sanitized checkout command with caller-selected execution bounds.
func gitCommand(ctx context.Context, root string, mode commandMode, args ...string) *exec.Cmd {
	const at, noPager, config, noMonitor = "-C", "--no-pager", "-c", "core.fsmonitor=false"
	const literalPaths = "--literal-pathspecs"
	options := []string{at, root, noPager, config, noMonitor}
	if mode&literal != 0 {
		options = append(options, literalPaths)
	}
	//nolint:gosec // G204: Git is fixed; callers use fixed subcommands and separate revision and path inputs.
	cmd := exec.CommandContext(ctx, gitBinary, append(options, args...)...)
	cmd.Env = gitEnv(cmd.Environ(), mode)
	return cmd
}

// run executes Git without a shell and retains original stderr for classified operation errors.
func run(ctx context.Context, root string, mode commandMode, in io.Reader, out io.Writer, args ...string) error {
	timeout := readTimeout
	if mode&write != 0 {
		timeout = writeTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := gitCommand(ctx, root, mode, args...)
	var diagnostic bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, &diagnostic
	cmd.WaitDelay = pipeDrain
	err := errors.Join(cmd.Run(), ctx.Err())
	const unreadable = "warning: could not open directory "
	if err == nil && strings.Contains(diagnostic.String(), unreadable) {
		err = errors.New("could not inspect the entire checkout")
	}
	if err != nil {
		return &gitops.CommandError{
			Cause:  fmt.Errorf("git %s: %w", args[0], err),
			Stderr: diagnostic.String(),
		}
	}
	return nil
}

// output obtains full metadata or fails when it exceeds the checkout observation limit.
func output(ctx context.Context, root string, mode commandMode, args ...string) (string, error) {
	buf := cappedOutput{
		buf:       bytes.Buffer{},
		limit:     maxOutput,
		truncated: false,
	}
	err := run(ctx, root, mode, nil, &buf, args...)
	if err == nil && buf.truncated {
		err = fmt.Errorf("git %s exceeded the output limit", args[0])
	}
	return buf.buf.String(), err
}

// exited reports a semantic Git exit code, not an interrupted observation.
func exited(err error, code int) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	exit, ok := errors.AsType[*exec.ExitError](err)
	return ok && exit.ExitCode() == code
}

// validPath accepts canonical checkout-relative paths outside Git's administrative directories.
func validPath(path string) bool {
	if !fs.ValidPath(path) || path == "." || strings.ContainsRune(path, 0) {
		return false
	}
	for component := range strings.SplitSeq(path, "/") {
		if strings.EqualFold(component, ".git") {
			return false
		}
	}
	return true
}

// pathError checks a Git path against the same lexical policy used for local checkout diffs.
func (s *Service) pathError(root, path string) error {
	if !validPath(path) {
		return fmt.Errorf("%w: %q", gitops.ErrInvalidPath, path)
	}
	if s.files.IsDenied(filepath.Join(root, path)) {
		return fmt.Errorf("%w: %q", review.ErrProtected, path)
	}
	return nil
}

// selected reports whether path is selected directly or through an ancestor directory.
func selected(path string, paths []string, all bool) bool {
	return all || slices.ContainsFunc(paths, func(p string) bool { return path == p || strings.HasPrefix(path, p+"/") })
}

// validateSelection checks each explicit selector before resolving its contents.
func (s *Service) validateSelection(root string, paths []string, all bool) error {
	if !all && len(paths) == 0 {
		return gitops.ErrInvalidPath
	}
	for _, path := range paths {
		if err := s.pathError(root, path); err != nil {
			return err
		}
	}
	return nil
}

// gitLine removes Git's record delimiter without changing the value.
func gitLine(s string) string { return strings.TrimSuffix(s, "\n") }
