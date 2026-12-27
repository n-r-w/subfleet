package setup

// Daemon holds non-default settings shared by client command builders.
type Daemon struct {
	// URL targets a fixed loopback port for both MCP and hooks.
	URL string
	// StateDir selects the absolute hook state directory.
	StateDir string
}

// CLI flags accepted by installed Subfleet commands.
const (
	urlFlag      = "--url"
	stateDirFlag = "--state-dir"
)

// MCPArgs appends the endpoint override without changing default registrations.
func (d Daemon) MCPArgs(args ...string) []string {
	if d.URL != "" {
		args = append(args, urlFlag, d.URL)
	}
	return args
}

// HookArgs also directs lifecycle events to the configured state directory.
func (d Daemon) HookArgs(args ...string) []string {
	args = d.MCPArgs(args...)
	if d.StateDir != "" {
		args = append(args, stateDirFlag, d.StateDir)
	}
	return args
}
