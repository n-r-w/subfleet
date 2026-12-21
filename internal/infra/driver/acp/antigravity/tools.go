package antigravity

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/n-r-w/subfleet/internal/infra/antigravity/mcptool"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

// Antigravity ACP tool kinds that require title fallback handling.
const (
	kindExecute = "execute"
	kindOther   = "other"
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
	if server, tool, args, ok := mcptool.UnwrapLazy(meta.Title, payload.Args); ok {
		payload.ToolServer, payload.Tool, payload.Args = server, tool, args
		payload.MCP = true
		payload.Subject = mcptool.Subject(args)
		return payload
	}
	if unwrapped, ok := unwrapLazyMCPTitle(payload, meta); ok {
		return unwrapped
	}
	if len(payload.Args) > 0 {
		payload.Args = mcptool.NormalizeArgs(payload.Args)
	}
	if strings.HasPrefix(meta.Title, mcptool.RunPrefix) && payload.Tool == meta.Title {
		if server, tool, ok := mcptool.EagerIdentity(meta.Title); ok {
			payload.ToolServer, payload.Tool = server, tool
			payload.MCP = true
			if payload.Subject == "" {
				payload.Subject = mcptool.Subject(payload.Args)
			}
			return payload
		}
	}
	if payload.Subject == "" {
		payload.Subject = common.DefaultToolSubject(payload.Args)
	}
	if meta.Kind == kindOther {
		return normalizeOther(payload, meta.Title)
	}
	return applyTitleFallback(payload, meta.Title, meta.Kind)
}

// unwrapLazyMCPTitle strips the MCP Tool prefix from lazy MCP call titles.
func unwrapLazyMCPTitle(payload updates.ToolCallPayload, meta rawToolMeta) (updates.ToolCallPayload, bool) {
	after, ok := strings.CutPrefix(meta.Title, mcptool.LazyTitlePrefix)
	if !ok {
		return payload, false
	}
	payload.MCP = true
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
		payload.Subject = mcptool.Subject(payload.Args)
	}
	stripped := strings.TrimSpace(strings.TrimPrefix(title, mcptool.RunPrefix))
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

// normalizeToolResult keeps diagnostic text apart from the optional unwrapped MCP result.
func normalizeToolResult(payload updates.ToolResultPayload) updates.NormalizedToolResult {
	raw := payload.Raw
	var output string
	var failed bool
	if payload.MCP {
		output, failed = mcptool.Result(raw)
	}
	text := normalizedResultText(raw)
	if text == "" && output != "" && raw.Kind() == jsontext.KindString {
		// Use the decoded envelope as the comparison text for string-encoded MCP results.
		_ = json.Unmarshal(raw, &text)
	}
	if output == text {
		output = ""
	}
	return updates.NormalizedToolResult{
		Text:   text,
		Output: output,
		Failed: failed,
	}
}

// normalizedResultText formats Antigravity object keys only when no diagnostic member would be dropped.
func normalizedResultText(raw jsontext.Value) string {
	obj := common.ToolArguments(raw)
	if len(obj) == 0 {
		return ""
	}
	normalized := mcptool.NormalizeArgs(obj)
	// Alias promotion changes the number of keys only when two names compete for one slot.
	if len(normalized) != len(obj) {
		return string(raw)
	}
	encoded, err := json.Marshal(normalized, json.Deterministic(true))
	if err != nil {
		return ""
	}
	return string(encoded)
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
