// Package config contains the daemon's configuration policies.
package config

// Callers describes initial caller selection and the configured caller policies.
type Callers struct {
	Default  string
	Strict   bool
	Policies map[string]Caller
}

// Caller controls which configured roles and sessions a caller may see.
type Caller struct {
	AllAgents          bool
	AllowedAgents      map[string]struct{}
	CanViewAllSessions bool
}

// Allows reports whether the caller can discover the named role.
func (c Caller) Allows(name string) bool {
	_, allowed := c.AllowedAgents[name]
	return c.AllAgents || allowed
}
