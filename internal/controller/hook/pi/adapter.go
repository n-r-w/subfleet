// Package pi implements Subfleet runtime lifecycle hook codecs for Pi CLI.
package pi

import (
	"context"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
)

// Adapter integrates Pi CLI lifecycle hooks with Subfleet.
type Adapter struct{}

var _ hook.Adapter = (*Adapter)(nil)

// New creates a Pi hook adapter.
func New() *Adapter {
	return &Adapter{}
}

// Name returns the CLI identifier for Pi.
func (*Adapter) Name() string {
	return domainclient.Pi
}

// Hook processes one Pi CLI lifecycle hook event.
func (*Adapter) Hook(ctx context.Context, event string, runner hook.Runner, env hook.Env) ([]byte, error) {
	switch event {
	case domainclient.EventSessionStart:
		return handleSessionStart(ctx, runner, env)
	case domainclient.EventCompact:
		return handleCompact(ctx, runner, env)
	case domainclient.EventPostTool:
		return handlePostTool(runner, env)
	default:
		return nil, nil
	}
}
