package codex

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"

	"github.com/pelletier/go-toml/v2"
	"github.com/samber/mo"

	codexuc "github.com/n-r-w/subfleet/internal/usecase/setup/codex"
)

const (
	// configFileName is Codex CLI's global TOML configuration file.
	configFileName = "config.toml"

	// Codex config.toml table and key names for Subfleet MCP server registration.
	mcpServersTableKey       = "mcp_servers"
	subfleetServerKey        = "subfleet"
	mcpServerSubfleetKeyPath = mcpServersTableKey + "." + subfleetServerKey
	mcpServerFieldCount      = 4
	mcpFieldCommand          = "command"
	mcpFieldArgs             = "args"
	mcpFieldEnvVars          = "env_vars"
	mcpFieldToolTimeoutSec   = "tool_timeout_sec"

	// Codex config.toml [hooks.state] field keys.
	hooksStateTableKey   = "state"
	hookStateEnabledKey  = "enabled"
	hookStateTrustedHash = "trusted_hash"
)

// mcpServerConfig is the desired [mcp_servers.subfleet] payload sent via config/batchWrite.
type mcpServerConfig struct {
	// Command is the executable path used to launch the MCP server.
	Command string `json:"command"`
	// Args lists command-line arguments passed to Command.
	Args []string `json:"args"`
	// EnvVars names environment variables forwarded to the MCP server process.
	EnvVars []string `json:"env_vars"`
	// ToolTimeoutSec sets Codex's per-tool execution timeout in seconds.
	ToolTimeoutSec int `json:"tool_timeout_sec"`
}

// hookStateWriteValue is the [hooks.state."<key>"] payload written for Subfleet hooks on install.
type hookStateWriteValue struct {
	// Enabled controls whether Codex executes the hook entry.
	Enabled bool `json:"enabled"`
	// TrustedHash records the approved hook hash matching hooks/list currentHash.
	TrustedHash string `json:"trusted_hash"`
}

// ReadConfigSnapshot parses $CODEX_HOME/config.toml read-only via go-toml/v2.
func (*Store) ReadConfigSnapshot(
	path string,
	desiredMCP mo.Option[codexuc.MCPServerSpec],
) (codexuc.ConfigSnapshot, error) {
	empty := codexuc.ConfigSnapshot{
		Existed:           false,
		HasMCP:            false,
		MatchesDesiredMCP: false,
		HooksState:        map[string]codexuc.HookStateEntry{},
	}
	raw, err := os.ReadFile(path) //nolint:gosec // Path is within resolved Codex config dir.
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, fmt.Errorf("read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		empty.Existed = true
		return empty, nil
	}
	var doc map[string]any
	if unmarshalErr := toml.Unmarshal(raw, &doc); unmarshalErr != nil {
		return empty, fmt.Errorf("parse TOML in %s: %w", path, unmarshalErr)
	}

	snap := codexuc.ConfigSnapshot{
		Existed:           true,
		HasMCP:            false,
		MatchesDesiredMCP: false,
		HooksState:        parseHooksStateMap(doc),
	}
	if servers, ok := doc[mcpServersTableKey].(map[string]any); ok {
		if subfleet, hasSubfleet := servers[subfleetServerKey].(map[string]any); hasSubfleet {
			snap.HasMCP = true
			if desired, hasDesired := desiredMCP.Get(); hasDesired {
				snap.MatchesDesiredMCP = matchesDesiredMCP(subfleet, desired)
			}
		}
	}
	return snap, nil
}

// parseHooksStateMap extracts [hooks.state] table entries from a parsed config.toml document.
func parseHooksStateMap(doc map[string]any) map[string]codexuc.HookStateEntry {
	out := make(map[string]codexuc.HookStateEntry)
	hooksTable, ok := doc[hooksRootKey].(map[string]any)
	if !ok {
		return out
	}
	stateTable, ok := hooksTable[hooksStateTableKey].(map[string]any)
	if !ok {
		return out
	}
	for key, rawVal := range stateTable {
		entryMap, isMap := rawVal.(map[string]any)
		if !isMap {
			continue
		}
		enabled, _ := entryMap[hookStateEnabledKey].(bool)
		trustedHash, _ := entryMap[hookStateTrustedHash].(string)
		out[key] = codexuc.HookStateEntry{
			Enabled:     enabled,
			TrustedHash: trustedHash,
			Raw:         entryMap,
		}
	}
	return out
}

// matchesDesiredMCP reports whether a decoded TOML [mcp_servers.subfleet] table equals desired.
func matchesDesiredMCP(mcpRaw map[string]any, desired codexuc.MCPServerSpec) bool {
	if len(mcpRaw) != mcpServerFieldCount {
		return false
	}
	cmd, ok := mcpRaw[mcpFieldCommand].(string)
	if !ok || cmd != desired.Command {
		return false
	}
	if !equalTOMLStringSlice(mcpRaw[mcpFieldArgs], desired.Args) {
		return false
	}
	if !equalTOMLStringSlice(mcpRaw[mcpFieldEnvVars], desired.EnvVars) {
		return false
	}
	return equalTOMLInt(mcpRaw[mcpFieldToolTimeoutSec], desired.ToolTimeoutSec)
}

// hookStateWriteMap returns a cloned map suitable for re-writing an existing third-party hooks.state entry.
func hookStateWriteMap(entry codexuc.HookStateEntry) map[string]any {
	if len(entry.Raw) > 0 {
		return maps.Clone(entry.Raw)
	}
	out := map[string]any{hookStateEnabledKey: entry.Enabled}
	if entry.TrustedHash != "" {
		out[hookStateTrustedHash] = entry.TrustedHash
	}
	return out
}

// equalTOMLStringSlice compares a go-toml/v2 decoded slice value against expected string elements.
func equalTOMLStringSlice(raw any, want []string) bool {
	items, ok := raw.([]any)
	if !ok || len(items) != len(want) {
		return false
	}
	for i, item := range items {
		str, isStr := item.(string)
		if !isStr || str != want[i] {
			return false
		}
	}
	return true
}

// equalTOMLInt compares a go-toml/v2 decoded numeric value (int64 or float64) against want.
func equalTOMLInt(raw any, want int) bool {
	switch val := raw.(type) {
	case int64:
		return val == int64(want)
	case float64:
		return val == float64(want)
	default:
		return false
	}
}
