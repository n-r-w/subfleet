//go:build !integration

package pi

//go:generate go tool mockgen -destination=runner_mock_test.go -package=pi -build_constraint=!integration github.com/n-r-w/subfleet/internal/controller/hook Runner

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/hook"
	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
)

// TestAdapterMetadataAndFailOpenGuards verifies naming, unknown events, malformed JSON, empty stdin, and nil runner.
func TestAdapterMetadataAndFailOpenGuards(t *testing.T) {
	t.Parallel()

	// Arrange Pi adapter and hook service.
	adapter := New()
	svc := hook.New(nil, adapter)

	// Assert adapter exposes the expected CLI client name.
	require.Equal(t, domainclient.Pi, adapter.Name())
	require.Equal(t, "pi", domainclient.Pi)

	// Act & Assert unsupported event returns nil, nil directly and emits "{}\n" through Service.
	reply, err := adapter.Hook(t.Context(), "unknown-event", nil, hook.Env{})
	require.NoError(t, err)
	require.Empty(t, reply)

	var out bytes.Buffer
	require.NoError(t, svc.RunHook(t.Context(), domainclient.Pi, "unknown-event", hook.Env{}, &out))
	require.Equal(t, hook.EmptyHookReply, out.String())

	// Act & Assert malformed JSON returns an error directly and fails open with "{}\n" through Service.
	for _, event := range []string{
		domainclient.EventSessionStart,
		domainclient.EventCompact,
		domainclient.EventPostTool,
	} {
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
		require.NoError(t, svc.RunHook(t.Context(), domainclient.Pi, event, env, &out))
		require.Equal(t, hook.EmptyHookReply, out.String())
	}

	// Act & Assert empty stdin, nil runner, reload, and unknown/empty reasons return empty reply without error.
	noOpCases := []struct {
		event   string
		payload string
	}{
		{event: domainclient.EventSessionStart, payload: ""},
		{event: domainclient.EventSessionStart, payload: `{"session_id":"sess-1","cwd":"/tmp","reason":""}`},
		{event: domainclient.EventSessionStart, payload: `{"session_id":"sess-1","cwd":"/tmp","reason":"reload"}`},
		{event: domainclient.EventSessionStart, payload: `{"session_id":"sess-1","cwd":"/tmp","reason":"unknown"}`},
		{event: domainclient.EventSessionStart, payload: `{"session_id":"sess-1","cwd":"/tmp","reason":"startup"}`},
		{event: domainclient.EventCompact, payload: ""},
		{event: domainclient.EventCompact, payload: `{"session_id":"sess-1","cwd":"/tmp"}`},
		{event: domainclient.EventPostTool, payload: ""},
		{
			event: domainclient.EventPostTool,
			payload: `{"session_id":"sess-1","tool_name":"mcp__subfleet__init",` +
				`"tool_input":{"orchestrator_token":"sfo_1"}}`,
		},
	}
	for _, tc := range noOpCases {
		got, hookErr := adapter.Hook(t.Context(), tc.event, nil, hook.Env{
			Stdin:           strings.NewReader(tc.payload),
			BoundSession:    mo.None[string](),
			BoundSessionErr: nil,
			ManagedByHooks:  true,
		})
		require.NoError(t, hookErr)
		require.Empty(t, got)
	}
}

