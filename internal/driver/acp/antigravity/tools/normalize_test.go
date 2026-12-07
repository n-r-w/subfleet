//go:build !integration

package tools

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/driver/acp/updates"
)

// TestNormalize verifies mixed-case Antigravity tool key normalization and toolCall.title subject fallback.
func TestNormalize(t *testing.T) {
	t.Parallel()

	// Arrange a payload with mixed-case Antigravity keys.
	mixed := updates.ToolCallPayload{
		ToolID:  "tc-1",
		Tool:    "run_command",
		Subject: "",
		Args: map[string]any{
			"CommandLine":      "go test ./...",
			"WorkingDirectory": "/repo",
			"combinedOutput":   "ok",
			"exitCode":         0,
		},
		Raw: jsontext.Value(`{"title":"run_command","kind":"execute"}`),
	}

	// Act by normalizing the payload.
	got := Normalize(mixed)

	// Assert lowercase snake_case keys replaced mixed-case keys and command became the subject.
	require.Equal(t, "go test ./...", got.Subject)
	require.Equal(t, "run_command", got.Tool)
	require.Equal(t, map[string]any{
		"command":     "go test ./...",
		"working_dir": "/repo",
		"output":      "ok",
		"exit_code":   0,
	}, got.Args)

	// Arrange camelCase / snake_case variants.
	variants := updates.ToolCallPayload{
		ToolID:  "tc-2",
		Tool:    "run_command",
		Subject: "",
		Args: map[string]any{
			"commandLine":     "ls -la",
			"Cwd":             "/tmp",
			"combined_output": "files",
			"exit_code":       1,
		},
		Raw: nil,
	}

	// Act and assert lowercase snake_case normalization.
	got = Normalize(variants)
	require.Equal(t, "ls -la", got.Subject)
	require.Equal(t, map[string]any{
		"command":     "ls -la",
		"working_dir": "/tmp",
		"output":      "files",
		"exit_code":   1,
	}, got.Args)

	// Arrange an execute tool_call with empty rawInput where toolCall.title holds the command line.
	titleFallback := updates.ToolCallPayload{
		ToolID:  "tc-3",
		Tool:    "git status --short",
		Subject: "",
		Args:    nil,
		Raw:     jsontext.Value(`{"title":"git status --short","kind":"execute"}`),
	}

	// Act and assert title is preserved as Subject and Tool falls back to kind.
	got = Normalize(titleFallback)
	require.Equal(t, "execute", got.Tool)
	require.Equal(t, "git status --short", got.Subject)

	// Arrange an execute tool_call where title duplicates the command argument from rawInput.
	cmdTitleWithArgs := updates.ToolCallPayload{
		ToolID:  "tc-4",
		Tool:    "go test ./...",
		Subject: "",
		Args: map[string]any{
			"CommandLine": "go test ./...",
		},
		Raw: jsontext.Value(`{"title":"go test ./...","kind":"execute"}`),
	}

	// Act and assert command-line title is replaced by kind as Tool so it is not duplicated with Subject.
	got = Normalize(cmdTitleWithArgs)
	require.Equal(t, "execute", got.Tool)
	require.Equal(t, "go test ./...", got.Subject)
}

// TestNormalizeResult verifies structured rawOutput normalization preserves exit metadata while ignoring strings.
func TestNormalizeResult(t *testing.T) {
	t.Parallel()

	// Arrange structured object results with mixed-case keys and a plain string result.
	camel := jsontext.Value(`{"combinedOutput":"hello world","exitCode":2}`)
	snake := jsontext.Value(`{"combined_output":"ok","exit_code":0}`)
	plain := jsontext.Value(`"plain text output"`)

	// Act and assert structured objects normalize keys deterministically and preserve exit_code.
	require.JSONEq(t, `{"exit_code":2,"output":"hello world"}`, NormalizeResult(camel))
	require.JSONEq(t, `{"exit_code":0,"output":"ok"}`, NormalizeResult(snake))
	require.Empty(t, NormalizeResult(plain))
}

// TestCoalescerPreservesNormalizedExecuteToolOnUpdate verifies repeated command titles on updates keep Tool="execute".
func TestCoalescerPreservesNormalizedExecuteToolOnUpdate(t *testing.T) {
	t.Parallel()

	// Arrange a real coalescer wired with Antigravity's tool call and tool result normalizers.
	c := updates.NewCoalescer(Normalize, NormalizeResult, nil, nil)

	// Act: initial execute tool_call uses command line as title, followed by terminal update repeating it.
	initCall := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-exec",` +
		`"title":"echo ok","kind":"execute","status":"in_progress","rawInput":{"CommandLine":"echo ok"}}}`
	ev1 := c.Handle(jsontext.Value(initCall), true)

	termUpdate := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-exec",` +
		`"title":"echo ok","kind":"execute","status":"completed","rawOutput":{"combinedOutput":"ok","exitCode":0}}}`
	ev2 := c.Handle(jsontext.Value(termUpdate), true)

	// Assert both ToolCall and ToolResult keep Tool="execute", Subject="echo ok", and normalized JSON output.
	require.Len(t, ev1.Outputs, 1)
	require.Equal(t, state.ToolCall, ev1.Outputs[0].Kind)
	require.Equal(t, "execute", ev1.Outputs[0].Tool)
	require.Equal(t, "echo ok", ev1.Outputs[0].Subject)

	require.Len(t, ev2.Outputs, 1)
	require.Equal(t, state.ToolResult, ev2.Outputs[0].Kind)
	require.Equal(t, "execute", ev2.Outputs[0].Tool)
	require.JSONEq(t, `{"exit_code":0,"output":"ok"}`, ev2.Outputs[0].Text)
}
