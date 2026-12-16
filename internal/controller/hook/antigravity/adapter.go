// Package antigravity implements Subfleet runtime lifecycle hook codecs for Antigravity.
package antigravity

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	infraantigravity "github.com/n-r-w/subfleet/internal/infra/antigravity"
)

// Adapter integrates Antigravity's lifecycle hooks with Subfleet.
type Adapter struct{}

var _ hook.Adapter = (*Adapter)(nil)

// New creates an Antigravity hook adapter.
func New() *Adapter {
	return &Adapter{}
}

// Name returns the CLI identifier for Antigravity.
func (*Adapter) Name() string {
	return infraantigravity.ClientName
}

// Hook processes one Antigravity lifecycle hook event.
func (*Adapter) Hook(ctx context.Context, event string, runner hook.Runner, env hook.Env) ([]byte, error) {
	switch event {
	case infraantigravity.EventSessionStart:
		return handleSessionStart(ctx, runner, env)
	case infraantigravity.EventPostTool:
		return handlePostTool(runner, env)
	case infraantigravity.EventPreInvocation:
		return handlePreInvocation(ctx, runner, env)
	default:
		return nil, fmt.Errorf("unsupported antigravity hook event %q", event)
	}
}
