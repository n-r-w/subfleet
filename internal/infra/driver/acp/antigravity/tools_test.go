//go:build !integration

package antigravity

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
)

// TestNormalize verifies mixed-case Antigravity tool key normalization and toolCall.title subject fallback.
func TestNormalize(t *testing.T) {
	t.Parallel()

	// Arrange a payload with mixed-case Antigravity keys.
	mixed := updates.ToolCallPayload{
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-1",
		Tool:       "run_command",
		Subject:    "",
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
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-2",
		Tool:       "run_command",
		Subject:    "",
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
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-3",
		Tool:       "git status --short",
		Subject:    "",
		Args:       nil,
		Raw:        jsontext.Value(`{"title":"git status --short","kind":"execute"}`),
	}

	// Act and assert title is preserved as Subject and Tool falls back to kind.
	got = normalizeToolCall(titleFallback)
	require.Equal(t, "execute", got.Tool)
	require.Equal(t, "git status --short", got.Subject)

	// Arrange an execute tool_call where title duplicates the command argument from rawInput.
	cmdTitleWithArgs := updates.ToolCallPayload{
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-4",
		Tool:       "go test ./...",
		Subject:    "",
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
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-5",
		Tool:       "File docs/arch.md",
		Subject:    "",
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
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-6",
		Tool:       "Run mcp_pi-workflows_workflow_transition",
		Subject:    "",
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
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-7",
		Tool:       "Run mcp_asteria_get_symbols_overview",
		Subject:    "",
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
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-8",
		Tool:       "Run manage_task",
		Subject:    "",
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

	// Arrange an underscore-bearing foreign name and a near-match for an official tool.
	for _, name := range []string{"mcp_my_server_do_thing", "mcp_subfleet_workflow_transition_extra"} {
		title := "Run " + name
		payload := updates.ToolCallPayload{
			ToolServer: "",
			MCP:        false,
			ToolID:     "tc-9",
			Tool:       title,
			Subject:    "",
			Args:       nil,
			Raw:        jsontext.Value(`{"title":"` + title + `","kind":"other"}`),
		}

		// Act by normalizing the eager title.
		got = normalizeToolCall(payload)

		// Assert neither ambiguous name supplies a canonical server.
		require.Empty(t, got.ToolServer)
		require.Equal(t, name, got.Tool)
	}
}

// TestNormalizeResult verifies structured rawOutput normalization preserves exit metadata while ignoring strings.
func TestNormalizeResult(t *testing.T) {
	t.Parallel()

	// Arrange structured object results with mixed-case keys and a plain string result.
	camel := jsontext.Value(`{"combinedOutput":"hello world","exitCode":2,"meta":[null,{"id":9007199254740993}]}`)
	snake := jsontext.Value(`{"combined_output":"ok","exit_code":0}`)
	plain := jsontext.Value(`"plain text output"`)

	normalize := func(raw jsontext.Value) updates.NormalizedToolResult {
		return normalizeToolResult(updates.ToolResultPayload{
			MCP: false,
			Raw: raw,
		})
	}

	// Act on the result with a nested numeric ID.
	result := normalize(camel)

	// Assert the ID separately because JSONEq can round both numbers to the same float64.
	require.Contains(t, result.Text, `"id":9007199254740993}`)
	require.JSONEq(t, `{"exit_code":2,"meta":[null,{"id":9007199254740993}],"output":"hello world"}`, result.Text)

	// Act and assert the other spellings and plain string handling.
	require.JSONEq(t, `{"exit_code":0,"output":"ok"}`, normalize(snake).Text)
	require.Equal(t, updates.NormalizedToolResult{}, normalize(plain))

	// Arrange application JSON that has an isError property but no MCP payload fields.
	const application = `{"isError":true,"value":"ordinary"}`

	// Act by interpreting the result.
	result = normalize(jsontext.Value(application))

	// Assert its JSON is retained and no transport failure is inferred.
	require.JSONEq(t, application, result.Text)
	require.False(t, result.Failed)
	require.Empty(t, result.Output)
}

// TestCoalescerPreservesNormalizedExecuteToolOnUpdate verifies repeated command titles on updates keep Tool="execute".
func TestCoalescerPreservesNormalizedExecuteToolOnUpdate(t *testing.T) {
	t.Parallel()

	// Arrange a real coalescer wired with Antigravity's tool call and tool result normalizers.
	c := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil)

	// Act: initial execute tool_call uses command line as title, followed by terminal update repeating it.
	initCall := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-exec",` +
		`"title":"echo ok","kind":"execute","status":"in_progress","rawInput":{"CommandLine":"echo ok"}}}`
	ev1 := c.Handle(jsontext.Value(initCall), true)

	termUpdate := `{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-exec",` +
		`"title":"echo ok","kind":"execute","status":"completed","rawOutput":{"combinedOutput":"ok","exitCode":0}}}`
	ev2 := c.Handle(jsontext.Value(termUpdate), true)

	// Assert both ToolCall and ToolResult keep Tool="execute", Subject="echo ok", and normalized JSON output.
	require.Len(t, ev1.Outputs, 1)
	require.Equal(t, execution.ToolCall, ev1.Outputs[0].Kind)
	require.Equal(t, "execute", ev1.Outputs[0].Tool)
	require.Equal(t, "echo ok", ev1.Outputs[0].Subject)

	require.Len(t, ev2.Outputs, 1)
	require.Equal(t, execution.ToolResult, ev2.Outputs[0].Kind)
	require.Equal(t, "execute", ev2.Outputs[0].Tool)
	require.JSONEq(t, `{"exit_code":0,"output":"ok"}`, ev2.Outputs[0].Text)
}

