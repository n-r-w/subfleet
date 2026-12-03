// Package config contains the daemon's configuration policies.
package config

// Callers describes initial caller selection for a new MCP connection.
type Callers struct {
	Default string
	Strict  bool
	Names   map[string]struct{}
}
