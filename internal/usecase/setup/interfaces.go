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
	Kind ActionKind
	Path string
}

// OrchestratorAgent describes a Subfleet-managed orchestrator agent definition for client setup.
type OrchestratorAgent struct {
	Name            string
	HasInstructions bool
	Body            string
	ClientSettings  mo.Option[[]byte]
}

// Options controls how a client installer updates local host configuration.
type Options struct {
	BinaryPath        string
	ConfigDir         string
	DryRun            bool
	Uninstall         bool
	OrchestratorAgent mo.Option[OrchestratorAgent]
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=setup -build_constraint=!integration

// Installer integrates one orchestrator host client with Subfleet setup.
type Installer interface {
	Name() string
	Setup(ctx context.Context, opts Options) ([]Action, error)
}
