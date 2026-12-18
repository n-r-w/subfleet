// Package config contains the daemon's validated configuration.
package config

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/driver"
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
	All   bool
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
	Agents    Grants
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
	OrchestratorInstructions string
	Port                     int
	Web                      WebConfig
	MaxDepth                 uint64
	IdleTTLSeconds           int
	LogLevel                 string
	LogMaxSizeMiB            int
	LogMaxArchives           int
	StateDir                 string

	Orchestrator         Permissions
	Workflows            map[string]workflow.Definition // Nil disables workflow operations.
	Backends             map[string]Backend
	Agents               map[string]Agent
	ManagedOrchestrators map[string]ManagedOrchestrator
	ManagedAgents        map[string]string // Materialized driver definitions by role, opaque to the catalog.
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
	Backend      string
	Model        string
	Thinking     string
	Instructions string
}

// Backend describes a configured installation and its driver-owned settings.
type Backend struct {
	Driver    driver.Kind
	Profile   driver.ProfileKind
	Bin       string
	ExtraArgs []string
	Env       map[string]string
	Settings  []byte
}

// Agent describes a launchable role and its own grants.
type Agent struct {
	Permissions
	InitialWorkflow  mo.Option[string]
	Backend          string
	Description      string
	Model            string
	Thinking         string
	Instructions     string
	InstructionsFile string
	Tools            []string
	ExcludeTools     []string
	Tags             []string
	IdleTTLSeconds   int
	Settings         []byte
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
