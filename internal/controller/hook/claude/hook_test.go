//go:build !integration

package claude

//go:generate go tool mockgen -destination=runner_mock_test.go -package=claude -build_constraint=!integration github.com/n-r-w/subfleet/internal/controller/hook Runner

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	"github.com/n-r-w/subfleet/internal/domain/client"
)

// TestAdapterMetadataAndFailOpenGuards verifies client naming, event dispatch, and fail-open input guards.
func TestAdapterMetadataAndFailOpenGuards(t *testing.T) {
	t.Parallel()

	// Arrange Claude adapter and hook service.
	adapter := New()
	svc := hook.New(nil, adapter)

	// Assert adapter exposes the expected CLI client name.
	require.Equal(t, client.Claude, adapter.Name())
	require.Equal(t, "claude", client.Claude)

	// Act & Assert unsupported event returns an error directly and fails open through Service.
	_, err := adapter.Hook(t.Context(), "unknown-event", nil, hook.Env{})
	require.Error(t, err)

	var out bytes.Buffer
	require.NoError(t, svc.RunHook(t.Context(), client.Claude, "unknown-event", hook.Env{}, &out))
	require.Equal(t, hook.EmptyHookReply, out.String())

	// Act & Assert malformed JSON fails open on both session-start and post-tool.
	for _, event := range []string{client.EventSessionStart, client.EventPostTool} {
		out.Reset()
		env := hook.Env{
			Stdin:           strings.NewReader(`{not-json`),
			BoundSession:    mo.None[string](),
			BoundSessionErr: nil,
			ManagedByHooks:  true,
		}
		_, hookErr := adapter.Hook(t.Context(), event, nil, env)
		require.Error(t, hookErr)

		env.Stdin = strings.NewReader(`{not-json`)
		require.NoError(t, svc.RunHook(t.Context(), client.Claude, event, env, &out))
		require.Equal(t, hook.EmptyHookReply, out.String())
	}

	// Act & Assert session-start with empty stdin, blank session_id, unknown source, or nil runner returns empty reply.
	noOpPayloads := []string{
		"",
		`{"session_id":"","cwd":"/tmp","source":"startup"}`,
		`{"session_id":"   ","cwd":"/tmp","source":"startup"}`,
		`{"session_id":"sess-1","cwd":"/tmp","source":""}`,
		`{"session_id":"sess-1","cwd":"/tmp","source":"unknown"}`,
		`{"session_id":"sess-1","cwd":"/tmp","source":"startup"}`,
	}
	for _, payload := range noOpPayloads {
		reply, hookErr := adapter.Hook(t.Context(), client.EventSessionStart, nil, hook.Env{
			Stdin:           strings.NewReader(payload),
			BoundSession:    mo.None[string](),
			BoundSessionErr: nil,
			ManagedByHooks:  true,
		})
		require.NoError(t, hookErr)
		require.Empty(t, reply)
	}
}

