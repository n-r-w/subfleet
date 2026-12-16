//go:build !integration

package antigravity

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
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
	got := normalizeToolCall(mixed)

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
	got = normalizeToolCall(variants)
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
	got = normalizeToolCall(titleFallback)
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
	got = normalizeToolCall(cmdTitleWithArgs)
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
	got = normalizeToolCall(readCall)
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
	got = normalizeToolCall(mcpWithSummary)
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
	got = normalizeToolCall(mcpWithPathAndSummary)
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
	got = normalizeToolCall(otherWithoutSummary)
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
	result := normalizeToolResult(camel)

	// Assert the ID separately because JSONEq can round both numbers to the same float64.
	require.Contains(t, result, `"id":9007199254740993}`)
	require.JSONEq(t, `{"exit_code":2,"meta":[null,{"id":9007199254740993}],"output":"hello world"}`, result)

	// Act and assert the other spellings and plain string handling.
	require.JSONEq(t, `{"exit_code":0,"output":"ok"}`, normalizeToolResult(snake))
	require.Empty(t, normalizeToolResult(plain))
}

// TestCoalescerPreservesNormalizedExecuteToolOnUpdate verifies repeated command titles on updates keep Tool="execute".
func TestCoalescerPreservesNormalizedExecuteToolOnUpdate(t *testing.T) {
	t.Parallel()

	// Arrange a real coalescer wired with Antigravity's tool call and tool result normalizers.
	c := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil, nil)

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
	c := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil, nil)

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

// TestNormalizeLazyMatchesEagerMCP verifies lazy call_mcp_tool wrappers normalize identically to eager MCP calls.
func TestNormalizeLazyMatchesEagerMCP(t *testing.T) {
	t.Parallel()

	// Arrange equivalent eager and lazy payloads for subagent_start.
	eagerStart := updates.ToolCallPayload{
		ToolID:  "tc-start",
		Tool:    "Run mcp_subfleet_subagent_start",
		Subject: "",
		Args: map[string]any{
			"agent":       "coder",
			"prompt":      "implement feature",
			"toolSummary": "Start coder subagent",
		},
		Raw: jsontext.Value(`{"sessionUpdate":"tool_call","title":"Run mcp_subfleet_subagent_start","kind":"other"}`),
	}
	lazyStart := updates.ToolCallPayload{
		ToolID:  "tc-start",
		Tool:    "MCP Tool subagent_start",
		Subject: "",
		Args: map[string]any{
			"ServerName": "subfleet",
			"ToolName":   "subagent_start",
			"Arguments": map[string]any{
				"agent":       "coder",
				"prompt":      "implement feature",
				"toolSummary": "Start coder subagent",
			},
		},
		Raw: jsontext.Value(`{"sessionUpdate":"tool_call","title":"MCP Tool subagent_start","kind":"execute"}`),
	}

	// Act by normalizing both payloads.
	gotEager := normalizeToolCall(eagerStart)
	gotLazy := normalizeToolCall(lazyStart)

	// Assert identical tool name, subject, and flattened arguments.
	require.Equal(t, "mcp_subfleet_subagent_start", gotLazy.Tool)
	require.Equal(t, gotEager.Tool, gotLazy.Tool)
	require.Equal(t, gotEager.Subject, gotLazy.Subject)
	require.Equal(t, gotEager.Args, gotLazy.Args)

	// Arrange equivalent eager and lazy payloads with a default subject key (file_path).
	eagerAsteria := updates.ToolCallPayload{
		ToolID:  "tc-asteria",
		Tool:    "Run mcp_asteria_get_symbols_overview",
		Subject: "",
		Args: map[string]any{
			"file_path":   "internal/app/service.go",
			"toolSummary": "Inspect service symbols",
		},
		Raw: jsontext.Value(
			`{"sessionUpdate":"tool_call","title":"Run mcp_asteria_get_symbols_overview","kind":"other"}`,
		),
	}
	lazyAsteria := updates.ToolCallPayload{
		ToolID:  "tc-asteria",
		Tool:    "MCP Tool get_symbols_overview",
		Subject: "",
		Args: map[string]any{
			"ServerName": "asteria",
			"ToolName":   "get_symbols_overview",
			"Arguments": map[string]any{
				"file_path":   "internal/app/service.go",
				"toolSummary": "Inspect service symbols",
			},
		},
		Raw: jsontext.Value(`{"sessionUpdate":"tool_call","title":"MCP Tool get_symbols_overview","kind":"execute"}`),
	}

	// Act and assert identical normalization with default subject precedence.
	gotEager = normalizeToolCall(eagerAsteria)
	gotLazy = normalizeToolCall(lazyAsteria)
	require.Equal(t, gotEager.Tool, gotLazy.Tool)
	require.Equal(t, gotEager.Subject, gotLazy.Subject)
	require.Equal(t, gotEager.Args, gotLazy.Args)

	// Arrange a lazy MCP call with empty Arguments and no ServerName.
	lazyNoArgs := updates.ToolCallPayload{
		ToolID:  "tc-empty",
		Tool:    "MCP Tool workflow_list",
		Subject: "",
		Args: map[string]any{
			"ToolName":  "workflow_list",
			"Arguments": map[string]any{},
		},
		Raw: jsontext.Value(`{"sessionUpdate":"tool_call","title":"MCP Tool workflow_list","kind":"execute"}`),
	}

	// Act and assert the tool name is unwrapped without falling back to execute.
	gotNoArgs := normalizeToolCall(lazyNoArgs)
	require.Equal(t, "workflow_list", gotNoArgs.Tool)
	require.Empty(t, gotNoArgs.Subject)
	require.Empty(t, gotNoArgs.Args)

	// Arrange a lazy MCP call with title only and no rawInput.
	lazyTitleOnly := updates.ToolCallPayload{
		ToolID:  "tc-title",
		Tool:    "MCP Tool subagent_list",
		Subject: "",
		Args:    nil,
		Raw:     jsontext.Value(`{"sessionUpdate":"tool_call","title":"MCP Tool subagent_list","kind":"execute"}`),
	}

	// Act and assert the MCP Tool prefix is stripped instead of becoming execute.
	gotTitleOnly := normalizeToolCall(lazyTitleOnly)
	require.Equal(t, "subagent_list", gotTitleOnly.Tool)
	require.Empty(t, gotTitleOnly.Subject)
}

