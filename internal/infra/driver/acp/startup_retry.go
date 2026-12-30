package acp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Operator-facing status templates for ephemeral startup retry progress.
const (
	startupRetryWaitFmt       = "Retrying startup (%d/%d in %s)"
	startupRetryActiveFmt     = "Retrying startup (%d/%d)"
	startupRetryCauseSuffix   = " · "
	startupRetryDelayMinSec   = "%dm %ds"
	startupRetryDelayMin      = "%dm"
	startupRetryDelaySec      = "%ds"
	startupRetryDelayMillisec = "%dms"
)

// retryHandle wraps a delegated ACP handle so retryable startup validation failures close the failed
// subprocess and retry in a fresh subprocess before any prompt is submitted. The execution worker
// serializes all AgentHandle methods on one handle and cancels startup retries via the operation ctx.
type retryHandle struct {
	// snapshot holds the immutable launch configuration passed to StartupRetrier.
	snapshot LaunchSnapshot
	// retrier owns the profile's startup retry policy and backoff loop.
	retrier StartupRetrier
	// spawn creates a fresh subprocess handle for each startup retry attempt.
	spawn func(context.Context) (*handle, error)
	// current is the active underlying subprocess handle, or nil after a failed attempt is closed.
	current *handle
	// opened marks that initial session acquisition succeeded so later Submit calls run directly.
	opened bool
}

// Compile-time check that retryHandle satisfies the delegated AgentHandle contract.
var _ executionuc.AgentHandle = (*retryHandle)(nil)

// newRetryHandle wraps an initially spawned handle with fresh-process startup retry support.
func newRetryHandle(
	initial *handle,
	snapshot LaunchSnapshot,
	retrier StartupRetrier,
	spawn func(context.Context) (*handle, error),
) *retryHandle {
	return &retryHandle{
		snapshot: snapshot,
		retrier:  retrier,
		spawn:    spawn,
		current:  initial,
		opened:   false,
	}
}

// ConfirmResume reopens the saved session, restarting a fresh subprocess on retryable startup failures.
func (r *retryHandle) ConfirmResume(ctx context.Context, req executionuc.LaunchRequest) error {
	return r.runStartup(ctx, func(attemptCtx context.Context, h *handle) error {
		return h.ConfirmResume(attemptCtx, req)
	})
}

// Submit opens a new session on cold start under StartupRetrier, then dispatches the prompt using the
// caller's operation context outside the startup retry budget.
func (r *retryHandle) Submit(ctx context.Context, input executionuc.Input, warm bool) error {
	if !warm && !r.opened {
		if err := r.runStartup(ctx, func(attemptCtx context.Context, h *handle) error {
			return h.openSession(attemptCtx)
		}); err != nil {
			return err
		}
	}
	if r.current == nil {
		return context.Canceled
	}
	return r.current.Submit(ctx, input, warm)
}

// Interrupt forwards interruption to the active subprocess handle when present.
func (r *retryHandle) Interrupt(ctx context.Context) ([]executionuc.DriverEvent, error) {
	if r.current == nil {
		return nil, nil
	}
	return r.current.Interrupt(ctx)
}

// Close terminates the active subprocess handle once and clears the reference.
func (r *retryHandle) Close() error {
	h := r.current
	r.current = nil
	if h == nil {
		return nil
	}
	return h.Close()
}

// runStartup executes op directly once opened, or runs attempt 1's initialize outside the retry budget
// and retries retryable session validation failures across fresh subprocesses.
func (r *retryHandle) runStartup(ctx context.Context, op func(context.Context, *handle) error) error {
	if r.current == nil {
		return context.Canceled
	}
	if r.opened {
		return op(ctx, r.current)
	}
	// Run attempt 1's initialize under the caller context so handshake time stays outside startup_retry_timeout.
	if initErr := r.current.initialize(ctx); initErr != nil {
		return initErr
	}
	sessionID := r.current.request.ID
	return r.retrier.RetryStartup(ctx, r.snapshot, sessionID, func(attemptCtx context.Context) error {
		h, err := r.prepareAttemptHandle(attemptCtx)
		if err != nil {
			return err
		}
		if err = op(attemptCtx, h); err == nil {
			r.opened = true
			return nil
		}
		if _, retryable := errors.AsType[*RetryableStartupError](err); retryable {
			r.current = nil
			return closeFailedStartupAttempt(h, err)
		}
		return err
	}, nil)
}

// prepareAttemptHandle reuses the pre-initialized handle on attempt 1 and spawns a fresh handle after teardown.
func (r *retryHandle) prepareAttemptHandle(ctx context.Context) (*handle, error) {
	if r.current != nil {
		return r.current, nil
	}
	h, err := r.spawn(ctx)
	if h == nil {
		return nil, err
	}
	if err != nil {
		return nil, errors.Join(err, h.Close())
	}
	r.current = h
	return h, nil
}

// formatStartupRetryStatus formats one startup retry lifecycle event as single-line operator status text.
func formatStartupRetryStatus(ev StartupRetryEvent) string {
	var prefix string
	if ev.Delay > 0 {
		prefix = fmt.Sprintf(startupRetryWaitFmt, ev.NextAttempt, ev.MaxAttempts, formatRetryDelay(ev.Delay))
	} else {
		prefix = fmt.Sprintf(startupRetryActiveFmt, ev.NextAttempt, ev.MaxAttempts)
	}
	if ev.Cause == nil {
		return prefix
	}
	cause := strings.Join(strings.Fields(ev.Cause.Error()), " ")
	if cause == "" {
		return prefix
	}
	return prefix + startupRetryCauseSuffix + cause
}

// formatRetryDelay renders a retry backoff duration cleanly for human reading.
func formatRetryDelay(d time.Duration) string {
	if d < time.Second {
		ms := max(d.Round(time.Millisecond)/time.Millisecond, 1)
		return fmt.Sprintf(startupRetryDelayMillisec, ms)
	}
	rounded := d.Round(time.Second)
	if rounded >= time.Minute {
		minutes := rounded / time.Minute
		secs := (rounded % time.Minute) / time.Second
		if secs == 0 {
			return fmt.Sprintf(startupRetryDelayMin, minutes)
		}
		return fmt.Sprintf(startupRetryDelayMinSec, minutes, secs)
	}
	return fmt.Sprintf(startupRetryDelaySec, rounded/time.Second)
}
