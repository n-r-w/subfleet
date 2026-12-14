// Package antigravity implements Subfleet client setup and hook handling for Antigravity.
package antigravity

import (
	"context"
	"fmt"
	"io"

	"github.com/n-r-w/subfleet/internal/controller/client"
)

const (
	// ClientName identifies the Antigravity adapter on the CLI.
	ClientName = "antigravity"
)

//go:generate go tool mockgen -destination=catalog_mock_test.go -package=antigravity -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/catalog AvailabilityChecker

// Adapter integrates Antigravity's MCP configuration and lifecycle hooks with Subfleet.
type Adapter struct{}

var _ client.Adapter = (*Adapter)(nil)

// New creates an Antigravity client adapter.
func New() *Adapter {
	return &Adapter{}
}

// Name returns the CLI identifier for Antigravity.
func (*Adapter) Name() string {
	return ClientName
}

// Setup configures or uninstalls Subfleet in Antigravity's mcp_config.json and hooks.json.
func (*Adapter) Setup(ctx context.Context, opts client.SetupOptions, out io.Writer) error {
	return runSetup(ctx, opts, out)
}

// Hook processes one Antigravity lifecycle hook event.
func (*Adapter) Hook(ctx context.Context, event string, env client.HookEnv) ([]byte, error) {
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
