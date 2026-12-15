// Package codex implements Subfleet runtime lifecycle hook handling for Codex CLI.
package codex

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet/internal/controller/hook"
)

const (
	// ClientName identifies the Codex adapter on the CLI.
	ClientName = "codex"
)

//go:generate go tool mockgen -destination=catalog_mock_test.go -package=codex -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/catalog AvailabilityChecker

// Adapter integrates Codex CLI lifecycle hooks with Subfleet.
type Adapter struct{}

var _ hook.Adapter = (*Adapter)(nil)

// New creates a Codex hook adapter.
func New() *Adapter {
	return &Adapter{}
}

// Name returns the CLI identifier for Codex.
func (*Adapter) Name() string {
	return ClientName
}

// Hook processes one Codex CLI lifecycle hook event.
func (*Adapter) Hook(ctx context.Context, event string, env hook.Env) ([]byte, error) {
	switch event {
	case EventSessionStart:
		return handleSessionStart(ctx, env)
	case EventPostTool:
		return handlePostTool(env)
	default:
		return nil, fmt.Errorf("unsupported codex hook event %q", event)
	}
}
