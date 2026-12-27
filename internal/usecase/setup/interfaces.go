// Package setup orchestrates host-client setup dispatch across registered client installers.
package setup

import (
	"context"

	"github.com/samber/mo"
)

// ActionKind classifies one planned or applied setup change.
type ActionKind string

const (
	// ActionCreate indicates a file was created (or would be created in dry-run mode).
	ActionCreate ActionKind = "create"

	// ActionUpdate indicates an existing file was modified (or would be modified in dry-run mode).
	ActionUpdate ActionKind = "update"

	// ActionRemove indicates a file or managed section was removed (or would be removed in dry-run mode).
	ActionRemove ActionKind = "remove"

	// ActionUnchanged indicates a target already matched the desired state.
	ActionUnchanged ActionKind = "unchanged"
)

// Action describes a single planned or completed host configuration change.
type Action struct {
	Kind ActionKind // Kind classifies the change performed or previewed.
	Path string     // Path is the target configuration or agent file path.
}

// OrchestratorAgent describes a Subfleet-managed orchestrator agent definition for client setup.
type OrchestratorAgent struct {
	Name            string            // Name is the configured orchestrator agent or profile identifier.
	HasInstructions bool              // HasInstructions reports whether non-empty agent instructions were supplied.
	Body            string            // Body is the rendered Markdown instruction body for the agent definition.
	ClientSettings  mo.Option[[]byte] // ClientSettings holds raw client-specific JSON settings when configured.
}

// Options controls how a client installer updates local host configuration.
type Options struct {
	Daemon            Daemon                       // Daemon supplies command overrides.
	BinaryPath        string                       // BinaryPath is the path to the subfleet executable to register.
	ConfigDir         string                       // ConfigDir overrides the client's default configuration directory.
	DryRun            bool                         // DryRun previews actions without modifying the filesystem.
	Uninstall         bool                         // Uninstall removes Subfleet-managed configuration and files.
	OrchestratorAgent mo.Option[OrchestratorAgent] // OrchestratorAgent holds optional agent settings to manage.
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=setup -build_constraint=!integration

// Installer integrates one orchestrator host client with Subfleet setup.
type Installer interface {
	Name() string
	Setup(ctx context.Context, opts Options) ([]Action, error)
}
