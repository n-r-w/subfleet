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

// AgentType determines how an agent may participate.
type AgentType string

// Supported direct and delegated modes.
const (
	Main     AgentType = "main"
	Subagent AgentType = "subagent"
	Both     AgentType = "both"
)

// Direct reports whether a client may register this agent directly.
func (t AgentType) Direct() bool { return t == Main || t == Both }

// Delegatable reports whether another agent may launch this one.
func (t AgentType) Delegatable() bool { return t == Subagent || t == Both }

// Eligible checks a registration mode against this agent type.
func (t AgentType) Eligible(delegated bool) bool {
	if delegated {
		return t.Delegatable()
	}
	return t.Direct()
}

// Loopback is the only address on which the daemon listens.
const Loopback = "127.0.0.1"

// Config contains validated startup settings and the active catalog.
type Config struct {
	Port           int
	MaxDepth       uint64
	IdleTTLSeconds int
	LogLevel       string
	LogMaxSizeMiB  int
	LogMaxArchives int
	StateDir       string

	Workflows            map[string]workflow.Definition // Nil disables workflow operations.
	Backends             map[string]Backend
	Agents               map[string]Agent
	ManagedAgents        map[string]string // Materialized driver definitions by role, opaque to the catalog.
	ServerDriverSettings map[driver.Kind][]byte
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

// Agent combines an identity's permissions with its optional launch settings.
type Agent struct {
	Type             AgentType
	Agents           Grants
	Workflows        Grants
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

// ValidateWorkflows checks all named grants and the independent delegated selection.
func (a Agent) ValidateWorkflows(definitions map[string]workflow.Definition) error {
	for name := range a.Workflows.Names {
		if _, ok := definitions[name]; !ok {
			return fmt.Errorf("workflows refers to unknown workflow %q", name)
		}
	}
	initial, selected := a.InitialWorkflow.Get()
	if !selected {
		return nil
	}
	if !a.Type.Delegatable() {
		return errors.New("initial_workflow requires a delegatable agent")
	}
	if _, ok := definitions[initial]; !ok {
		return fmt.Errorf("initial_workflow refers to unknown workflow %q", initial)
	}
	if !a.Workflows.Allows(initial) {
		return fmt.Errorf("initial_workflow %q is not permitted", initial)
	}
	return nil
}
