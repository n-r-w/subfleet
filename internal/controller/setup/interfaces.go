// Package setup provides the thin CLI controller for one-time host client setup.
package setup

import (
	"context"
	"strings"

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
	// Kind classifies whether the target was created, updated, removed, or unchanged.
	Kind ActionKind
	// Path is the affected host configuration file path.
	Path string
}

// OrchestratorAgent describes a Subfleet-managed orchestrator agent definition for client setup.
type OrchestratorAgent struct {
	// Name is the managed orchestrator agent identifier.
	Name string
	// HasInstructions reports whether Body contains explicit agent instructions.
	HasInstructions bool
	// Body holds the instruction text written into the client configuration.
	Body string
	// ClientSettings carries optional raw client-specific JSON settings.
	ClientSettings mo.Option[[]byte]
}

// Client retains the original argument for diagnostics and its lookup key for dispatch.
type Client struct {
	// Original is the raw client name supplied on the command line.
	Original string
	// Key is the trimmed, lowercased client identifier used for dispatch.
	Key string
}

// NewClient normalizes a client name for setup.
func NewClient(name string) Client {
	return Client{
		Original: name,
		Key:      strings.ToLower(strings.TrimSpace(name)),
	}
}

// Request carries prepared CLI inputs for one host-client setup invocation.
type Request struct {
	// URL overrides the default daemon endpoint for installed commands.
	URL string
	// StateDir overrides the default hook storage location.
	StateDir string
	// Client identifies the target host CLI to configure or uninstall.
	Client Client
	// BinaryPath is the path to the subfleet executable written into client config.
	BinaryPath string
	// ConfigDir overrides the host client's configuration directory when non-empty.
	ConfigDir string
	// DryRun plans and reports actions without modifying files.
	DryRun bool
	// Uninstall removes Subfleet-managed configuration instead of installing it.
	Uninstall bool
	// OrchestratorAgent optionally installs a managed orchestrator agent definition.
	OrchestratorAgent mo.Option[OrchestratorAgent]
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=setup -build_constraint=!integration

// Usecase dispatches host-client setup requests and reports supported client names.
type Usecase interface {
	Setup(ctx context.Context, req Request) ([]Action, error)
	Names() []string
}
