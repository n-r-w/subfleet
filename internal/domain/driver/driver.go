// Package driver identifies backend protocols independently of authored configuration.
package driver

// Kind identifies a backend protocol adapter.
type Kind string

const (
	// PiRPC identifies Pi's stdio RPC protocol.
	PiRPC Kind = "pi_rpc"
	// CodexAppServer identifies Codex's stdio app-server protocol.
	CodexAppServer Kind = "codex_app_server"
	// TmuxSession identifies terminal-backed conversations.
	TmuxSession Kind = "tmux_session"
	// ACP identifies the stdio Agent Client Protocol.
	ACP Kind = "acp"
)

// ProfileKind identifies CLI-specific behavior within a driver.
type ProfileKind string

const (
	// Generic identifies the baseline profile for standard CLIs.
	Generic ProfileKind = "generic"
	// Antigravity identifies the Antigravity CLI profile.
	Antigravity ProfileKind = "antigravity"
)