// TestSessionStartDispatch verifies reason routing for startup, new, fork, resume, reload, and unknown reasons.
func TestSessionStartDispatch(t *testing.T) {
	t.Parallel()

	adapter := New()

	// Act & Assert startup, new, and fork dispatch to runner.SessionStart and encode {"content":"..."}.
	for _, reason := range []string{"startup", "new", "fork"} {
		t.Run("reason_"+reason, func(t *testing.T) {
			t.Parallel()

			// Arrange mock runner expecting SessionStart with bound session and managed flag preserved.
			ctrl := gomock.NewController(t)
			runner := NewMockRunner(ctrl)
			runner.EXPECT().SessionStart(gomock.Any(), hook.SessionStartInput{
				InheritsInstructions: false,
				IncludeInstructions:  false,
				ConversationID:       "pi-sess-1",
				CWD:                  "/workspace",
				BoundSession:         mo.Some("sf-bound-1"),
				ManagedByHooks:       true,
				CheckpointSource:     "",
			}).Return("<subfleet>hello</subfleet>", nil)

			// Act: invoke session-start hook.
			raw, err := adapter.Hook(t.Context(), domainclient.EventSessionStart, runner, hook.Env{
				Stdin: strings.NewReader(
					`{"session_id":"pi-sess-1","cwd":"/workspace","reason":"` + reason + `"}`,
				),
				BoundSession:    mo.Some("sf-bound-1"),
				BoundSessionErr: nil,
				ManagedByHooks:  true,
			})

			// Assert encoded {"content":"..."} response.
			require.NoError(t, err)
			var decoded struct {
				Content string `json:"content"`
			}
			require.NoError(t, json.Unmarshal(raw, &decoded))
			require.Equal(t, "<subfleet>hello</subfleet>", decoded.Content)
		})
	}

	t.Run("reason_resume_dispatches_restore", func(t *testing.T) {
		t.Parallel()

		// Arrange mock runner expecting Restore with FallbackToSessionStart=true.
		ctrl := gomock.NewController(t)
		runner := NewMockRunner(ctrl)
		runner.EXPECT().Restore(gomock.Any(), hook.RestoreInput{
			RetainsInstructions:    false,
			IncludeInstructions:    false,
			ConversationID:         "pi-sess-2",
			CWD:                    "/workspace",
			BoundSession:           mo.None[string](),
			ManagedByHooks:         true,
			RequireCheckpoint:      false,
			CheckpointSource:       "",
			FallbackToSessionStart: true,
		}).Return("<subfleet_restored/>", nil)

		// Act: invoke session-start hook with reason=resume.
		raw, err := adapter.Hook(t.Context(), domainclient.EventSessionStart, runner, hook.Env{
			Stdin:           strings.NewReader(`{"session_id":"pi-sess-2","cwd":"/workspace","reason":"resume"}`),
			BoundSession:    mo.None[string](),
			BoundSessionErr: nil,
			ManagedByHooks:  true,
		})

		// Assert encoded {"content":"..."} response.
		require.NoError(t, err)
		var decoded struct {
			Content string `json:"content"`
		}
		require.NoError(t, json.Unmarshal(raw, &decoded))
		require.Equal(t, "<subfleet_restored/>", decoded.Content)
	})

	t.Run("reload_empty_and_unknown_reasons_do_not_call_runner", func(t *testing.T) {
		t.Parallel()

		// Arrange strict mock runner expecting zero calls.
		ctrl := gomock.NewController(t)
		runner := NewMockRunner(ctrl)

		for _, reason := range []string{"reload", "", "unexpected"} {
			// Act: invoke session-start hook with non-dispatching reason.
			raw, err := adapter.Hook(t.Context(), domainclient.EventSessionStart, runner, hook.Env{
				Stdin: strings.NewReader(
					`{"session_id":"pi-sess-3","cwd":"/workspace","reason":"` + reason + `"}`,
				),
				BoundSession:    mo.None[string](),
				BoundSessionErr: nil,
				ManagedByHooks:  true,
			})

			// Assert no-op empty reply.
			require.NoError(t, err)
			require.Empty(t, raw)
		}
	})

	t.Run("runner_error_and_empty_reply", func(t *testing.T) {
		t.Parallel()

		// Arrange mock runner returning an error and then empty string.
		ctrl := gomock.NewController(t)
		runner := NewMockRunner(ctrl)
		runner.EXPECT().SessionStart(gomock.Any(), gomock.Any()).Return("", errors.New("daemon down"))
		runner.EXPECT().SessionStart(gomock.Any(), gomock.Any()).Return("", nil)

		// Act & Assert error is propagated to Service for fail-open handling.
		_, err := adapter.Hook(t.Context(), domainclient.EventSessionStart, runner, hook.Env{
			Stdin:           strings.NewReader(`{"session_id":"pi-sess-4","cwd":"/workspace","reason":"startup"}`),
			BoundSession:    mo.None[string](),
			BoundSessionErr: nil,
			ManagedByHooks:  true,
		})
		require.Error(t, err)

		// Act & Assert empty message produces nil reply without error.
		raw, err := adapter.Hook(t.Context(), domainclient.EventSessionStart, runner, hook.Env{
			Stdin:           strings.NewReader(`{"session_id":"pi-sess-4","cwd":"/workspace","reason":"startup"}`),
			BoundSession:    mo.None[string](),
			BoundSessionErr: nil,
			ManagedByHooks:  true,
		})
		require.NoError(t, err)
		require.Empty(t, raw)
	})
}

