package codex

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/n-r-w/subfleet/internal/config/env"
)

const (
	// configFileName is Codex CLI's global TOML configuration file.
	configFileName = "config.toml"

	// Codex config.toml table and key names for Subfleet MCP server registration.
	mcpServersTableKey       = "mcp_servers"
	subfleetServerKey        = "subfleet"
	mcpServerSubfleetKeyPath = mcpServersTableKey + "." + subfleetServerKey
	mcpCommandArg            = "mcp"
	mcpToolTimeoutSec        = 3600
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
	Command        string   `json:"command"`
	Args           []string `json:"args"`
	EnvVars        []string `json:"env_vars"`
	ToolTimeoutSec int      `json:"tool_timeout_sec"`
}

// hookStateWriteValue is the [hooks.state."<key>"] payload written for Subfleet hooks on install.
type hookStateWriteValue struct {
	Enabled     bool   `json:"enabled"`
	TrustedHash string `json:"trusted_hash"`
}

// hookStateEntry holds a parsed [hooks.state."<key>"] entry from local config.toml.
type hookStateEntry struct {
	Enabled     bool
	TrustedHash string
	Raw         map[string]any
}

// toWriteMap returns a cloned map suitable for re-writing an existing third-party hooks.state entry.
func (e hookStateEntry) toWriteMap() map[string]any {
	if len(e.Raw) > 0 {
		return maps.Clone(e.Raw)
	}
	out := map[string]any{hookStateEnabledKey: e.Enabled}
	if e.TrustedHash != "" {
		out[hookStateTrustedHash] = e.TrustedHash
	}
	return out
}

// codexConfigSnapshot holds read-only state parsed directly from $CODEX_HOME/config.toml.
type codexConfigSnapshot struct {
	existed    bool
	hasMCP     bool
	mcpRaw     map[string]any
	hooksState map[string]hookStateEntry
}

// matchesDesiredMCP reports whether config.toml already has the exact desired [mcp_servers.subfleet] table.
func (s codexConfigSnapshot) matchesDesiredMCP(desired mcpServerConfig) bool {
	if !s.hasMCP || len(s.mcpRaw) != mcpServerFieldCount {
		return false
	}
	cmd, ok := s.mcpRaw[mcpFieldCommand].(string)
	if !ok || cmd != desired.Command {
		return false
	}
	if !equalTOMLStringSlice(s.mcpRaw[mcpFieldArgs], desired.Args) {
		return false
	}
	if !equalTOMLStringSlice(s.mcpRaw[mcpFieldEnvVars], desired.EnvVars) {
		return false
	}
	return equalTOMLInt(s.mcpRaw[mcpFieldToolTimeoutSec], desired.ToolTimeoutSec)
}

// isHookTrusted reports whether config.toml trusts key with the given hash and has it enabled.
func (s codexConfigSnapshot) isHookTrusted(key, currentHash string) bool {
	entry, ok := s.hooksState[key]
	return ok && entry.Enabled && entry.TrustedHash == currentHash
}

// hookKeyShift records one surviving non-Subfleet hook whose key changed after removing Subfleet hooks.
type hookKeyShift struct {
	oldKey string
	newKey string
}

// buildDesiredMCPConfig returns the [mcp_servers.subfleet] configuration for Codex.
func buildDesiredMCPConfig(binaryPath string) mcpServerConfig {
	return mcpServerConfig{
		Command:        binaryPath,
		Args:           []string{mcpCommandArg, managedByHooksFlag},
		EnvVars:        []string{env.SessionIDEnv},
		ToolTimeoutSec: mcpToolTimeoutSec,
	}
}

// readCodexConfig parses $CODEX_HOME/config.toml read-only via go-toml/v2.
func readCodexConfig(path string) (codexConfigSnapshot, error) {
	empty := codexConfigSnapshot{
		existed:    false,
		hasMCP:     false,
		mcpRaw:     nil,
		hooksState: map[string]hookStateEntry{},
	}
	raw, err := os.ReadFile(path) //nolint:gosec // Path is within resolved Codex config dir.
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, fmt.Errorf("read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		empty.existed = true
		return empty, nil
	}
	var doc map[string]any
	if unmarshalErr := toml.Unmarshal(raw, &doc); unmarshalErr != nil {
		return empty, fmt.Errorf("parse TOML in %s: %w", path, unmarshalErr)
	}

	snap := codexConfigSnapshot{
		existed:    true,
		hasMCP:     false,
		mcpRaw:     nil,
		hooksState: parseHooksStateMap(doc),
	}
	if servers, ok := doc[mcpServersTableKey].(map[string]any); ok {
		if subfleet, hasSubfleet := servers[subfleetServerKey].(map[string]any); hasSubfleet {
			snap.hasMCP = true
			snap.mcpRaw = subfleet
		}
	}
	return snap, nil
}

