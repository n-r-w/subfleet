// Package config contains the daemon's validated configuration.
package config

import (
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// Wildcard selects every eligible target.
const Wildcard = "*"

// ValidAgentName reports whether a selector can denote an individual agent.
func ValidAgentName(name string) bool {
	return name != "" && name != Wildcard && strings.TrimSpace(name) == name && !strings.ContainsRune(name, 0)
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
