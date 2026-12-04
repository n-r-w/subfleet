package config

import "github.com/n-r-w/subfleet-go/internal/domain/driver"

// Loopback is the only address on which the daemon listens.
const Loopback = "127.0.0.1"

// Config contains validated startup settings and the active catalog.
type Config struct {
	Port                 int
	MaxDepth             uint64
	IdleTTLSeconds       int
	LogLevel             string
	LogMaxSizeMiB        int
	LogMaxArchives       int
	StateDir             string
	Callers              Callers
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

// Agent selects one backend and describes a role in the catalog.
type Agent struct {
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
