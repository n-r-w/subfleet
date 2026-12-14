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

	// Arrange a read tool_call whose title carries the relative file path.
	readCall := updates.ToolCallPayload{
		ToolID:  "tc-5",
		Tool:    "File docs/arch.md",
		Subject: "",
		Args: map[string]any{
			"Path": "/repo/docs/arch.md",
		},
		Raw: jsontext.Value(`{"title":"File docs/arch.md","kind":"read"}`),
	}

	// Act and assert read keeps kind as Tool and title as Subject.
	got = Normalize(readCall)
	require.Equal(t, "read", got.Tool)
	require.Equal(t, "File docs/arch.md", got.Subject)

	// Arrange an MCP other tool_call with toolSummary and no default subject key.
	mcpWithSummary := updates.ToolCallPayload{
		ToolID:  "tc-6",
		Tool:    "Run mcp_pi-workflows_workflow_transition",
		Subject: "",
		Args: map[string]any{
			"stage_id":         "verify_implementation",
			"completion_basis": "Completed updates.",
			"toolSummary":      "Advance workflow to verify_implementation",
		},
		Raw: jsontext.Value(`{"title":"Run mcp_pi-workflows_workflow_transition","kind":"other"}`),
	}

	// Act and assert the tool name drops the Run prefix instead of becoming other and uses toolSummary as Subject.
	got = Normalize(mcpWithSummary)
	require.Equal(t, "mcp_pi-workflows_workflow_transition", got.Tool)
	require.Equal(t, "Advance workflow to verify_implementation", got.Subject)

	// Arrange an MCP other tool_call that has both a default subject key and toolSummary.
	mcpWithPathAndSummary := updates.ToolCallPayload{
		ToolID:  "tc-7",
		Tool:    "Run mcp_asteria_get_symbols_overview",
		Subject: "",
		Args: map[string]any{
			"file_path":   "docs/arch.md",
			"toolSummary": "Inspect arch.md symbols",
		},
		Raw: jsontext.Value(`{"title":"Run mcp_asteria_get_symbols_overview","kind":"other"}`),
	}

	// Act and assert the default subject key takes precedence over toolSummary while stripping Run from Tool.
	got = Normalize(mcpWithPathAndSummary)
	require.Equal(t, "mcp_asteria_get_symbols_overview", got.Tool)
	require.Equal(t, "docs/arch.md", got.Subject)

	// Arrange an other tool_call without default subject keys or a non-empty toolSummary.
	otherWithoutSummary := updates.ToolCallPayload{
		ToolID:  "tc-8",
		Tool:    "Run manage_task",
		Subject: "",
		Args: map[string]any{
			"Action":      "status",
			"TaskId":      "cmd-42",
			"toolSummary": "   ",
		},
		Raw: jsontext.Value(`{"title":"Run manage_task","kind":"other"}`),
	}

	// Act and assert Subject stays empty so watch falls back to summarizing arguments while Tool keeps the tool name.
	got = Normalize(otherWithoutSummary)
	require.Equal(t, "manage_task", got.Tool)
	require.Empty(t, got.Subject)
}

// TestNormalizeResult verifies structured rawOutput normalization preserves exit metadata while ignoring strings.
func TestNormalizeResult(t *testing.T) {
	t.Parallel()

	// Arrange structured object results with mixed-case keys and a plain string result.
	camel := jsontext.Value(`{"combinedOutput":"hello world","exitCode":2,"meta":[null,{"id":9007199254740993}]}`)
	snake := jsontext.Value(`{"combined_output":"ok","exit_code":0}`)
	plain := jsontext.Value(`"plain text output"`)

	// Act on the result with a nested numeric ID.
	result := NormalizeResult(camel)

	// Assert the ID separately because JSONEq can round both numbers to the same float64.
	require.Contains(t, result, `"id":9007199254740993}`)
	require.JSONEq(t, `{"exit_code":2,"meta":[null,{"id":9007199254740993}],"output":"hello world"}`, result)

	// Act and assert the other spellings and plain string handling.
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

// TestCoalescerPreservesNormalizedOtherToolOnUpdate verifies MCP calls keep tool name and toolSummary subject.
func TestCoalescerPreservesNormalizedOtherToolOnUpdate(t *testing.T) {
	t.Parallel()

	// Arrange a real coalescer wired with Antigravity's tool call and tool result normalizers.
	c := updates.NewCoalescer(Normalize, NormalizeResult, nil, nil)

	// Act: initial MCP tool_call and terminal update repeat the Run-prefixed title with kind="other".
	initCall := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-mcp",` +
		`"title":"Run mcp_pi-workflows_workflow_transition","kind":"other","status":"in_progress",` +
		`"rawInput":{"stage_id":"verify_implementation","toolSummary":"Advance workflow to verify_implementation"}}}`
	ev1 := c.Handle(jsontext.Value(initCall), true)

	termUpdate := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-mcp",` +
		`"title":"Run mcp_pi-workflows_workflow_transition","kind":"other","status":"completed",` +
		`"rawOutput":"stage activated"}}`
	ev2 := c.Handle(jsontext.Value(termUpdate), true)

	// Assert both ToolCall and ToolResult keep the stripped MCP tool name and ToolCall records toolSummary as Subject.
	require.Len(t, ev1.Outputs, 1)
	require.Equal(t, state.ToolCall, ev1.Outputs[0].Kind)
	require.Equal(t, "mcp_pi-workflows_workflow_transition", ev1.Outputs[0].Tool)
	require.Equal(t, "Advance workflow to verify_implementation", ev1.Outputs[0].Subject)
	require.Equal(t, "verify_implementation", ev1.Outputs[0].Args["stage_id"])

	require.Len(t, ev2.Outputs, 1)
	require.Equal(t, state.ToolResult, ev2.Outputs[0].Kind)
	require.Equal(t, "mcp_pi-workflows_workflow_transition", ev2.Outputs[0].Tool)
	require.Equal(t, "stage activated", ev2.Outputs[0].Text)
}
