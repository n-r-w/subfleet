// Package codex implements Subfleet runtime lifecycle hook codecs for Codex CLI.
package codex

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	"github.com/n-r-w/subfleet/internal/domain/client"
)

// Adapter integrates Codex CLI lifecycle hooks with Subfleet.
type Adapter struct{}

var _ hook.Adapter = (*Adapter)(nil)

// New creates a Codex hook adapter.
func New() *Adapter {
	return &Adapter{}
}

// Name returns the CLI identifier for Codex.
func (*Adapter) Name() string {
	return client.Codex
}

// Hook processes one Codex CLI lifecycle hook event.
func (*Adapter) Hook(ctx context.Context, event string, runner hook.Runner, env hook.Env) ([]byte, error) {
	switch event {
	case client.EventSessionStart:
		return handleSessionStart(ctx, runner, env)
	case client.EventPostTool:
		return handlePostTool(runner, env)
	case client.EventPreTool:
		return handlePreTool(env)
	default:
		return nil, fmt.Errorf("unsupported codex hook event %q", event)
	}
}
