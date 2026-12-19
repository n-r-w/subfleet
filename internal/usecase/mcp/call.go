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
		Any:      false,
		Timeout:  0,
	}
}

// beginCall flushes managed output when bound, journals the call, and publishes a commit signal.
func (s *Service) beginCall(
	ctx context.Context, actor *delegation.Identity, binding mo.Option[delegation.ManagedBinding], call Invocation,
) (SessionCall, error) {
	b, bound := binding.Get()
	if !bound && call.Tool != delegation.Start && call.Tool != delegation.Send && call.Tool != delegation.Wait {
		return SessionCall{}, nil
	}
	if bound {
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
	ctx context.Context, call SessionCall, result WaitResult, cause error,
) {
	id, ok := call.ID.Get()
	if !ok {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if err := s.calls.FinishCall(ctx, id, result, cause); err != nil {
		slog.ErrorContext(ctx, "record tool completion", "call", id, "error", err)
		return
	}
	s.signals.CallCommitted(call.Owner)
}
