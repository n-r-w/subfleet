package acp

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
)

// dispatchResponse correlates one incoming prompt response and arms an in-turn retry timer when planned.
func (p *protocol) dispatchResponse(ctx context.Context, frame framing.Envelope) {
	_, retry, err := p.sub.HandleResponse(ctx, frame)
	if loss, ok := errors.AsType[submission.ManagedSessionLossError](err); ok {
		p.loss = p.withStderr(loss)
		return
	}
	if err == nil && retry.Retry {
		slog.WarnContext(ctx, "retrying ACP turn after transient failure",
			slog.String("session_id", p.handle.request.ID),
			slog.Duration("delay", retry.Delay),
			slog.String("diagnostic", retry.Diagnostic),
		)
		p.armRetryTimer(retry)
	}
}

// retryChan returns the active retry timer channel or nil when no retry is pending.
func (p *protocol) retryChan() <-chan time.Time {
	if p.retryTimer == nil {
		return nil
	}
	return p.retryTimer.C
}

// armRetryTimer schedules one non-blocking retry wakeup on the protocol loop.
func (p *protocol) armRetryTimer(decision submission.TurnRetryDecision) {
	p.cancelRetryTimer()
	p.pendingRetry = &decision
	p.retryTimer = time.NewTimer(decision.Delay)
}

// cancelRetryTimer stops and clears any scheduled in-turn retry timer.
func (p *protocol) cancelRetryTimer() {
	if p.retryTimer != nil {
		p.retryTimer.Stop()
		p.retryTimer = nil
	}
	p.pendingRetry = nil
}

// fireRetry dispatches the scheduled retry prompt once its backoff delay elapses.
func (p *protocol) fireRetry(ctx context.Context) {
	if p.pendingRetry == nil {
		return
	}
	decision := *p.pendingRetry
	p.cancelRetryTimer()
	writeCtx, cancel := context.WithTimeout(ctx, p.timeouts.Session)
	defer cancel()
	err := p.sub.DispatchRetry(writeCtx, p.sessionID, decision.Prompt)
	// A refused commit leaves the turn pending for Stop. Only a failed dispatch or timeout loses the stream.
	if err != nil && ctx.Err() == nil && (!p.sub.RetryPending() || writeCtx.Err() != nil) {
		p.loss = p.withStderr(err)
		p.reportLoss(ctx)
	}
}
