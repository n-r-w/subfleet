//go:build !integration

package codex

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	"github.com/n-r-w/subfleet/internal/domain/client"
)

// TestAdapterMetadataAndFailOpenGuards verifies client naming, event dispatch, and fail-open input guards.
func TestAdapterMetadataAndFailOpenGuards(t *testing.T) {
	t.Parallel()

	// Arrange Codex adapter and hook service.
	adapter := New()
	svc := hook.New(nil, adapter)

	// Assert adapter exposes the expected CLI client name.
	require.Equal(t, client.Codex, adapter.Name())
	require.Equal(t, "codex", client.Codex)

	// Act & Assert unsupported event returns an error directly and fails open through Service.
	_, err := adapter.Hook(t.Context(), "unknown-event", nil, hook.Env{})
	require.Error(t, err)

	var out bytes.Buffer
	require.NoError(t, svc.RunHook(t.Context(), client.Codex, "unknown-event", hook.Env{}, &out))
	require.Equal(t, hook.EmptyHookReply, out.String())

	// Act & Assert malformed JSON fails open on session-start, post-tool, and pre-tool.
	for _, event := range []string{client.EventSessionStart, client.EventPostTool, client.EventPreTool} {
		out.Reset()
		env := hook.Env{
			Stdin:           strings.NewReader(`{not-json`),
			BoundSession:    mo.Some("sf-1"),
			BoundSessionErr: nil,
			ManagedByHooks:  true,
		}
		_, hookErr := adapter.Hook(t.Context(), event, nil, env)
		require.Error(t, hookErr)

		env.Stdin = strings.NewReader(`{not-json`)
		require.NoError(t, svc.RunHook(t.Context(), client.Codex, event, env, &out))
		require.Equal(t, hook.EmptyHookReply, out.String())
	}

	// Act & Assert session-start with empty stdin, unknown source, or nil runner returns empty reply without error.
	noOpPayloads := []string{
		"",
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

// TestExtractPostToolToken verifies Subfleet tool matching, input extraction, and init-only response scanning.
func TestExtractPostToolToken(t *testing.T) {
	t.Parallel()

	// Arrange PostToolUse payloads matching live Codex CLI shapes and non-Subfleet tools.
	tests := []struct {
		name  string
		input postToolInput
		want  string
	}{
		{
			name: "extracts token from subfleet tool_input",
			input: postToolInput{
				SessionID: "sess-1",
				ToolName:  "mcp__subfleet__subagent_status",
				ToolInput: jsontext.Value(`{"orchestrator_token":"sfo_from_input"}`),
				ToolResponse: jsontext.Value(
					`{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_ignored\"}"}]}`,
				),
			},
			want: "sfo_from_input",
		},
		{
			name: "extracts token from mcp__subfleet__init CallToolResult tool_response",
			input: postToolInput{
				SessionID: "sess-1",
				ToolName:  "mcp__subfleet__init",
				ToolInput: jsontext.Value(`{}`),
				ToolResponse: jsontext.Value(
					`{"content":[{"type":"text","text":"{\"orchestrator_token\": \"sfo_init_123\", \"saw_env\": \"sess\"}"}]}`,
				),
			},
			want: "sfo_init_123",
		},
		{
			name: "ignores tool_response for non-init subfleet tools",
			input: postToolInput{
				SessionID: "sess-1",
				ToolName:  "mcp__subfleet__workflow_transition",
				ToolInput: jsontext.Value(`{"run_id":"run-1","revision":1,"to":"done","basis":"done"}`),
				ToolResponse: jsontext.Value(
					`{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_leaked_response\"}"}]}`,
				),
			},
			want: "",
		},
		{
			name: "ignores non-subfleet mcp tools",
			input: postToolInput{
				SessionID:    "sess-1",
				ToolName:     "mcp__asteria__find_symbol",
				ToolInput:    jsontext.Value(`{"orchestrator_token":"sfo_other_mcp"}`),
				ToolResponse: jsontext.Value(`{"orchestrator_token":"sfo_other_resp"}`),
			},
			want: "",
		},
		{
			name: "ignores built-in tools",
			input: postToolInput{
				SessionID:    "sess-1",
				ToolName:     "Bash",
				ToolInput:    jsontext.Value(`{"command":"echo hi"}`),
				ToolResponse: jsontext.Value(`"{\"orchestrator_token\":\"sfo_bash\"}"`),
			},
			want: "",
		},
	}

	// Act & Assert each payload resolves to the expected token.
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, hook.ExtractOrchestratorToken(extractPostToolPayloads(tc.input)...))
		})
	}
}

