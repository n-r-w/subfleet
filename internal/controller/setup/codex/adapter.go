// Package codex implements Subfleet host client setup for Codex CLI.
package codex

import (
	"context"
	"io"

	hookcodex "github.com/n-r-w/subfleet/internal/controller/hook/codex"
	"github.com/n-r-w/subfleet/internal/controller/setup"
)

const (
	// defaultCodexBinary is the Codex CLI executable name resolved via PATH.
	defaultCodexBinary = "codex"
)

// Adapter integrates Codex CLI's MCP server, hooks, hook trust, and orchestrator profile with Subfleet.
type Adapter struct {
	codexBinary string
}

var _ setup.Adapter = (*Adapter)(nil)

// New creates a Codex setup adapter using the codex binary from PATH.
func New() *Adapter {
	return newWithBinary(defaultCodexBinary)
}

// newWithBinary creates a Codex setup adapter targeting an explicit binary path (for in-package tests).
func newWithBinary(codexBinary string) *Adapter {
	return &Adapter{codexBinary: codexBinary}
}

// Name returns the CLI identifier for Codex.
func (*Adapter) Name() string {
	return hookcodex.ClientName
}

// Setup configures or uninstalls Subfleet in Codex's config.toml, hooks.json, and managed profile files.
func (a *Adapter) Setup(ctx context.Context, opts setup.Options, out io.Writer) error {
	return a.runSetup(ctx, opts, out)
}
