package projectdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Git execution limits, environment overrides, and common command flags.
const (
	maxGitOutput    = 8 << 20
	maxGitError     = 64 << 10
	maxContent      = review.MaxPreviewBlobBytes
	maxPatch        = 2 << 20
	readTimeout     = 5 * time.Second
	gitEnvironment  = "GIT_"
	noLocks         = "GIT_OPTIONAL_LOCKS=0"
	localeC         = "LC_ALL=C"
	noPager         = "--no-pager"
	literalPaths    = "--literal-pathspecs"
	noMonitor       = "core.fsmonitor=false"
	topLevel        = "--show-toplevel"
	revParseCommand = "rev-parse"
	noIndex         = "--no-index"
	checkIgnore     = "check-ignore"
	stdinPaths      = "--stdin"
)

// errOutputLimit indicates that Git output exceeded the configured byte cap.
var errOutputLimit = errors.New("exceeded Git output limit")

// Review applies the same host policy as the transcript viewer.
type Review struct{ browser *Browser }

// Review supplies guarded discovery and bounded review reads.
var (
	_ workbench.ReviewFiles = (*Review)(nil)
	_ checkout.RootReader   = (*Review)(nil)
)

// NewReview creates a read-only checkout adapter.
func NewReview(files *hostfile.Service, homePath string) *Review {
	return &Review{browser: NewBrowser(files, homePath)}
}

// Reject a replaced directory rather than following an old physical location
// into a different checkout.
func (s *Review) directory(cwd string) error {
	if !filepath.IsAbs(cwd) {
		return review.ErrUnknownDirectory
	}
	actual, info, err := s.browser.files.ResolvePath(cwd)
	if hostfile.IsProtected(err) {
		return errors.Join(review.ErrProtected, err)
	}
	if errors.Is(err, os.ErrNotExist) {
		return errors.Join(review.ErrMissingDirectory, err)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return review.ErrMissingDirectory
	}
	if actual != cwd {
		return review.ErrStale
	}
	return nil
}

// Worktree identifies a checkout, not the Git common directory.
func (s *Review) Worktree(ctx context.Context, cwd string) (string, error) {
	if err := s.directory(cwd); err != nil {
		return "", err
	}
	out, err := gitOutput(ctx, cwd, nil, maxGitOutput, revParseCommand, topLevel)
	if err != nil {
		return "", err
	}
	root := strings.TrimSuffix(string(out), "\n")
	if checkErr := s.directory(root); checkErr != nil {
		return "", checkErr
	}
	return root, nil
}

// limitedOutput buffers stderr or stdout up to limit bytes before failing with errOutputLimit.
type limitedOutput struct {
	buf   bytes.Buffer // buf accumulates written bytes within limit.
	limit int          // limit is the maximum number of bytes accepted.
}

// Write appends p to buf or returns errOutputLimit if doing so would exceed limit.
func (b *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buf.Len() {
		return 0, errOutputLimit
	}
	return b.buf.Write(p)
}

// gitOutput runs a Git command in dir and returns up to limit bytes of stdout.
func gitOutput(ctx context.Context, dir string, in io.Reader, limit int, args ...string) ([]byte, error) {
	var out []byte
	err := readGit(ctx, dir, in, func(r io.Reader) error {
		var readErr error
		out, readErr = io.ReadAll(io.LimitReader(r, int64(limit)+1))
		if len(out) > limit {
			return errOutputLimit
		}
		return readErr
	}, args...)
	return out, err
}

// Discovery and review must both target cmd.Dir, not an inherited repository.
func checkoutEnv(cmd *exec.Cmd) []string {
	return append(
		slices.DeleteFunc(cmd.Environ(), func(v string) bool { return strings.HasPrefix(v, gitEnvironment) }),
		noLocks,
		localeC,
	)
}

// Git receives neither ambient repository overrides nor browser-selected options.
func readGit(ctx context.Context, dir string, in io.Reader, consume func(io.Reader) error, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	const configFlag = "-c"
	options := []string{noPager, configFlag, noMonitor}
	// Status builds its own literal exclusions. Check-ignore does not accept literal-pathspecs mode.
	if args[0] != statusCommand && args[0] != checkIgnore {
		options = append(options, literalPaths)
	}
	//nolint:gosec // G204: fixed Git commands; literal paths come only from the current status or index.
	cmd := exec.CommandContext(ctx, gitBinary, append(options, args...)...)
	cmd.Dir = dir
	cmd.Env = checkoutEnv(cmd)
	var diagnostic limitedOutput
	diagnostic.limit = maxGitError
	cmd.Stdin, cmd.Stderr = in, &diagnostic
	cmd.WaitDelay = gitTimeout
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err == nil {
		stop := context.AfterFunc(ctx, func() { _ = stdout.Close() })
		readErr := consume(stdout)
		stop()
		if readErr != nil {
			if ctx.Err() != nil {
				readErr = errors.Join(ctx.Err(), readErr)
			}
			cancel()
		}
		err = cmd.Wait()
		if readErr != nil {
			return readErr
		}
	}
	if ctx.Err() != nil {
		return errors.Join(ctx.Err(), err)
	}
	return gitResult(args, in, diagnostic.buf.Bytes(), err)
}

// gitResult normalizes Git exit errors and unreadable-directory warnings into domain errors.
func gitResult(args []string, in io.Reader, diagnostic []byte, err error) error {
	if err == nil {
		// Git exits successfully even when directory traversal skips unreadable files.
		const unreadable = "warning: could not open directory "
		if bytes.Contains(diagnostic, []byte(unreadable)) {
			return fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(diagnostic)))
		}
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return errors.Join(review.ErrGitUnavailable, err)
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if exit.ExitCode() == 1 && in != nil && (args[0] == checkIgnore || slices.Contains(args, noIndex)) {
			return nil
		}
		if outsideRepository.Match(diagnostic) {
			err = errors.Join(review.ErrNotRepository, err)
		}
	}
	return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(diagnostic)))
}