// TestCoalescerLazyAndEagerMCPEquality verifies coalesced ToolCall and ToolResult match between lazy and eager MCP.
func TestCoalescerLazyAndEagerMCPEquality(t *testing.T) {
	t.Parallel()

	// Arrange two coalescers wired with Antigravity's normalizers.
	eagerCoalescer := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil, nil)
	lazyCoalescer := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil, nil)

	// Act: replay the same subagent_send invocation in eager mode and lazy mode.
	eagerInit := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1",` +
		`"title":"Run mcp_subfleet_subagent_send","kind":"other","status":"in_progress",` +
		`"rawInput":{"session_id":"sf-1","message":"continue"}}}`
	eagerTerm := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1",` +
		`"title":"Run mcp_subfleet_subagent_send","kind":"other","status":"completed",` +
		`"rawOutput":"accepted"}}`

	lazyInit := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1",` +
		`"title":"MCP Tool subagent_send","kind":"execute","status":"in_progress",` +
		`"rawInput":{"ServerName":"subfleet","ToolName":"subagent_send",` +
		`"Arguments":{"session_id":"sf-1","message":"continue"}}}}`
	lazyTerm := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1",` +
		`"title":"MCP Tool subagent_send","kind":"execute","status":"completed",` +
		`"rawOutput":"accepted"}}`

	e1 := eagerCoalescer.Handle(jsontext.Value(eagerInit), true)
	e2 := eagerCoalescer.Handle(jsontext.Value(eagerTerm), true)
	l1 := lazyCoalescer.Handle(jsontext.Value(lazyInit), true)
	l2 := lazyCoalescer.Handle(jsontext.Value(lazyTerm), true)

	// Assert identical emitted ToolCall and ToolResult outputs in both modes.
	require.Equal(t, e1.Outputs, l1.Outputs)
	require.Equal(t, e2.Outputs, l2.Outputs)
}
