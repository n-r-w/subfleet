package mcp

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"

	"github.com/samber/mo"

	controller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// ErrStaleCall rejects an effect after its originating binding or turn retired.
var ErrStaleCall = errors.New("managed call no longer belongs to this turn")

type callKey struct{}

// CallID retrieves only the daemon-assigned request identity, never an argument supplied by the model.
func CallID(ctx context.Context) string { id, _ := ctx.Value(callKey{}).(string); return id }

// WithCall carries the verified correlation across asynchronous command handoff.
func WithCall(ctx context.Context, id string) context.Context {
	if id == CallID(ctx) {
		return ctx
	}
	return context.WithValue(ctx, callKey{}, id)
}

const (
	activateCall   = "workflow_activate"
	transitionCall = "workflow_transition"
	exitCall       = "workflow_exit"
)

func invocation(tool string) Invocation {
	return Invocation{
		Tool:     tool,
		LocalIDs: nil,
		Any:      false,
		Timeout:  0,
	}
}

func (s *Service) beginCall(ctx context.Context, actor *delegation.Identity, call Invocation) (context.Context, error) {
	b, bound := controller.ManagedBinding(ctx).Get()
	if !bound && call.Tool != delegation.Start && call.Tool != delegation.Send && call.Tool != delegation.Wait {
		return ctx, nil
	}
	if bound {
		if err := s.sessions.FlushManagedOutput(ctx, b); err != nil {
			return ctx, err
		}
	}
	caller := CallOwner{
		Owner: actor.OrchestratorID.OrEmpty(),
		Epoch: mo.TupleToOption(b.Epoch, bound),
	}
	id := rand.Text()
	origin, err := s.calls.BeginCall(ctx, caller, id, call)
	if err != nil {
		return ctx, err
	}
	if bound {
		actor.Origin = origin
	}
	s.signals.CallCommitted(caller.Owner)
	return WithCall(ctx, id), nil
}

func (s *Service) finishCall(ctx context.Context, actor delegation.Identity, result WaitResult, cause error) {
	id := CallID(ctx)
	if id == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if err := s.calls.FinishCall(ctx, id, result, cause); err != nil {
		slog.ErrorContext(ctx, "record tool completion", "call", id, "error", err)
		return
	}
	s.signals.CallCommitted(actor.OrchestratorID.OrEmpty())
}