// TestCompactDispatch verifies compact event routes to Restore with FallbackToSessionStart=true.
func TestCompactDispatch(t *testing.T) {
	t.Parallel()

	// Arrange mock runner expecting Restore for compact event.
	ctrl := gomock.NewController(t)
	runner := NewMockRunner(ctrl)
	runner.EXPECT().Restore(gomock.Any(), hook.RestoreInput{
		RetainsInstructions:    false,
		IncludeInstructions:    false,
		ConversationID:         "pi-compact-1",
		CWD:                    "/workspace",
		BoundSession:           mo.Some("sf-bound-2"),
		ManagedByHooks:         false,
		RequireCheckpoint:      false,
		CheckpointSource:       "",
		FallbackToSessionStart: true,
	}).Return("<subfleet_restored>ok</subfleet_restored>", nil)

	// Act: invoke compact hook.
	adapter := New()
	raw, err := adapter.Hook(t.Context(), domainclient.EventCompact, runner, hook.Env{
		Stdin:           strings.NewReader(`{"session_id":"pi-compact-1","cwd":"/workspace"}`),
		BoundSession:    mo.Some("sf-bound-2"),
		BoundSessionErr: nil,
		ManagedByHooks:  false,
	})

	// Assert encoded {"content":"..."} response.
	require.NoError(t, err)
	var decoded struct {
		Content string `json:"content"`
	}
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, "<subfleet_restored>ok</subfleet_restored>", decoded.Content)
}

// TestPostToolDispatch verifies Subfleet tool matching, input extraction, init-only responses, and session guard.
func TestPostToolDispatch(t *testing.T) {
	t.Parallel()

	adapter := New()

	// Arrange post-tool payloads covering all matching and filtering rules.
	tests := []struct {
		name      string
		payload   string
		wantToken string
		wantSess  string
	}{
		{
			name: "extracts token from subfleet tool_input",
			payload: `{"session_id":"sess-1","tool_name":"mcp__subfleet__subagent_status",` +
				`"tool_input":{"orchestrator_token":"sfo_from_input"},` +
				`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_ignored\"}"}]}}`,
			wantToken: "sfo_from_input",
			wantSess:  "sess-1",
		},
		{
			name: "extracts token from mcp__subfleet__init tool_response",
			payload: `{"session_id":"sess-2","tool_name":"mcp__subfleet__init","tool_input":{},` +
				`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\": \"sfo_init_123\"}"}]}}`,
			wantToken: "sfo_init_123",
			wantSess:  "sess-2",
		},
		{
			name: "ignores tool_response for non-init subfleet tools",
			payload: `{"session_id":"sess-3","tool_name":"mcp__subfleet__workflow_transition",` +
				`"tool_input":{"run_id":"run-1","revision":1,"to":"done","basis":"done"},` +
				`"tool_response":{"content":[{"type":"text","text":"{\"orchestrator_token\":\"sfo_leaked\"}"}]}}`,
			wantToken: "",
			wantSess:  "",
		},
		{
			name: "ignores non-subfleet mcp tools",
			payload: `{"session_id":"sess-4","tool_name":"mcp__asteria__find_symbol",` +
				`"tool_input":{"orchestrator_token":"sfo_other"},` +
				`"tool_response":{"orchestrator_token":"sfo_other_resp"}}`,
			wantToken: "",
			wantSess:  "",
		},
		{
			name: "ignores built-in tools",
			payload: `{"session_id":"sess-5","tool_name":"bash",` +
				`"tool_input":{"command":"echo hi"},` +
				`"tool_response":"{\"orchestrator_token\":\"sfo_bash\"}"}`,
			wantToken: "",
			wantSess:  "",
		},
		{
			name: "ignores missing session_id",
			payload: `{"session_id":"","tool_name":"mcp__subfleet__init","tool_input":{},` +
				`"tool_response":{"orchestrator_token":"sfo_no_sess"}}`,
			wantToken: "",
			wantSess:  "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange mock runner expecting RecordToken only when a token should be recorded.
			ctrl := gomock.NewController(t)
			runner := NewMockRunner(ctrl)
			if tc.wantToken != "" {
				runner.EXPECT().RecordToken(tc.wantSess, tc.wantToken).Return(nil)
			}

			// Act: invoke post-tool hook.
			raw, err := adapter.Hook(t.Context(), domainclient.EventPostTool, runner, hook.Env{
				Stdin:           strings.NewReader(tc.payload),
				BoundSession:    mo.None[string](),
				BoundSessionErr: nil,
				ManagedByHooks:  true,
			})

			// Assert post-tool always returns nil, nil.
			require.NoError(t, err)
			require.Empty(t, raw)
		})
	}
}
