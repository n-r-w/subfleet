package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Plan adds launch-only process state to a copy of the saved settings.
type Plan struct {
	Snapshot
	ManagedControls bool
	Binding         []string
	Bridge          mo.Option[Bridge]
}

// Bridge identifies the required local server and its bound SDK inventory.
type Bridge struct {
	Entry       Registration
	ListedTools func(context.Context) ([]string, error)
}

// Managed Codex registration keys and required policy values.
const (
	ServerName = "subfleet"
	ServerKey  = "mcp_servers." + ServerName
	local      = "local"
	Approve    = "approve"
)

// Registration is shared by the process override and the thread config. Only the
// name of the environment variable is ever serialized to either transport.
type Registration struct {
	Command     string   `toml:"command"                     json:"command"`
	Args        []string `toml:"args"                        json:"args"`
	EnvVars     []string `toml:"env_vars"                    json:"env_vars"`
	Environment string   `toml:"environment_id"              json:"environment_id"`
	Enabled     bool     `toml:"enabled"                     json:"enabled"`
	Required    bool     `toml:"required"                    json:"required"`
	Approval    string   `toml:"default_tools_approval_mode" json:"default_tools_approval_mode"`
	Timeout     float64  `toml:"tool_timeout_sec"            json:"tool_timeout_sec"`
}

// Matches checks the effective local transport after project and user config merging.
func (r Registration) Matches(want Registration) bool {
	return r.Command == want.Command && slices.Equal(r.Args, want.Args) && slices.Equal(r.EnvVars, want.EnvVars) &&
		r.Environment == local && r.Enabled && r.Required
}

// NewPlan scopes Codex and inherited hooks to the same owner without changing user config.
func NewPlan(
	snapshot Snapshot,
	req executionuc.LaunchRequest,
	managed mo.Option[executionuc.ManagedOpen],
) (Plan, error) {
	open, ok := managed.Get()
	if !ok {
		return Plan{
			Snapshot:        snapshot,
			ManagedControls: false,
			Binding:         proc.AgentEnv(req.Agent, req.ID, req.Depth),
			Bridge:          mo.None[Bridge](),
		}, nil
	}
	if open.Proof == "" || open.DaemonURL == "" || open.ListedTools == nil || open.Guidance == "" {
		return Plan{}, errors.New("missing managed Codex bridge or guidance")
	}
	command, err := os.Executable()
	if err != nil {
		return Plan{}, fmt.Errorf("resolve Subfleet bridge: %w", err)
	}
	const mcp, urlFlag, timeout = "mcp", "--url", 3600
	entry := Registration{
		Command:     command,
		Args:        []string{mcp, urlFlag, open.DaemonURL},
		EnvVars:     []string{env.ManagedProofEnv},
		Environment: local,
		Enabled:     true,
		Required:    true,
		Approval:    Approve,
		Timeout:     timeout,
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
	snapshot.Instructions = open.Guidance
	return Plan{
		Snapshot:        snapshot,
		ManagedControls: false,
		Binding:         proc.ManagedEnv(open.Proof),
		Bridge: mo.Some(Bridge{
			Entry:       entry,
			ListedTools: open.ListedTools,
		}),
	}, nil
}
