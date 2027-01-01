package liveworkspace

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"time"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// nextRetryDelay shares the same capped sequence for native registration and owner rediscovery.
func nextRetryDelay(previous time.Duration) time.Duration {
	return min(max(time.Second, previous*retryMultiplier), maxRetry)
}

// resolutionFailed reports an unavailable binding and retries only while its visible owner is still current.
func (s *Service) resolutionFailed(state *interestState, err error) {
	slog.DebugContext(context.Background(), "resolve monitor target", "error", err)
	if state.interest.Token != "" {
		s.update(state, web.MonitorUnavailable, reasonGrant, web.ErrFileGrantInvalid.Error())
		return
	}
	s.update(state, web.MonitorUnavailable, reasonTarget, monitorCause(err))
	if !retryableResolution(err) || !state.feed.visible || state.resolveRetry != nil {
		return
	}
	state.resolveDelay = nextRetryDelay(state.resolveDelay)
	state.resolveRetry = s.clock.AfterFunc(state.resolveDelay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		state.resolveRetry = nil
		if !state.feed.closed && state.feed.visible && state.feed.interests[state.interest.Key] == state {
			s.recheckBindings(state)
		}
	})
}

// retryableResolution treats definite policy and logical ownership refusals differently from transient I/O.
func retryableResolution(err error) bool {
	for _, terminal := range []error{
		context.Canceled, fs.ErrPermission, web.ErrBrowserProtectedPath, web.ErrBrowserInvalidInput,
		web.ErrBrowserPermissionDenied,
		review.ErrUnknownTask, review.ErrUnknownSession,
		web.ErrUnknownTask, web.ErrUnknownSession, web.ErrUnknownProject, web.ErrUnknownWorktree,
		review.ErrNotRepository, review.ErrProtected, review.ErrUnknownDirectory, workspace.ErrWorkingDirectoryProtected,
		workspace.ErrProjectNotFound, workspace.ErrWorktreeNotFound, workspace.ErrWorktreeRemoved, workspace.ErrNotGitProject,
	} {
		if errors.Is(err, terminal) {
			return errors.Is(err, workspace.ErrStaleCheckout)
		}
	}
	return true
}

// pauseResolution cancels outstanding lookup and its backoff without releasing healthy coverage.
func (state *interestState) pauseResolution() {
	if state.resolveRetry != nil {
		state.resolveRetry.Stop()
		state.resolveRetry = nil
	}
	if state.recheckCancel != nil {
		state.recheckCancel()
		state.recheckCancel = nil
	}
}