// parseHooksStateMap extracts [hooks.state] table entries from a parsed config.toml document.
func parseHooksStateMap(doc map[string]any) map[string]hookStateEntry {
	out := make(map[string]hookStateEntry)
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
		out[key] = hookStateEntry{
			Enabled:     enabled,
			TrustedHash: trustedHash,
			Raw:         entryMap,
		}
	}
	return out
}

// buildInstallEdits constructs the minimal config/batchWrite edit set for install.
func buildInstallEdits(
	cfgSnap codexConfigSnapshot,
	desiredMCP mcpServerConfig,
	preSubfleetKeys map[string]struct{},
	postSubfleetHooks []rpcHookEntry,
) []rpcConfigEdit {
	var edits []rpcConfigEdit
	if !cfgSnap.matchesDesiredMCP(desiredMCP) {
		edits = append(edits, rpcConfigEdit{
			KeyPath:       mcpServerSubfleetKeyPath,
			MergeStrategy: mergeStrategyReplace,
			Value:         desiredMCP,
		})
	}
	postKeySet := make(map[string]struct{}, len(postSubfleetHooks))
	for i := range postSubfleetHooks {
		h := &postSubfleetHooks[i]
		postKeySet[h.Key] = struct{}{}
		if h.TrustStatus == hookTrustStatusTrusted && h.Enabled {
			continue
		}
		edits = append(edits, rpcConfigEdit{
			KeyPath:       hooksStateKeyPath(h.Key),
			MergeStrategy: mergeStrategyReplace,
			Value: hookStateWriteValue{
				Enabled:     true,
				TrustedHash: h.CurrentHash,
			},
		})
	}
	for _, oldKey := range slices.Sorted(maps.Keys(preSubfleetKeys)) {
		if _, stillPresent := postKeySet[oldKey]; stillPresent {
			continue
		}
		if _, persisted := cfgSnap.hooksState[oldKey]; !persisted {
			continue
		}
		edits = append(edits, rpcConfigEdit{
			KeyPath:       hooksStateKeyPath(oldKey),
			MergeStrategy: mergeStrategyReplace,
			Value:         nil,
		})
	}
	return edits
}

// dryRunConfigWillChange compares local config.toml against dry-run desired MCP and Subfleet hook trust state.
func dryRunConfigWillChange(
	cfgSnap codexConfigSnapshot,
	desiredMCP mcpServerConfig,
	preSubfleetKeys map[string]struct{},
	postSubfleetHooks []rpcHookEntry,
) bool {
	if !cfgSnap.matchesDesiredMCP(desiredMCP) {
		return true
	}
	postKeySet := make(map[string]struct{}, len(postSubfleetHooks))
	for i := range postSubfleetHooks {
		h := &postSubfleetHooks[i]
		postKeySet[h.Key] = struct{}{}
		if !cfgSnap.isHookTrusted(h.Key, h.CurrentHash) {
			return true
		}
	}
	for oldKey := range preSubfleetKeys {
		if _, stillPresent := postKeySet[oldKey]; stillPresent {
			continue
		}
		if _, persisted := cfgSnap.hooksState[oldKey]; persisted {
			return true
		}
	}
	return false
}

// buildUninstallHooksStateEdits computes collision-free hooks.state deletes and shifted third-party re-keys.
func buildUninstallHooksStateEdits(
	before, after []rpcHookEntry,
	persisted map[string]hookStateEntry,
) ([]rpcConfigEdit, error) {
	removedSubfleet, shifts, err := collectHookKeyShifts(before, after)
	if err != nil {
		return nil, err
	}

	desired := make(map[string]any)
	for k := range removedSubfleet {
		if _, ok := persisted[k]; ok {
			desired[k] = nil
		}
	}
	for _, shift := range shifts {
		if _, ok := persisted[shift.oldKey]; ok {
			desired[shift.oldKey] = nil
		}
	}
	for _, shift := range shifts {
		if entry, ok := persisted[shift.oldKey]; ok {
			desired[shift.newKey] = entry.toWriteMap()
		}
	}

	if len(desired) == 0 {
		return nil, nil
	}
	edits := make([]rpcConfigEdit, 0, len(desired))
	for _, key := range slices.Sorted(maps.Keys(desired)) {
		edits = append(edits, rpcConfigEdit{
			KeyPath:       hooksStateKeyPath(key),
			MergeStrategy: mergeStrategyReplace,
			Value:         desired[key],
		})
	}
	return edits, nil
}