// TestMarshalSessionStartReply verifies Codex's SessionStart JSON response envelope format.
func TestMarshalSessionStartReply(t *testing.T) {
	t.Parallel()

	// Act: encode additional context in Codex's hookSpecificOutput envelope.
	raw, err := marshalSessionStartReply("<subfleet><orchestrator_token>sfo_abc</orchestrator_token></subfleet>")
	require.NoError(t, err)

	// Assert decoded JSON structure matches Codex's session-start.command.output schema.
	var decoded struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, "SessionStart", decoded.HookSpecificOutput.HookEventName)
	require.Equal(
		t,
		"<subfleet><orchestrator_token>sfo_abc</orchestrator_token></subfleet>",
		decoded.HookSpecificOutput.AdditionalContext,
	)
}

// TestHandlePreTool verifies PreToolUse denies async user-messaging tools only in bound delegated sessions.
func TestHandlePreTool(t *testing.T) {
	t.Parallel()

	adapter := New()

	// Arrange delegated, top-level, and non-blocked PreToolUse invocations.
	tests := []struct {
		name       string
		payload    string
		bound      mo.Option[string]
		expectDeny bool
	}{
		{
			name:       "denies send_message_to_user_async in delegated session",
			payload:    `{"session_id":"sess-1","tool_name":"send_message_to_user_async","tool_input":{"message":"hi"}}`,
			bound:      mo.Some("sf-42"),
			expectDeny: true,
		},
		{
			name:       "denies request_user_input_async in delegated session",
			payload:    `{"session_id":"sess-1","tool_name":"request_user_input_async","tool_input":{"prompt":"ok?"}}`,
			bound:      mo.Some("sf-42"),
			expectDeny: true,
		},
		{
			name:       "allows send_message_to_user_async in top-level session",
			payload:    `{"session_id":"sess-1","tool_name":"send_message_to_user_async","tool_input":{"message":"hi"}}`,
			bound:      mo.None[string](),
			expectDeny: false,
		},
		{
			name:       "allows request_user_input_async in top-level session",
			payload:    `{"session_id":"sess-1","tool_name":"request_user_input_async","tool_input":{"prompt":"ok?"}}`,
			bound:      mo.None[string](),
			expectDeny: false,
		},
		{
			name:       "allows other tools in delegated session",
			payload:    `{"session_id":"sess-1","tool_name":"exec_command","tool_input":{"cmd":"ls"}}`,
			bound:      mo.Some("sf-42"),
			expectDeny: false,
		},
		{
			name:       "allows whitespace-only bound session",
			payload:    `{"session_id":"sess-1","tool_name":"send_message_to_user_async"}`,
			bound:      mo.Some("   "),
			expectDeny: false,
		},
		{
			name:       "allows empty stdin in delegated session",
			payload:    "",
			bound:      mo.Some("sf-42"),
			expectDeny: false,
		},
	}

	// Act & Assert each invocation returns either a PreToolUse deny envelope or an empty allow reply.
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			reply, err := adapter.Hook(t.Context(), client.EventPreTool, nil, hook.Env{
				Stdin:           strings.NewReader(tc.payload),
				BoundSession:    tc.bound,
				BoundSessionErr: nil,
				ManagedByHooks:  false,
			})
			require.NoError(t, err)

			if !tc.expectDeny {
				require.Empty(t, reply)
				return
			}

			var decoded struct {
				HookSpecificOutput struct {
					HookEventName            string `json:"hookEventName"`
					PermissionDecision       string `json:"permissionDecision"`
					PermissionDecisionReason string `json:"permissionDecisionReason"`
				} `json:"hookSpecificOutput"`
			}
			require.NoError(t, json.Unmarshal(reply, &decoded))
			require.Equal(t, hookEventPreToolUse, decoded.HookSpecificOutput.HookEventName)
			require.Equal(t, permissionDecisionDeny, decoded.HookSpecificOutput.PermissionDecision)
			require.NotEmpty(t, decoded.HookSpecificOutput.PermissionDecisionReason)
		})
	}
}
