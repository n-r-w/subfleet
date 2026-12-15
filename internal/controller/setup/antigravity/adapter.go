// Package antigravity implements Subfleet host client setup for Antigravity.
package antigravity

import (
	"context"
	"io"

	aghook "github.com/n-r-w/subfleet/internal/controller/hook/antigravity"
	"github.com/n-r-w/subfleet/internal/controller/setup"
)

// Adapter integrates Antigravity's MCP, hooks, and orchestrator agent setup with Subfleet.
type Adapter struct{}

var _ setup.Adapter = (*Adapter)(nil)

// New creates an Antigravity setup adapter.
func New() *Adapter {
	return &Adapter{}
}

// Name returns the CLI identifier for Antigravity.
func (*Adapter) Name() string {
	return aghook.ClientName
}

// Setup configures or uninstalls Subfleet in Antigravity's mcp_config.json, hooks.json, and agent definitions.
func (*Adapter) Setup(ctx context.Context, opts setup.Options, out io.Writer) error {
	return runSetup(ctx, opts, out)
}