// TestSessionStartDispatch verifies startup, clear, fork, compact, resume, empty message, and BoundSession forwarding.
func TestSessionStartDispatch(t *testing.T) {
	t.Parallel()

	t.Run("startup, clear, and fork invoke SessionStart with trimmed fields and BoundSession", func(t *testing.T) {
		t.Parallel()

		for _, src := range []string{"startup", "clear", "fork"} {
			// Arrange mock Runner expecting SessionStart.
			ctrl := gomock.NewController(t)
			runner := NewMockRunner(ctrl)
			runner.EXPECT().SessionStart(gomock.Any(), hook.SessionStartInput{
				InheritsInstructions: false,
				IncludeInstructions:  false,
				ConversationID:       "claude-sess-1",
				CWD:                  "/tmp/work",
				BoundSession:         mo.Some("sf-99"),
				ManagedByHooks:       true,
				CheckpointSource:     "",
			}).Return("<subfleet>ok</subfleet>", nil)

			svc := hook.New(runner, New())
			var out bytes.Buffer

			// Act: invoke session-start hook.
			err := svc.RunHook(t.Context(), client.Claude, client.EventSessionStart, hook.Env{
				Stdin: strings.NewReader(
					`{"session_id":" claude-sess-1 ","cwd":" /tmp/work ","source":" ` + src + ` "}`,
				),
				BoundSession:    mo.Some("sf-99"),
				BoundSessionErr: nil,
				ManagedByHooks:  true,
			}, &out)

			// Assert Claude SessionStart hookSpecificOutput reply is written with trailing newline.
			require.NoError(t, err)
			require.True(t, strings.HasSuffix(out.String(), "\n"))
			var decoded sessionStartReply
			require.NoError(t, json.Unmarshal(out.Bytes(), &decoded))
			require.Equal(t, "SessionStart", decoded.HookSpecificOutput.HookEventName)
			require.Equal(t, "<subfleet>ok</subfleet>", decoded.HookSpecificOutput.AdditionalContext)
		}
	})

	t.Run("compact and resume invoke Restore with FallbackToSessionStart", func(t *testing.T) {
		t.Parallel()

		for _, src := range []string{"compact", "resume"} {
			// Arrange mock Runner expecting Restore.
			ctrl := gomock.NewController(t)
			runner := NewMockRunner(ctrl)
			runner.EXPECT().Restore(gomock.Any(), hook.RestoreInput{
				RetainsInstructions:    false,
				IncludeInstructions:    false,
				ConversationID:         "claude-sess-2",
				CWD:                    "/tmp/work",
				BoundSession:           mo.None[string](),
				ManagedByHooks:         false,
				RequireCheckpoint:      false,
				CheckpointSource:       "",
				FallbackToSessionStart: true,
			}).Return("<subfleet_restored/>", nil)

			svc := hook.New(runner, New())
			var out bytes.Buffer

			// Act: invoke session-start hook for compact/resume.
			err := svc.RunHook(t.Context(), client.Claude, client.EventSessionStart, hook.Env{
				Stdin: strings.NewReader(
					`{"session_id":"claude-sess-2","cwd":"/tmp/work","source":"` + src + `"}`,
				),
				BoundSession:    mo.None[string](),
				BoundSessionErr: nil,
				ManagedByHooks:  false,
			}, &out)

			// Assert Restore reply is emitted.
			require.NoError(t, err)
			var decoded sessionStartReply
			require.NoError(t, json.Unmarshal(out.Bytes(), &decoded))
			require.Equal(t, "SessionStart", decoded.HookSpecificOutput.HookEventName)
			require.Equal(t, "<subfleet_restored/>", decoded.HookSpecificOutput.AdditionalContext)
		}
	})

	t.Run("empty runner message, empty session_id, and unknown source emit empty hook reply", func(t *testing.T) {
		t.Parallel()

		// Arrange mock Runner returning empty message for startup.
		ctrl := gomock.NewController(t)
		runner := NewMockRunner(ctrl)
		runner.EXPECT().SessionStart(gomock.Any(), gomock.Any()).Return("", nil)

		svc := hook.New(runner, New())
		var out bytes.Buffer

		// Act & Assert empty runner message emits "{}\n".
		require.NoError(t, svc.RunHook(t.Context(), client.Claude, client.EventSessionStart, hook.Env{
			Stdin:           strings.NewReader(`{"session_id":"claude-empty","cwd":"/tmp","source":"startup"}`),
			BoundSession:    mo.None[string](),
			BoundSessionErr: nil,
			ManagedByHooks:  true,
		}, &out))
		require.Equal(t, hook.EmptyHookReply, out.String())

		// Act & Assert empty session_id and unknown source never invoke runner and emit "{}\n".
		for _, payload := range []string{
			`{"session_id":"  ","cwd":"/tmp","source":"startup"}`,
			`{"session_id":"claude-1","cwd":"/tmp","source":"other"}`,
		} {
			out.Reset()
			require.NoError(t, svc.RunHook(t.Context(), client.Claude, client.EventSessionStart, hook.Env{
				Stdin:           strings.NewReader(payload),
				BoundSession:    mo.None[string](),
				BoundSessionErr: nil,
				ManagedByHooks:  true,
			}, &out))
			require.Equal(t, hook.EmptyHookReply, out.String())
		}
	})
}

