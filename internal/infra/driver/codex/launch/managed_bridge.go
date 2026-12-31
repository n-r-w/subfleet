package launch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Plan adds launch-only process state to a copy of the saved settings.
type Plan struct {
	// Snapshot carries the immutable launch configuration.
	Snapshot
	// Proof is the launch-scoped environment proof redacted after thread acquisition.
	Proof string
	// Bridge is present only for managed sessions that require the local Subfleet MCP server.
	Bridge mo.Option[Bridge]
	// LaunchOverride holds an explicit model and thinking choice for a fresh managed open.
	LaunchOverride mo.Option[chat.Selection]
}

// Bridge identifies the required local server and its bound SDK inventory.
type Bridge struct {
	// Entry is the stdio MCP registration passed to both process and thread overrides.
	Entry Registration
	// ListedTools returns the expected tool names exposed by the bound Subfleet SDK server.
	ListedTools func(context.Context) ([]string, error)
}

// Managed Codex registration keys, required policy values, and bridge call deadline.
const (
	ServerName           = "subfleet"
	ServerKey            = "mcp_servers." + ServerName
	local                = "local"
	Approve              = "approve"
	ManagedBridgeTimeout = 3600 * time.Second
)

// Registration is shared by the process override and the thread config. Only the
// name of the environment variable is ever serialized to either transport.
type Registration struct {
	// Command is the Subfleet bridge executable path.
	Command string `toml:"command" json:"command"`
	// Args are the command-line arguments starting the stdio MCP bridge.
	Args []string `toml:"args" json:"args"`
	// EnvVars names the environment variables forwarded from the Codex process to the bridge.
	EnvVars []string `toml:"env_vars" json:"env_vars"`
	// Environment constrains the registration to local execution.
	Environment string `toml:"environment_id" json:"environment_id"`
	// Enabled activates the MCP server entry.
	Enabled bool `toml:"enabled" json:"enabled"`
	// Required causes Codex to fail rather than continue without the bridge.
	Required bool `toml:"required" json:"required"`
	// Approval sets the default non-interactive tool approval mode.
	Approval string `toml:"default_tools_approval_mode" json:"default_tools_approval_mode"`
	// Timeout bounds individual MCP tool calls in seconds.
	Timeout float64 `toml:"tool_timeout_sec" json:"tool_timeout_sec"`
}

// Matches checks the effective local transport after project and user config merging.
func (r Registration) Matches(want Registration) bool {
	return r.Command == want.Command && slices.Equal(r.Args, want.Args) && slices.Equal(r.EnvVars, want.EnvVars) &&
		r.Environment == local && r.Enabled && r.Required
}

// NewPlan scopes Codex and inherited hooks to the same owner without changing user config.
func NewPlan(
	snapshot Snapshot,
	managed mo.Option[executionuc.ManagedOpen],
) (Plan, error) {
	open, ok := managed.Get()
	if !ok {
		return Plan{
			Snapshot:       snapshot,
			Proof:          "",
			Bridge:         mo.None[Bridge](),
			LaunchOverride: mo.None[chat.Selection](),
		}, nil
	}
	if err := open.Validate(); err != nil {
		return Plan{}, err
	}
	command, args, err := proc.ManagedBridge(open.DaemonURL)
	if err != nil {
		return Plan{}, err
	}
	// Managed policy applies even when a resumed chat saved a restricted mode.
	snapshot.Mode = FullAccess
	entry := Registration{
		Command:     command,
		Args:        args,
		EnvVars:     []string{env.ManagedProofEnv},
		Environment: local,
		Enabled:     true,
		Required:    true,
		Approval:    Approve,
		Timeout:     ManagedBridgeTimeout.Seconds(),
	}
	// config/read sees process overrides, not a thread's private overrides. Supply
	// the same entry in both places so we can inspect merged user/project policy.
	var override strings.Builder
	if encodeErr := toml.NewEncoder(&override).
		SetTablesInline(true).
		Encode(map[string]Registration{ServerName: entry}); encodeErr != nil {
		return Plan{}, encodeErr
	}
	_, value, ok := strings.Cut(override.String(), "=")
	if !ok {
		return Plan{}, errors.New("encode Codex server override")
	}
	snapshot.ExtraArgs = append(slices.Clone(snapshot.ExtraArgs), shortConfig, ServerKey+"="+strings.TrimSpace(value))
	launchOverride := mo.None[chat.Selection]()
	if open.Request.BackendID == "" {
		launchOverride = open.LaunchOverride
	}
	return Plan{
		Snapshot: snapshot,
		Proof:    open.Proof,
		Bridge: mo.Some(Bridge{
			Entry:       entry,
			ListedTools: open.ListedTools,
		}),
		LaunchOverride: launchOverride,
	}, nil
}
