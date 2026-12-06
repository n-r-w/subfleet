// Package tools normalizes Antigravity ACP tool-call payloads into Subfleet's standard schema.
package tools

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"strings"

	"github.com/n-r-w/subfleet/internal/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/driver/common"
)

const (
	keyCommand    = "command"
	keyWorkingDir = "working_dir"
	keyOutput     = "output"
	keyExitCode   = "exit_code"
	kindExecute   = "execute"
)

// rawToolMeta extracts title and kind from a raw ACP tool_call update object for subject fallback.
type rawToolMeta struct {
	Title string `json:"title"`
	Kind  string `json:"kind"`
}

// Normalize rewrites Antigravity mixed-case tool keys to lowercase snake_case and preserves title subject fallback.
func Normalize(payload updates.ToolCallPayload) updates.ToolCallPayload {
	if len(payload.Args) > 0 {
		payload.Args = normalizeArgs(payload.Args)
	}
	if payload.Subject == "" {
		payload.Subject = common.DefaultToolSubject(payload.Args)
	}
	title, kind := decodeRawToolMeta(payload.Raw)
	if payload.Subject == "" && title != "" {
		payload.Subject = title
		if kind != "" && payload.Tool == title {
			payload.Tool = kind
		}
	} else if kind == kindExecute && title != "" && payload.Tool == title &&
		(strings.ContainsAny(title, " \t") || title == payload.Subject) {
		payload.Tool = kind
	}
	return payload
}

// NormalizeResult rewrites structured rawOutput objects into lowercase snake_case JSON, leaving strings untouched.
func NormalizeResult(raw jsontext.Value) string {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || len(obj) == 0 {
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

// decodeRawToolMeta reads title and kind from the raw tool_call JSON object.
func decodeRawToolMeta(raw jsontext.Value) (title, kind string) {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return "", ""
	}
	var meta rawToolMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return "", ""
	}
	return strings.TrimSpace(meta.Title), strings.TrimSpace(meta.Kind)
}