// TestCoalescerPreservesNormalizedOtherToolOnUpdate verifies MCP calls keep tool name and toolSummary subject.
func TestCoalescerPreservesNormalizedOtherToolOnUpdate(t *testing.T) {
	t.Parallel()

	// Arrange a real coalescer wired with Antigravity's tool call and tool result normalizers.
	c := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil)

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
	require.Equal(t, execution.ToolCall, ev1.Outputs[0].Kind)
	require.Equal(t, "mcp_pi-workflows_workflow_transition", ev1.Outputs[0].Tool)
	require.Equal(t, "Advance workflow to verify_implementation", ev1.Outputs[0].Subject)
	require.Equal(t, "verify_implementation", ev1.Outputs[0].Args["stage_id"])

	require.Len(t, ev2.Outputs, 1)
	require.Equal(t, execution.ToolResult, ev2.Outputs[0].Kind)
	require.Equal(t, "mcp_pi-workflows_workflow_transition", ev2.Outputs[0].Tool)
	require.Equal(t, "stage activated", ev2.Outputs[0].Text)
}

// TestNormalizeLazyMatchesEagerMCP verifies lazy call_mcp_tool wrappers normalize identically to eager MCP calls.
func TestNormalizeLazyMatchesEagerMCP(t *testing.T) {
	t.Parallel()

	// Arrange equivalent eager and lazy payloads for subagent_start.
	eagerStart := updates.ToolCallPayload{
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-start",
		Tool:       "Run mcp_subfleet_836f864f_subagent_start",
		Subject:    "",
		Args: map[string]any{
			"agent":       "coder",
			"prompt":      "implement feature",
			"toolSummary": "Start coder subagent",
		},
		Raw: jsontext.Value(
			`{"sessionUpdate":"tool_call","title":"Run mcp_subfleet_836f864f_subagent_start","kind":"other"}`,
		),
	}
	lazyStart := updates.ToolCallPayload{
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-start",
		Tool:       "MCP Tool subagent_start",
		Subject:    "",
		Args: map[string]any{
			"ServerName": "subfleet_f5e7b250",
			"ToolName":   "mcp_subfleet_f5e7b250_subagent_start",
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
	require.Equal(t, "subfleet", gotLazy.ToolServer)
	require.Equal(t, gotEager.ToolServer, gotLazy.ToolServer)
	require.Equal(t, "subagent_start", gotLazy.Tool)
	require.Equal(t, gotEager.Tool, gotLazy.Tool)
	require.Equal(t, gotEager.Subject, gotLazy.Subject)
	require.Equal(t, gotEager.Args, gotLazy.Args)

	// Act on the same eager invocation without the optional display prefix.
	eagerStart.Tool = "mcp_subfleet_836f864f_subagent_start"
	eagerStart.Raw = jsontext.Value(
		`{"sessionUpdate":"tool_call","title":"mcp_subfleet_836f864f_subagent_start","kind":"other"}`,
	)
	gotBare := normalizeToolCall(eagerStart)

	// Assert the bare eager namespace carries the same identity.
	require.Equal(t, gotLazy.ToolServer, gotBare.ToolServer)
	require.Equal(t, gotLazy.Tool, gotBare.Tool)

	// Arrange ambiguous eager and explicitly qualified lazy foreign calls with a default subject key.
	eagerAsteria := updates.ToolCallPayload{
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-asteria",
		Tool:       "Run mcp_pi-workflows_get_symbols_overview",
		Subject:    "",
		Args: map[string]any{
			"file_path":   "internal/app/service.go",
			"toolSummary": "Inspect service symbols",
		},
		Raw: jsontext.Value(
			`{"sessionUpdate":"tool_call","title":"Run mcp_pi-workflows_get_symbols_overview","kind":"other"}`,
		),
	}
	lazyAsteria := updates.ToolCallPayload{
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-asteria",
		Tool:       "MCP Tool get_symbols_overview",
		Subject:    "",
		Args: map[string]any{
			"ServerName": "pi-workflows",
			"ToolName":   "mcp_pi-workflows_get_symbols_overview",
			"Arguments": map[string]any{
				"file_path":   "internal/app/service.go",
				"toolSummary": "Inspect service symbols",
			},
		},
		Raw: jsontext.Value(`{"sessionUpdate":"tool_call","title":"MCP Tool get_symbols_overview","kind":"execute"}`),
	}

	// Act by normalizing the two foreign calls.
	gotEager = normalizeToolCall(eagerAsteria)
	gotLazy = normalizeToolCall(lazyAsteria)

	// Assert only the explicit lazy identity is split, with the same subject and args.
	require.Empty(t, gotEager.ToolServer)
	require.Equal(t, "mcp_pi-workflows_get_symbols_overview", gotEager.Tool)
	require.Equal(t, "pi-workflows", gotLazy.ToolServer)
	require.Equal(t, "get_symbols_overview", gotLazy.Tool)
	require.Equal(t, gotEager.Subject, gotLazy.Subject)
	require.Equal(t, gotEager.Args, gotLazy.Args)

	// Arrange a lazy MCP call with empty Arguments and no ServerName.
	lazyNoArgs := updates.ToolCallPayload{
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-empty",
		Tool:       "MCP Tool workflow_list",
		Subject:    "",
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
		ToolServer: "",
		MCP:        false,
		ToolID:     "tc-title",
		Tool:       "MCP Tool subagent_list",
		Subject:    "",
		Args:       nil,
		Raw:        jsontext.Value(`{"sessionUpdate":"tool_call","title":"MCP Tool subagent_list","kind":"execute"}`),
	}

	// Act and assert the MCP Tool prefix is stripped instead of becoming execute.
	gotTitleOnly := normalizeToolCall(lazyTitleOnly)
	require.Equal(t, "subagent_list", gotTitleOnly.Tool)
	require.Empty(t, gotTitleOnly.ToolServer)
	require.Empty(t, gotTitleOnly.Subject)
}

// TestCoalescerLazyAndEagerMCPEquality verifies coalesced ToolCall and ToolResult match between lazy and eager MCP.
func TestCoalescerLazyAndEagerMCPEquality(t *testing.T) {
	t.Parallel()

	// Arrange two coalescers wired with Antigravity's normalizers.
	eagerCoalescer := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil)
	lazyCoalescer := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil)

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
	require.Len(t, l1.Outputs, 1)
	require.Len(t, l2.Outputs, 1)
	require.Equal(t, "subfleet", l1.Outputs[0].ToolServer)
	require.Equal(t, "subfleet", l2.Outputs[0].ToolServer)
}

