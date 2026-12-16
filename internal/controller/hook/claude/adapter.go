// Package claude implements Subfleet runtime lifecycle hook codecs for Claude Code.
package claude

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	"github.com/n-r-w/subfleet/internal/domain/client"
)

// Adapter integrates Claude Code lifecycle hooks with Subfleet.
type Adapter struct{}

var _ hook.Adapter = (*Adapter)(nil)

// New creates a Claude Code hook adapter.
func New() *Adapter {
	return &Adapter{}
}

// Name returns the CLI identifier for Claude Code.
func (*Adapter) Name() string {
	return client.Claude
}

// Hook processes one Claude Code lifecycle hook event.
func (*Adapter) Hook(ctx context.Context, event string, runner hook.Runner, env hook.Env) ([]byte, error) {
	switch event {
	case client.EventSessionStart:
		return handleSessionStart(ctx, runner, env)
	case client.EventPostTool:
		return handlePostTool(runner, env)
	default:
		return nil, fmt.Errorf("unsupported claude hook event %q", event)
	}
}
