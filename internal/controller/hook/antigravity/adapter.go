// Package antigravity implements Subfleet runtime lifecycle hook handling for Antigravity.
package antigravity

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet/internal/controller/hook"
)

const (
	// ClientName identifies the Antigravity adapter on the CLI.
	ClientName = "antigravity"

	// SubfleetServerKey is Subfleet's owned key in Antigravity's mcp_config.json, hooks.json, and lazy MCP calls.
	SubfleetServerKey = "subfleet"
)

//go:generate go tool mockgen -destination=catalog_mock_test.go -package=antigravity -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/catalog AvailabilityChecker

// Adapter integrates Antigravity's lifecycle hooks with Subfleet.
type Adapter struct{}

var _ hook.Adapter = (*Adapter)(nil)

// New creates an Antigravity hook adapter.
func New() *Adapter {
	return &Adapter{}
}

// Name returns the CLI identifier for Antigravity.
func (*Adapter) Name() string {
	return ClientName
}

// Hook processes one Antigravity lifecycle hook event.
func (*Adapter) Hook(ctx context.Context, event string, env hook.Env) ([]byte, error) {
	switch event {
	case EventSessionStart:
		return handleSessionStart(ctx, env)
	case EventPostTool:
		return handlePostTool(env)
	case EventPreInvocation:
		return handlePreInvocation(ctx, env)
	default:
		return nil, fmt.Errorf("unsupported antigravity hook event %q", event)
	}
}
