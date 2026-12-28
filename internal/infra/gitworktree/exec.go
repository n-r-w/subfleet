package gitworktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Git execution limits and common argument conventions.
const (
	gitBinary          = "git"
	localTimeout       = 3 * time.Second
	fetchTimeout       = 30 * time.Second
	mutationTimeout    = 15 * time.Second
	pipeDrainTimeout   = 250 * time.Millisecond
	gitEnvPrefix       = "GIT_"
	endOptions         = "--"
	endRevisionOptions = "--end-of-options"
	zeroTerminated     = "-z"
	revParse           = "rev-parse"
	worktreeCommand    = "worktree"
	symbolicRef        = "symbolic-ref"
	localRefPrefix     = "refs/heads/"
	remoteRefPrefix    = "refs/remotes/"
	gitFatalExit       = 128
	gitDirOption       = "--git-dir="
	gitChangeDirectory = "-C"
)

// sanitizedEnv removes inherited Git variables and applies command-specific overrides.
func sanitizedEnv(env, overrides []string) []string {
	return append(slices.DeleteFunc(env, func(v string) bool {
		if strings.HasPrefix(v, gitEnvPrefix) {
			return true
		}
		key, _, _ := strings.Cut(v, "=")
		return slices.ContainsFunc(overrides, func(override string) bool {
			return strings.HasPrefix(override, key+"=")
		})
	}), overrides...)
}

// killProcessGroupOnCancel sends cancellation to the command and its ordinary descendants.
func killProcessGroupOnCancel(cmd *exec.Cmd) {
	//nolint:exhaustruct_v5 // The process deliberately inherits all OS defaults except its process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = pipeDrainTimeout
}

// gitAt runs a Git operation from a checkout or, for pathless commands, the ambient directory.
func gitAt(ctx context.Context, timeout time.Duration, dir string, args ...string) (string, error) {
	var scope []string
	if dir != "" {
		scope = []string{gitChangeDirectory, dir}
	}
	return runGit(ctx, timeout, scope, args)
}

// runGit executes Git without supplying input on stdin.
func runGit(ctx context.Context, timeout time.Duration, scope, args []string) (string, error) {
	return runGitInput(ctx, timeout, scope, args, nil)
}

// runGitInput strips inherited repository overrides and retains complete stderr on errors.
func runGitInput(ctx context.Context, timeout time.Duration, scope, args []string, input io.Reader) (string, error) {
	return runGitCommand(ctx, timeout, scope, args, input, true)
}

// runGitCommand runs Git with optional index locking only when the caller permits it.
func runGitCommand(
	ctx context.Context, timeout time.Duration, scope, args []string, input io.Reader, noOptionalLocks bool,
) (string, error) {
	const noPager, configFlag, noMonitor = "--no-pager", "-c", "core.fsmonitor=false"
	const noLocks, localeC, noPrompt = "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0"
	const gitFailure = "git %s: %w\n%s"
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	options := append([]string{noPager, configFlag, noMonitor}, scope...)
	//nolint:gosec // G204: fixed executable and subcommands with operation-specific argument boundaries.
	cmd := exec.CommandContext(ctx, gitBinary, append(options, args...)...)
	overrides := []string{localeC, noPrompt}
	if noOptionalLocks {
		overrides = append(overrides, noLocks)
	}
	cmd.Env = sanitizedEnv(cmd.Environ(), overrides)
	cmd.Stdin = input
	killProcessGroupOnCancel(cmd)
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	out, err := cmd.Output()
	if err = errors.Join(err, ctx.Err()); err != nil {
		return "", fmt.Errorf(gitFailure, args[0], err, diagnostic.String())
	}
	// Git can exit successfully after silently omitting unreadable folders from status.
	const unreadable = "warning: could not open directory "
	if bytes.Contains(diagnostic.Bytes(), []byte(unreadable)) {
		return "", fmt.Errorf("git %s: %s", args[0], diagnostic.String())
	}
	return string(out), nil
}

// gitExit reports a semantic Git exit code without mistaking cancellation for a negative result.
func gitExit(err error, code int) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	exit, ok := errors.AsType[*exec.ExitError](err)
	return ok && exit.ExitCode() == code
}

// stripLineEnding removes only Git's delimiter, preserving leading and trailing path bytes.
func stripLineEnding(out string) string { return strings.TrimSuffix(out, "\n") }
