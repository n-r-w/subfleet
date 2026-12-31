// Package config contains the daemon's validated configuration.
package config

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Wildcard selects every eligible target.
const Wildcard = "*"

// ValidAgentName reports whether a selector can denote an individual agent.
func ValidAgentName(name string) bool {
	return name != "" && name != Wildcard && utf8.ValidString(name) &&
		strings.TrimSpace(name) == name && !strings.ContainsRune(name, 0)
}

// Grants allows either a finite set of names or every eligible name.
type Grants struct {
	// All permits every eligible name regardless of Names.
	All bool
	// Names lists individually permitted target names when All is false.
	Names map[string]struct{}
}

// Allows reports whether a name is covered by the grant.
func (g Grants) Allows(name string) bool {
	_, ok := g.Names[name]
	return g.All || ok
}

// Any reports whether the grant permits at least one target.
func (g Grants) Any() bool {
	return g.All || len(g.Names) > 0
}

// Orchestrator names the external initiator and is reserved outside the role catalog.
const Orchestrator = "orchestrator"

// DefaultOrchestratorAgentName is the default orchestrator agent name managed by setup.
const DefaultOrchestratorAgentName = "subfleet"

// Permissions selects delegation targets and workflows independently.
type Permissions struct {
	// Agents controls which subagent roles may be delegated to.
	Agents Grants
	// Workflows controls which workflows may be started or assigned.
	Workflows Grants
}

// Validate checks named targets against the complete candidate catalog.
func (p Permissions) Validate(roles map[string]Agent, definitions map[string]workflow.Definition) error {
	for target := range p.Agents.Names {
		if _, ok := roles[target]; !ok {
			return fmt.Errorf("agents refers to unknown agent %q", target)
		}
	}
	for name := range p.Workflows.Names {
		if _, ok := definitions[name]; !ok {
			return fmt.Errorf("workflows refers to unknown workflow %q", name)
		}
	}
	return nil
}

// Loopback is the only address on which the daemon listens.
const Loopback = "127.0.0.1"

// ErrReloadClosed reports that the daemon stopped admitting reloads.
var ErrReloadClosed = errors.New("configuration reload admission is closed")

// Config contains validated startup settings and the active catalog.
type Config struct {
	// Memory configures retrieval and background indexing.
	Memory MemoryConfig
	// OrchestratorInstructions holds the resolved shared instructions for the orchestrator.
	OrchestratorInstructions string
	// Port is the primary daemon loopback TCP port.
	Port int
	// Web holds the optional web monitor listener configuration.
	Web WebConfig
	// MaxDepth limits nested delegation depth from a root session.
	MaxDepth uint64
	// IdleTTLSeconds is the default idle session lifetime in seconds.
	IdleTTLSeconds int
	// AutoArchiveAfterDays is the inactivity window in days before background archiving; zero disables it.
	AutoArchiveAfterDays int
	// LogLevel is the configured slog level name.
	LogLevel string
	// LogMaxSizeMiB bounds the size of each log file in MiB.
	LogMaxSizeMiB int
	// LogMaxArchives bounds the number of rotated log archives retained.
	LogMaxArchives int
	// StateDir is the resolved directory holding daemon state and database files.
	StateDir string
	// WorktreesDir is the startup-bound storage root for managed worktrees.
	WorktreesDir string
	// WorktreeBranchPrefix is the active prefix for generated worktree branches.
	WorktreeBranchPrefix string

	// Orchestrator holds grants applied to the external orchestrator caller.
	Orchestrator Permissions
	Workflows    map[string]workflow.Definition // Nil disables workflow operations.
	// Backends maps installation names to validated backend definitions.
	Backends map[string]Backend
	// Agents maps role names to validated agent definitions.
	Agents map[string]Agent
	// ManagedOrchestrators maps named root launch profiles to their launch settings.
	ManagedOrchestrators map[string]ManagedOrchestrator
	// ManagedAgents holds materialized driver definitions by delegated role, opaque to the catalog.
	ManagedAgents map[string]string
	// ManagedOrchestratorAgents holds materialized driver definitions by managed orchestrator name.
	ManagedOrchestratorAgents map[string]string
	// ServerDriverSettings maps driver kinds to opaque driver-owned server settings payloads.
	ServerDriverSettings map[driver.Kind][]byte
}

// Catalog exposes the definitions and grants from this configuration.
func (c Config) Catalog() WorkflowCatalog {
	return WorkflowCatalog{
		Definitions:  c.Workflows,
		Agents:       c.Agents,
		Orchestrator: c.Orchestrator,
	}
}

// ManagedOrchestrator is a named root launch, independent of delegated roles and client setup.
type ManagedOrchestrator struct {
	// Backend names the configured backend installation for this launch.
	Backend string
	// Model is the optional model override.
	Model string
	// Thinking is the optional thinking level override.
	Thinking string
	// Instructions holds the combined shared and launch-specific instructions.
	Instructions string
	// Tools optionally lists explicitly allowed tool names; Some(empty) represents an explicit empty allowlist.
	Tools mo.Option[[]string]
	// ExcludeTools optionally lists tool names excluded for this launch.
	ExcludeTools mo.Option[[]string]
	// MaxWaitSeconds optionally caps waits for chats launched from this profile.
	MaxWaitSeconds mo.Option[int]
}

// Backend describes a configured installation and its driver-owned settings.
type Backend struct {
	// Driver identifies the protocol adapter backing this installation.
	Driver driver.Kind
	// Profile selects CLI-specific behavior within Driver.
	Profile driver.ProfileKind
	// Bin is the executable name or resolved path to launch.
	Bin string
	// ExtraArgs lists additional command-line arguments passed to Bin.
	ExtraArgs []string
	// Env holds extra environment variables applied when launching Bin.
	Env map[string]string
	// Settings holds opaque driver-owned backend configuration.
	Settings []byte
}

// Agent describes a launchable role and its own grants.
type Agent struct {
	// MemoryScope caps this role's session history access.
	MemoryScope memory.Scope
	// Permissions holds this role's delegation and workflow grants.
	Permissions
	// InitialWorkflow optionally assigns a workflow automatically at session start.
	InitialWorkflow mo.Option[string]
	// Backend names the configured backend installation used for this role.
	Backend string
	// Description summarizes the role for delegation callers.
	Description string
	// Model is the optional model override for this role.
	Model string
	// Thinking is the optional thinking level override for this role.
	Thinking string
	// Instructions holds inline role instructions.
	Instructions string
	// InstructionsFile is the resolved path to an optional instructions file.
	InstructionsFile string
	// Tools lists explicitly allowed tool names when configured.
	Tools []string
	// ExcludeTools lists tool names excluded for this role.
	ExcludeTools []string
	// Tags holds optional categorization labels for this role.
	Tags []string
	// IdleTTLSeconds overrides the server default idle session lifetime when positive.
	IdleTTLSeconds int
	// MaxWaitSeconds optionally caps waits issued by sessions of this role.
	MaxWaitSeconds mo.Option[int]
	// Settings holds opaque driver-owned role configuration.
	Settings []byte
}

// ValidateInitialWorkflow checks the optional assignment against the role's own selection.
func (a Agent) ValidateInitialWorkflow(definitions map[string]workflow.Definition) error {
	initial, selected := a.InitialWorkflow.Get()
	if !selected {
		return nil
	}
	if _, ok := definitions[initial]; !ok {
		return fmt.Errorf("initial_workflow refers to unknown workflow %q", initial)
	}
	if !a.Workflows.Allows(initial) {
		return fmt.Errorf("initial_workflow %q is not permitted", initial)
	}
	return nil
}
