package mcp

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// ErrStaleCall rejects an effect after its originating binding or turn retired.
var ErrStaleCall = errors.New("managed call no longer belongs to this turn")

// Tool names recorded in the call journal for workflow mutations.
const (
	activateCall   = "workflow_activate"
	transitionCall = "workflow_transition"
	exitCall       = "workflow_exit"
)

// invocation builds an Invocation with only the tool name populated.
func invocation(tool string) Invocation {
	return Invocation{
		Tool:     tool,
		LocalIDs: nil,
		Timeout:  0,
	}
}

// beginCall flushes managed output when bound, journals the call, and publishes a commit signal.
func (s *Service) beginCall(
	ctx context.Context, actor *delegation.Identity, binding mo.Option[delegation.ManagedBinding], call Invocation,
) (SessionCall, error) {
	b, bound := binding.Get()
	if !bound && !delegation.IsVerifiedTool(call.Tool) {
		return SessionCall{}, nil
	}
	if bound {
		if b.AutomaticDelivery && call.Tool == delegation.Wait {
			call.Tool = delegation.AutomaticWait
		}
		if err := s.sessions.FlushManagedOutput(ctx, b); err != nil {
			return SessionCall{}, err
		}
	}
	caller := CallOwner{
		Owner: actor.OrchestratorID.OrEmpty(),
		Epoch: mo.TupleToOption(b.Epoch, bound),
	}
	id := rand.Text()
	origin, err := s.calls.BeginCall(ctx, caller, id, call)
	if err != nil {
		return SessionCall{}, err
	}
	if bound {
		actor.Origin = origin
	}
	s.signals.CallCommitted(caller.Owner)
	return SessionCall{
		Owner: caller.Owner,
		ID:    mo.Some(id),
	}, nil
}

// finishCall records the outcome of a journaled call without propagating request cancellation.
func (s *Service) finishCall(
	ctx context.Context, call SessionCall, wait mo.Option[WaitResult], cause error,
) {
	id, ok := call.ID.Get()
	if !ok {
		return
	}
	completion := classifyCompletion(ctx, wait, cause)
	ctx = context.WithoutCancel(ctx)
	if err := s.calls.FinishCall(ctx, id, completion); err != nil {
		slog.ErrorContext(ctx, "record tool completion", "call", id, "error", err)
		return
	}
	s.signals.CallCommitted(call.Owner)
}

// classifyCompletion separates caller cancellation from failure before detaching the request context.
func classifyCompletion(reqCtx context.Context, wait mo.Option[WaitResult], cause error) CallCompletion {
	if cause == nil {
		return CallCompletion{
			Wait:       wait,
			Canceled:   false,
			Diagnostic: "",
		}
	}
	if cause == context.Canceled { //nolint:errorlint // Wrapped and joined errors must retain their diagnostics.
		reqCause := context.Cause(reqCtx)
		// The MCP SDK wraps context.Canceled when the peer sends a cancellation notification.
		if errors.Is(reqCause, context.Canceled) {
			return CallCompletion{
				Wait:       mo.None[WaitResult](),
				Canceled:   true,
				Diagnostic: "",
			}
		}
		if reqCause != nil {
			cause = reqCause
		}
	}
	return CallCompletion{
		Wait:       mo.None[WaitResult](),
		Canceled:   false,
		Diagnostic: cause.Error(),
	}
}
