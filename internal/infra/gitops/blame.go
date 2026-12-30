package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// blameTimeout bounds Git history traversal and any helpers spawned by blame.
const blameTimeout = 15 * time.Second

// blameTarget holds the verified checkout location and eligibility of a physical file.
type blameTarget struct {
	root         string                    // Verified checkout root when eligible.
	path         string                    // Slash-relative file path when eligible.
	availability webfile.BlameAvailability // Semantic outcome of target resolution.
}

// unavailableBlame reports a negative eligibility result with no checkout target.
func unavailableBlame(status webfile.BlameStatus) blameTarget {
	return blameTarget{
		root: "",
		path: "",
		availability: webfile.BlameAvailability{
			Status:  status,
			HeadOID: mo.None[string](),
		},
	}
}

// CheckBlameAvailability reports Git eligibility for a resolved file.
func (s *Service) CheckBlameAvailability(ctx context.Context, physicalPath string) (webfile.BlameAvailability, error) {
	target, err := s.resolveBlameTarget(ctx, physicalPath)
	return target.availability, err
}

// BlameFile attributes the supplied snapshot of a resolved file.
func (s *Service) BlameFile(ctx context.Context, physicalPath string, content []byte) (webfile.BlameResult, error) {
	target, err := s.resolveBlameTarget(ctx, physicalPath)
	if err != nil {
		return webfile.BlameResult{}, err
	}
	if unavailable := target.availability.Status.UnavailableError(); unavailable != nil {
		return webfile.BlameResult{}, unavailable
	}
	if len(content) == 0 {
		return webfile.BlameResult{}, nil
	}
	return runBlame(ctx, target, content, func(path string) bool { return s.pathError(target.root, path) == nil })
}

// resolveBlameTarget uses the same eligibility checks for a probe and a full blame request.
func (s *Service) resolveBlameTarget(ctx context.Context, physicalPath string) (blameTarget, error) {
	info, err := s.worktrees.InspectVerifiedCheckout(ctx, filepath.Dir(physicalPath))
	if err != nil {
		if errors.Is(err, workspace.ErrWorkingDirectoryProtected) || errors.Is(err, workspace.ErrWorktreeNotFound) {
			return unavailableBlame(webfile.BlameNotInRepository), nil
		}
		return blameTargetFailure(err)
	}
	if info.GitCommonDir.IsNone() || info.Root == "" {
		return unavailableBlame(webfile.BlameNotInRepository), nil
	}
	path, err := filepath.Rel(info.Root, physicalPath)
	path = filepath.ToSlash(path)
	if err != nil || s.pathError(info.Root, path) != nil {
		return unavailableBlame(webfile.BlameNotInRepository), nil
	}

	// Verify the history before checking index membership so unborn HEAD takes precedence.
	oid, err := s.worktrees.ResolveCommitOID(ctx, info.Root, head)
	if err != nil {
		if exited(err, gitFatal) && unbornHEAD(ctx, info.Root) {
			return unavailableBlame(webfile.BlameNoCommits), nil
		}
		return blameTargetFailure(errors.Join(err, ctx.Err()))
	}
	const nul = "\x00"
	raw, err := output(ctx, info.Root, read|literal, listFiles, zero, endOptions, path)
	if err != nil {
		return blameTargetFailure(err)
	}
	// A pathspec can match descendants of a former directory; only exact index entries count.
	for entry := range strings.SplitSeq(raw, nul) {
		if entry == path {
			return blameTarget{
				root: info.Root,
				path: path,
				availability: webfile.BlameAvailability{
					Status:  webfile.BlameAvailable,
					HeadOID: mo.Some(oid),
				},
			}, nil
		}
	}
	return unavailableBlame(webfile.BlameUntracked), nil
}

// blameTargetFailure classifies Git failures without suppressing underlying discovery diagnostics.
func blameTargetFailure(err error) (blameTarget, error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return blameTarget{}, errors.Join(webfile.ErrBlameTimeout, err)
	case errors.Is(err, exec.ErrNotFound):
		return unavailableBlame(webfile.BlameGitUnavailable), nil
	}
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return blameTarget{}, errors.Join(webfile.ErrBlameCommandFailed, err)
	}
	return blameTarget{}, err
}

// runBlame streams verified porcelain rows while retaining complete stderr and reaping the Git process.
func runBlame(
	ctx context.Context, target blameTarget, content []byte, allowPreviousPath func(string) bool,
) (webfile.BlameResult, error) {
	const config, noQuote, blame, porcelain, contents = "-c", "core.quotePath=false", "blame", "--porcelain", "--contents"
	const stdin = "-"
	ctx, cancel := context.WithTimeout(ctx, blameTimeout)
	defer cancel()
	cmd := gitCommand(ctx, target.root, read|literal, config, noQuote, blame, noTextconv, porcelain, contents, stdin,
		endOptions, target.path)
	gitworktree.KillProcessGroupOnCancel(cmd)
	var diagnostic bytes.Buffer
	cmd.Stdin, cmd.Stderr = bytes.NewReader(content), &diagnostic
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return webfile.BlameResult{}, blameCommandError(err, "")
	}
	defer func() { _ = stdout.Close() }()
	if err = cmd.Start(); err != nil {
		return webfile.BlameResult{}, blameCommandError(errors.Join(ctx.Err(), err), diagnostic.String())
	}
	stop := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stop()
	result, parseErr := parseBlamePorcelain(stdout, target.path, content, allowPreviousPath)

	// Abort promptly on a parser failure, but let Git's natural exit explain a short stream at EOF.
	interrupted := ctx.Err()
	abort := parseErr != nil && !errors.Is(parseErr, errBlameShortOutput) && interrupted == nil
	if abort {
		cancel()
	}
	waitErr := cmd.Wait()
	switch {
	case abort:
		err = parseErr
	case interrupted != nil:
		err = errors.Join(interrupted, waitErr)
	case ctx.Err() != nil || waitErr != nil:
		err = errors.Join(ctx.Err(), waitErr)
	default:
		err = parseErr
	}
	if err != nil {
		return webfile.BlameResult{}, blameCommandError(err, diagnostic.String())
	}
	return result, nil
}

// blameCommandError retains Git stderr while routing timeouts, missing Git and incompatible rows distinctly.
func blameCommandError(err error, stderr string) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		err = errors.Join(webfile.ErrBlameTimeout, err)
	case errors.Is(err, exec.ErrNotFound):
		err = errors.Join(webfile.ErrBlameGitUnavailable, err)
	case !errors.Is(err, webfile.ErrBlameIncompatibleContent) && !errors.Is(err, context.Canceled):
		err = errors.Join(webfile.ErrBlameCommandFailed, err)
	}
	return &gitops.CommandError{
		Cause:  fmt.Errorf("git blame: %w", err),
		Stderr: stderr,
	}
}
