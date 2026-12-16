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
	infracodex "github.com/n-r-w/subfleet/internal/infra/codex"
)

// TestAdapterMetadataAndFailOpenGuards verifies client naming, event dispatch, and fail-open input guards.
func TestAdapterMetadataAndFailOpenGuards(t *testing.T) {
	t.Parallel()

	// Arrange Codex adapter and hook service.
	adapter := New()
	svc := hook.New(nil, adapter)

	// Assert adapter exposes the expected CLI client name.
	require.Equal(t, infracodex.ClientName, adapter.Name())
	require.Equal(t, "codex", infracodex.ClientName)

	// Act & Assert unsupported event returns an error directly and fails open through Service.
	_, err := adapter.Hook(t.Context(), "unknown-event", nil, hook.Env{})
	require.Error(t, err)

	var out bytes.Buffer
	require.NoError(t, svc.RunHook(t.Context(), infracodex.ClientName, "unknown-event", hook.Env{}, &out))
	require.Equal(t, hook.EmptyHookReply, out.String())

	// Act & Assert malformed JSON fails open on both session-start and post-tool.
	for _, event := range []string{infracodex.EventSessionStart, infracodex.EventPostTool} {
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
		require.NoError(t, svc.RunHook(t.Context(), infracodex.ClientName, event, env, &out))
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
		reply, hookErr := adapter.Hook(t.Context(), infracodex.EventSessionStart, nil, hook.Env{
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