// TestCoalescerLateMCPIdentity verifies a refinement survives args-less settlement with a failed MCP envelope.
func TestCoalescerLateMCPIdentity(t *testing.T) {
	t.Parallel()

	// Arrange a title-only invocation, followed by canonical identity and then settlement.
	c := updates.NewCoalescer(normalizeToolCall, normalizeToolResult, nil)
	const initial = `{"update":{"sessionUpdate":"tool_call","toolCallId":"tc","title":"MCP Tool workflow_transition"}}`
	const patch = `{"update":{"sessionUpdate":"tool_call_update","toolCallId":"tc","rawInput":` +
		`{"ServerName":"subfleet","ToolName":"workflow_transition","Arguments":{"to":"verify"}}}}`
	const envelope = `{"content":[{"type":"text","text":"not allowed"}],"isError":true,` +
		`"output":"summary","combinedOutput":"original detail"}`
	const final = `{"update":{"sessionUpdate":"tool_call_update","toolCallId":"tc",` +
		`"title":"MCP Tool workflow_transition","status":"completed","rawOutput":` + envelope + `}}`

	// Act by feeding the three notifications through the coalescer.
	call := c.Handle(jsontext.Value(initial), true)
	refinement := c.Handle(jsontext.Value(patch), true)
	settlement := c.Handle(jsontext.Value(final), true)

	// Assert the initial call stays unknown, only settlement emits a result, and no diagnostic is discarded.
	require.Len(t, call.Outputs, 1)
	require.Empty(t, call.Outputs[0].ToolServer)
	require.Empty(t, refinement.Outputs)
	require.Len(t, settlement.Outputs, 1)
	result := settlement.Outputs[0]
	require.Equal(t, execution.ToolResult, result.Kind)
	require.Equal(t, call.Outputs[0].ToolID, result.ToolID)
	require.Equal(t, "subfleet", result.ToolServer)
	require.Equal(t, "workflow_transition", result.Tool)
	require.Equal(t, map[string]any{"to": "verify"}, result.Args)
	require.True(t, result.Failed)
	require.JSONEq(t, envelope, result.Text)
	require.Equal(t, "not allowed", result.ToolOutput)
}