// TestPostToolDispatchAndAgentIDFiltering verifies token capture, init-only response scanning, and agent_id filtering.
func TestPostToolDispatchAndAgentIDFiltering(t *testing.T) {
	t.Parallel()

	// Arrange PostToolUse scenarios covering init responses, other subfleet tools, non-subfleet tools, and agent_id.
	cases := []struct {
		name        string
		payload     string
		wantRecord  bool
		wantSession string
		wantToken   string
	}{
		{
			name: "records token from mcp__subfleet__init content array tool_response",
			payload: `{"session_id":"sess-1","tool_name":"mcp__subfleet__init","tool_input":{},` +
				`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_init_arr\"}"}]}}`,
			wantRecord:  true,
			wantSession: "sess-1",
			wantToken:   "sfo_init_arr",
		},
		{
			name: "records token from mcp__subfleet__init JSON string tool_response",
			payload: `{"session_id":"sess-1","tool_name":"mcp__subfleet__init","tool_input":{},` +
				`"tool_response":"{\"orchestrator_token\":\"sfo_init_str\"}"}`,
			wantRecord:  true,
			wantSession: "sess-1",
			wantToken:   "sfo_init_str",
		},
		{
			name: "records token from mcp__subfleet__init direct object tool_response",
			payload: `{"session_id":"sess-1","tool_name":"mcp__subfleet__init","tool_input":{},` +
				`"tool_response":{"orchestrator_token":"sfo_init_obj"}}`,
			wantRecord:  true,
			wantSession: "sess-1",
			wantToken:   "sfo_init_obj",
		},
		{
			name: "records token from other subfleet tool_input",
			payload: `{"session_id":"sess-1","tool_name":"mcp__subfleet__subagent_status",` +
				`"tool_input":{"orchestrator_token":"sfo_from_input"},` +
				`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_ignored\"}"}]}}`,
			wantRecord:  true,
			wantSession: "sess-1",
			wantToken:   "sfo_from_input",
		},
		{
			name: "ignores tool_response for non-init subfleet tools",
			payload: `{"session_id":"sess-1","tool_name":"mcp__subfleet__workflow_transition",` +
				`"tool_input":{"run_id":"run-1","revision":1,"to":"done","basis":"done"},` +
				`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_leaked\"}"}]}}`,
			wantRecord:  false,
			wantSession: "",
			wantToken:   "",
		},
		{
			name: "ignores non-subfleet MCP tools",
			payload: `{"session_id":"sess-1","tool_name":"mcp__asteria__find_symbol",` +
				`"tool_input":{"orchestrator_token":"sfo_other"},` +
				`"tool_response":{"orchestrator_token":"sfo_other_resp"}}`,
			wantRecord:  false,
			wantSession: "",
			wantToken:   "",
		},
		{
			name: "ignores built-in tools",
			payload: `{"session_id":"sess-1","tool_name":"Bash",` +
				`"tool_input":{"command":"echo hi"},` +
				`"tool_response":"{\"orchestrator_token\":\"sfo_bash\"}"}`,
			wantRecord:  false,
			wantSession: "",
			wantToken:   "",
		},
		{
			name: "ignores events from Claude Code built-in subagents with non-empty agent_id",
			payload: `{"session_id":"sess-1","agent_id":"subagent-123","tool_name":"mcp__subfleet__init",` +
				`"tool_input":{"orchestrator_token":"sfo_subagent"},` +
				`"tool_response":{"orchestrator_token":"sfo_subagent_resp"}}`,
			wantRecord:  false,
			wantSession: "",
			wantToken:   "",
		},
		{
			name: "allows whitespace-only agent_id as main session",
			payload: `{"session_id":" sess-1 ","agent_id":"   ","tool_name":"mcp__subfleet__subagent_status",` +
				`"tool_input":{"orchestrator_token":"sfo_main"},"tool_response":{}}`,
			wantRecord:  true,
			wantSession: "sess-1",
			wantToken:   "sfo_main",
		},
		{
			name: "ignores blank session_id",
			payload: `{"session_id":"  ","tool_name":"mcp__subfleet__init",` +
				`"tool_input":{"orchestrator_token":"sfo_blank_sess"},"tool_response":{}}`,
			wantRecord:  false,
			wantSession: "",
			wantToken:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange mock Runner with expected RecordToken call (if any).
			ctrl := gomock.NewController(t)
			runner := NewMockRunner(ctrl)
			if tc.wantRecord {
				runner.EXPECT().RecordToken(tc.wantSession, tc.wantToken).Return(nil)
			}

			svc := hook.New(runner, New())
			var out bytes.Buffer

			// Act: run post-tool hook through Service.
			err := svc.RunHook(t.Context(), client.Claude, client.EventPostTool, hook.Env{
				Stdin:           strings.NewReader(tc.payload),
				BoundSession:    mo.None[string](),
				BoundSessionErr: nil,
				ManagedByHooks:  true,
			}, &out)

			// Assert post-tool always replies with "{}\n".
			require.NoError(t, err)
			require.Equal(t, hook.EmptyHookReply, out.String())
		})
	}
}

// TestExtractPostToolPayloads verifies payload selection for init vs non-init Subfleet tools.
func TestExtractPostToolPayloads(t *testing.T) {
	t.Parallel()

	// Arrange init and non-init Subfleet postToolInput values.
	initInput := postToolInput{
		SessionID:    "sess-1",
		AgentID:      "",
		ToolName:     "mcp__subfleet__init",
		ToolInput:    jsontext.Value(`{}`),
		ToolResponse: jsontext.Value(`{"orchestrator_token":"sfo_init"}`),
	}
	otherInput := postToolInput{
		SessionID:    "sess-1",
		AgentID:      "",
		ToolName:     "mcp__subfleet__subagent_list",
		ToolInput:    jsontext.Value(`{}`),
		ToolResponse: jsontext.Value(`{"orchestrator_token":"sfo_ignored"}`),
	}

	// Act & Assert init extracts from both input and response while other tools scan input only.
	require.Equal(t, "sfo_init", hook.ExtractOrchestratorToken(extractPostToolPayloads(initInput)...))
	require.Empty(t, hook.ExtractOrchestratorToken(extractPostToolPayloads(otherInput)...))
}
