// Package setup provides the thin CLI controller for one-time host client setup.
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

// OrchestratorConfig holds loaded orchestrator config before client selection and body resolution.
type OrchestratorConfig struct {
	Name            string
	HasInstructions bool
	ResolveBody     func() (string, error)
	Clients         map[string][]byte
}

// Command carries raw CLI inputs for one host-client setup invocation.
type Command struct {
	Client       string
	ConfigDir    string
	DryRun       bool
	Uninstall    bool
	Orchestrator mo.Option[OrchestratorConfig]
}

// Request carries validated CLI inputs for one host-client setup invocation.
type Request struct {
	Client            string
	BinaryPath        string
	ConfigDir         string
	DryRun            bool
	Uninstall         bool
	OrchestratorAgent mo.Option[OrchestratorAgent]
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=setup -build_constraint=!integration

// Usecase dispatches host-client setup requests and reports supported client names.
type Usecase interface {
	Setup(ctx context.Context, req Request) ([]Action, error)
	Names() []string
}