// collectHookKeyShifts identifies removed Subfleet keys and surviving non-Subfleet hook key shifts per event.
func collectHookKeyShifts(before, after []rpcHookEntry) (
	removedSubfleet map[string]struct{},
	shifts []hookKeyShift,
	err error,
) {
	removedSubfleet = make(map[string]struct{})
	beforeOther := make(map[string][]rpcHookEntry)
	for i := range before {
		h := &before[i]
		if isSubfleetCommand(h.Command) {
			removedSubfleet[h.Key] = struct{}{}
			continue
		}
		beforeOther[h.EventName] = append(beforeOther[h.EventName], *h)
	}

	afterOther := make(map[string][]rpcHookEntry)
	for i := range after {
		h := &after[i]
		if isSubfleetCommand(h.Command) {
			continue
		}
		afterOther[h.EventName] = append(afterOther[h.EventName], *h)
	}

	for event, beforeList := range beforeOther {
		afterList := afterOther[event]
		if len(beforeList) != len(afterList) {
			return nil, nil, fmt.Errorf(
				"unexpected non-Subfleet hook count change for %s: before=%d after=%d",
				event, len(beforeList), len(afterList),
			)
		}
		for i := range beforeList {
			if beforeList[i].Key != afterList[i].Key {
				shifts = append(shifts, hookKeyShift{
					oldKey: beforeList[i].Key,
					newKey: afterList[i].Key,
				})
			}
		}
	}
	return removedSubfleet, shifts, nil
}

// collectSubfleetKeys returns the set of hook keys whose commands belong to Subfleet.
func collectSubfleetKeys(hooks []rpcHookEntry) map[string]struct{} {
	keys := make(map[string]struct{})
	for i := range hooks {
		if isSubfleetCommand(hooks[i].Command) {
			keys[hooks[i].Key] = struct{}{}
		}
	}
	return keys
}

// filterSubfleetHooks returns hook entries whose commands belong to Subfleet.
func filterSubfleetHooks(hooks []rpcHookEntry) []rpcHookEntry {
	var out []rpcHookEntry
	for i := range hooks {
		if isSubfleetCommand(hooks[i].Command) {
			out = append(out, hooks[i])
		}
	}
	return out
}

// remapHookEntries maps hooks/list keys produced under tmpDir onto canonical target hooks.json path.
func remapHookEntries(entries []rpcHookEntry, tmpDir, canonTmpDir, canonHooksPath string) []rpcHookEntry {
	tmpHooksPath := filepath.Join(tmpDir, hooksConfigFileName)
	canonTmpHooksPath := filepath.Join(canonTmpDir, hooksConfigFileName)
	out := make([]rpcHookEntry, len(entries))
	for i := range entries {
		mapped := entries[i]
		suffix := extractHookKeySuffix(mapped.Key, mapped.SourcePath, canonTmpHooksPath, tmpHooksPath)
		mapped.Key = canonHooksPath + suffix
		mapped.SourcePath = canonHooksPath
		out[i] = mapped
	}
	return out
}

// extractHookKeySuffix strips the leading hooks.json path prefix from a Codex hook key.
func extractHookKeySuffix(key string, prefixes ...string) string {
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(key, prefix) {
			return strings.TrimPrefix(key, prefix)
		}
	}
	return key
}

// canonicalHooksPath resolves symlinks for configDir/hooks.json when present to match Codex canonical keys.
func canonicalHooksPath(configDir string) string {
	target := filepath.Join(configDir, hooksConfigFileName)
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		return resolved
	}
	return filepath.Join(evalSymlinksOrClean(configDir), hooksConfigFileName)
}

// evalSymlinksOrClean returns filepath.EvalSymlinks(path) if resolvable, else filepath.Clean(path).
func evalSymlinksOrClean(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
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
