package antigravity

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"strings"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

// Canonical tool payload keys, kinds, and title prefixes used during normalization.
const (
	keyCommand         = "command"
	keyWorkingDir      = "working_dir"
	keyOutput          = "output"
	keyExitCode        = "exit_code"
	keyToolSummary     = "toolSummary"
	keyServerName      = "ServerName"
	keyToolName        = "ToolName"
	keyArguments       = "Arguments"
	kindExecute        = "execute"
	kindOther          = "other"
	runTitlePrefix     = "Run "
	mcpToolTitlePrefix = "MCP Tool "
	mcpToolNamePrefix  = "mcp_"
)

// rawToolMeta extracts title, kind, and update type from a raw ACP tool_call object.
type rawToolMeta struct {
	// SessionUpdate is the ACP update kind (for example, tool_call or tool_call_update).
	SessionUpdate string `json:"sessionUpdate"`
	// Title is the human-readable tool call title emitted by the peer.
	Title string `json:"title"`
	// Kind is the ACP tool category string (for example, execute or other).
	Kind string `json:"kind"`
}

// normalizeToolCall rewrites Antigravity mixed-case tool keys to snake_case and resolves tool name and subject.
func normalizeToolCall(payload updates.ToolCallPayload) updates.ToolCallPayload {
	meta := decodeRawToolMeta(payload.Raw)
	if unwrapped, ok := unwrapLazyMCP(payload, meta); ok {
		return unwrapped
	}
	if len(payload.Args) > 0 {
		payload.Args = normalizeArgs(payload.Args)
	}
	if payload.Subject == "" {
		payload.Subject = common.DefaultToolSubject(payload.Args)
	}
	if meta.Kind == kindOther {
		return normalizeOther(payload, meta.Title)
	}
	return applyTitleFallback(payload, meta.Title, meta.Kind)
}

// unwrapLazyMCP normalizes Antigravity's lazy call_mcp_tool wrapper to match eager MCP tool calls.
func unwrapLazyMCP(payload updates.ToolCallPayload, meta rawToolMeta) (updates.ToolCallPayload, bool) {
	if unwrapped, ok := unwrapLazyMCPArgs(payload, meta.Title); ok {
		return unwrapped, true
	}
	return unwrapLazyMCPTitle(payload, meta)
}

// unwrapLazyMCPArgs extracts the canonical MCP tool name and arguments from a call_mcp_tool payload.
func unwrapLazyMCPArgs(payload updates.ToolCallPayload, title string) (updates.ToolCallPayload, bool) {
	toolName, ok := payload.Args[keyToolName].(string)
	toolName = strings.TrimSpace(toolName)
	if !ok || toolName == "" {
		return payload, false
	}
	serverName, hasServer := payload.Args[keyServerName].(string)
	_, hasArgs := payload.Args[keyArguments]
	if !hasServer && !hasArgs && !strings.HasPrefix(title, mcpToolTitlePrefix) {
		return payload, false
	}
	serverName = strings.TrimSpace(serverName)
	canonical := toolName
	if serverName != "" && !strings.HasPrefix(toolName, mcpToolNamePrefix+serverName+"_") {
		canonical = mcpToolNamePrefix + serverName + "_" + toolName
	}
	payload.Tool = canonical
	payload.Args = flattenLazyArguments(payload.Args[keyArguments])
	payload.Subject = common.DefaultToolSubject(payload.Args)
	if payload.Subject == "" {
		payload.Subject = strings.TrimSpace(common.ToolSubject(payload.Args, keyToolSummary))
	}
	return payload, true
}

// flattenLazyArguments converts a lazy MCP Arguments object into normalized snake_case keys.
func flattenLazyArguments(raw any) map[string]any {
	rawArgs, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	if len(rawArgs) == 0 {
		return map[string]any{}
	}
	return normalizeArgs(rawArgs)
}

// unwrapLazyMCPTitle strips the MCP Tool prefix from lazy MCP call titles.
func unwrapLazyMCPTitle(payload updates.ToolCallPayload, meta rawToolMeta) (updates.ToolCallPayload, bool) {
	after, ok := strings.CutPrefix(meta.Title, mcpToolTitlePrefix)
	if !ok {
		return payload, false
	}
	// Terminal updates for lazy MCP calls omit rawInput; leave Tool empty so the coalescer keeps the canonical name.
	if meta.SessionUpdate == updates.KindToolCallUpdate && len(payload.Args) == 0 {
		payload.Tool = ""
		return payload, true
	}
	stripped := strings.TrimSpace(after)
	if stripped != "" && payload.Tool == meta.Title {
		payload.Tool = stripped
	}
	return payload, true
}

// normalizeOther preserves the tool name for kind="other" calls and falls back to toolSummary for Subject.
func normalizeOther(payload updates.ToolCallPayload, title string) updates.ToolCallPayload {
	if payload.Subject == "" {
		payload.Subject = strings.TrimSpace(common.ToolSubject(payload.Args, keyToolSummary))
	}
	stripped := strings.TrimSpace(strings.TrimPrefix(title, runTitlePrefix))
	if stripped != "" && payload.Tool == title {
		payload.Tool = stripped
	}
	return payload
}

// applyTitleFallback promotes ACP title to Subject when missing and replaces command-line titles with kind.
func applyTitleFallback(payload updates.ToolCallPayload, title, kind string) updates.ToolCallPayload {
	if payload.Subject == "" && title != "" {
		payload.Subject = title
		if kind != "" && payload.Tool == title {
			payload.Tool = kind
		}
		return payload
	}
	if kind == kindExecute && title != "" && payload.Tool == title &&
		(strings.ContainsAny(title, " \t") || title == payload.Subject) {
		payload.Tool = kind
	}
	return payload
}

// normalizeToolResult rewrites structured rawOutput objects into lowercase snake_case JSON, leaving strings untouched.
func normalizeToolResult(raw jsontext.Value) string {
	obj := common.ToolArguments(raw)
	if len(obj) == 0 {
		return ""
	}
	normalized := normalizeArgs(obj)
	encoded, err := json.Marshal(normalized, json.Deterministic(true))
	if err != nil {
		return ""
	}
	return string(encoded)
}

// normalizeArgs maps Antigravity's mixed-case command, working directory, output, and exit code keys.
func normalizeArgs(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	maps.Copy(out, in)
	promoteKey(out, keyCommand, "CommandLine", "command_line", "commandLine")
	promoteKey(out, keyWorkingDir, "Cwd", "WorkingDirectory")
	promoteKey(out, keyOutput, "combinedOutput", "combined_output")
	promoteKey(out, keyExitCode, "exitCode")
	return out
}

// promoteKey copies the first present alias into target (when target is absent) and removes alias keys.
func promoteKey(args map[string]any, target string, aliases ...string) {
	_, hasTarget := args[target]
	for _, alias := range aliases {
		if alias == target {
			continue
		}
		val, ok := args[alias]
		if !ok {
			continue
		}
		if !hasTarget {
			args[target] = val
			hasTarget = true
		}
		delete(args, alias)
	}
}

// decodeRawToolMeta reads sessionUpdate, title, and kind from the raw tool_call JSON object.
func decodeRawToolMeta(raw jsontext.Value) rawToolMeta {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return rawToolMeta{}
	}
	var meta rawToolMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return rawToolMeta{}
	}
	meta.SessionUpdate = strings.TrimSpace(meta.SessionUpdate)
	meta.Title = strings.TrimSpace(meta.Title)
	meta.Kind = strings.TrimSpace(meta.Kind)
	return meta
}
