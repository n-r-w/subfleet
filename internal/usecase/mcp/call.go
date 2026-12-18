package mcp

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"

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
	startCall      = "subagent_start"
	sendCall       = "subagent_send"
	waitCall       = "subagent_wait"
	activateCall   = "workflow_activate"
	transitionCall = "workflow_transition"
	exitCall       = "workflow_exit"
)

func (s *Service) beginCall(ctx context.Context, actor *delegation.Identity, tool string) (context.Context, error) {
	b, bound := controller.ManagedBinding(ctx).Get()
	if !bound {
		return ctx, nil
	}
	id := rand.Text()
	origin, err := s.calls.BeginCall(ctx, b, id, tool)
	if err != nil {
		return ctx, err
	}
	actor.Origin = origin
	s.signals.CallCommitted(b.Owner)
	return WithCall(ctx, id), nil
}

func (s *Service) finishCall(ctx context.Context, actor delegation.Identity, cause error) {
	id := CallID(ctx)
	if id == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if err := s.calls.FinishCall(ctx, id, cause); err != nil {
		slog.ErrorContext(ctx, "record managed tool completion", "call", id, "error", err)
		return
	}
	s.signals.CallCommitted(actor.OrchestratorID.OrEmpty())
}
