//go:build !integration

package handshake_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
)

// TestInitializeVersionCheck verifies protocolVersion == 1, clientInfo version propagation, and mismatch rejection.
func TestInitializeVersionCheck(t *testing.T) {
	t.Parallel()

	// Arrange a peer returning protocolVersion 1 with resume and standard systemPrompt capabilities.
	const appVersion = "dev-1a2b3c4"
	var initPayload string
	caps, err := handshake.Initialize(
		t.Context(),
		func(_ context.Context, method string, params any) (jsontext.Value, error) {
			require.Equal(t, framing.MethodInitialize, method)
			raw, marshalErr := json.Marshal(params)
			require.NoError(t, marshalErr)
			initPayload = string(raw)
			return jsontext.Value(
				`{"protocolVersion":1,"agentCapabilities":{"loadSession":true,` +
					`"sessionCapabilities":{"resume":{},"systemPrompt":{}}}}`,
			), nil
		},
		appVersion,
		handshake.HeadlessCapabilities(),
	)

	// Assert clientInfo reports the application version and negotiated capabilities are populated.
	require.NoError(t, err)
	require.Contains(t, initPayload, `"clientInfo":{"name":"subfleet","version":"`+appVersion+`"}`)
	require.True(t, caps.LoadSession)
	require.True(t, caps.SupportsResume)
	require.True(t, caps.NativeSystemPrompt)

	// Act against a peer returning incompatible protocolVersion 2.
	_, err = handshake.Initialize(t.Context(), func(_ context.Context, _ string, _ any) (jsontext.Value, error) {
		return jsontext.Value(`{"protocolVersion":2,"agentCapabilities":{}}`), nil
	}, appVersion, handshake.HeadlessCapabilities())

	// Assert incompatible protocolVersion is rejected.
	require.Error(t, err)
	require.Contains(t, err.Error(), "protocolVersion 2")
}

// TestResumeSessionFallbackAndSuppression verifies session/resume fallback to session/load with replay suppression.
func TestResumeSessionFallbackAndSuppression(t *testing.T) {
	t.Parallel()

	// Arrange a peer that returns -32601 for session/resume and succeeds on session/load.
	code := framing.MethodNotFoundCode
	var suppressedStates []bool
	var methods []string
	call := func(_ context.Context, method string, _ any) (jsontext.Value, error) {
		methods = append(methods, method)
		if method == framing.MethodSessionResume {
			return nil, framing.RPCError{
				Code:    &code,
				Message: "method not found",
				Data:    nil,
			}
		}
		return jsontext.Value(`{"sessionId":"saved-1","configOptions":[{"id":"m","category":"model"}]}`), nil
	}

	// Act by resuming with preferResume=true, LoadSession=true, and standard systemPrompt append.
	var lastParams string
	wrappedCall := func(ctx context.Context, method string, params any) (jsontext.Value, error) {
		raw, marshalErr := json.Marshal(params)
		require.NoError(t, marshalErr)
		lastParams = string(raw)
		return call(ctx, method, params)
	}
	res, err := handshake.ResumeSession(
		t.Context(),
		wrappedCall,
		"saved-1",
		"/tmp",
		handshake.NewSystemPromptAppend("standing rules"),
		nil,
		handshake.AgentCapabilities{
			Images:             false,
			LoadSession:        true,
			SupportsResume:     false,
			NativeSystemPrompt: true,
			Meta:               nil,
		},
		true,
		func(v bool) { suppressedStates = append(suppressedStates, v) },
	)

	// Assert fallback to session/load succeeded, systemPrompt used ACP v1 mode/content shape, and replay toggled.
	require.NoError(t, err)
	require.Equal(t, "saved-1", res.SessionID)
	require.True(t, res.HasConfigOptions)
	require.Contains(
		t,
		lastParams,
		`"systemPrompt":{"mode":"append","content":[{"type":"text","text":"standing rules"}]}`,
	)
	require.Equal(t, []string{framing.MethodSessionResume, framing.MethodSessionLoad}, methods)
	require.Equal(t, []bool{true, false}, suppressedStates)
}

// TestResumeSessionMismatchAndUnsupported verifies sessionId mismatch and unsupported resume errors.
func TestResumeSessionMismatchAndUnsupported(t *testing.T) {
	t.Parallel()

	// Arrange a peer returning a mismatched sessionId.
	_, err := handshake.ResumeSession(
		t.Context(),
		func(_ context.Context, _ string, _ any) (jsontext.Value, error) {
			return jsontext.Value(`{"sessionId":"other"}`), nil
		},
		"saved-1",
		"/tmp",
		nil,
		nil,
		handshake.AgentCapabilities{
			Images:             false,
			LoadSession:        false,
			SupportsResume:     true,
			NativeSystemPrompt: false,
			Meta:               nil,
		},
		false,
		nil,
	)

	// Assert mismatch is rejected.
	require.Error(t, err)
	require.Contains(t, err.Error(), "expected \"saved-1\"")

	// Act when neither resume nor load is advertised.
	_, err = handshake.ResumeSession(
		t.Context(),
		nil,
		"saved-1",
		"/tmp",
		nil,
		nil,
		handshake.AgentCapabilities{},
		false,
		nil,
	)

	// Assert clear error is returned.
	require.Error(t, err)
	require.Contains(t, err.Error(), "neither session/resume nor session/load")
}

// TestApplyOptionsCategoryFirstAndLegacyFallback verifies category-first configOptions and legacy RPC fallback.
func TestApplyOptionsCategoryFirstAndLegacyFallback(t *testing.T) {
	t.Parallel()

	// Arrange category-first configOptions with non-default IDs.
	type recordedCall struct {
		method string
		params string
	}
	var calls []recordedCall
	record := func(_ context.Context, method string, params any) (jsontext.Value, error) {
		raw, err := json.Marshal(params)
		require.NoError(t, err)
		calls = append(calls, recordedCall{
			method: method,
			params: string(raw),
		})
		return jsontext.Value(`{}`), nil
	}

	opts := []handshake.ConfigOption{
		{ID: "vendor-model-id", Category: handshake.CategoryModel, Type: "", Options: nil, CurrentValue: ""},
		{ID: "vendor-think-id", Category: handshake.CategoryThoughtLevel, Type: "", Options: nil, CurrentValue: ""},
		{ID: "vendor-mode-id", Category: handshake.CategoryMode, Type: "", Options: nil, CurrentValue: ""},
	}

	// Act with advertised configOptions where setting model renames thought_level and removes mode.
	refreshedRecord := func(_ context.Context, method string, params any) (jsontext.Value, error) {
		raw, err := json.Marshal(params)
		require.NoError(t, err)
		calls = append(calls, recordedCall{
			method: method,
			params: string(raw),
		})
		if strings.Contains(string(raw), `"vendor-model-id"`) {
			return jsontext.Value(
				`{"configOptions":[{"id":"vendor-model-id","category":"model"},` +
					`{"id":"renamed-think-id","category":"thought_level"}]}`,
			), nil
		}
		return jsontext.Value(`{}`), nil
	}
	require.NoError(
		t,
		handshake.ApplyOptions(t.Context(), refreshedRecord, "s1", opts, true, "claude", "high", "plan", nil),
	)

	// Assert refreshed thought_level ID was used and removed mode did not fall back to legacy session/set_mode.
	require.Len(t, calls, 2)
	require.Equal(t, framing.MethodSessionSetConfigOpt, calls[0].method)
	require.Contains(t, calls[0].params, `"configId":"vendor-model-id"`)
	require.Equal(t, framing.MethodSessionSetConfigOpt, calls[1].method)
	require.Contains(t, calls[1].params, `"configId":"renamed-think-id"`)

	// Act with advertised configOptions where setting model returns empty configOptions: [].
	calls = nil
	emptyRefreshRecord := func(_ context.Context, method string, params any) (jsontext.Value, error) {
		raw, err := json.Marshal(params)
		require.NoError(t, err)
		calls = append(calls, recordedCall{
			method: method,
			params: string(raw),
		})
		return jsontext.Value(`{"configOptions":[]}`), nil
	}
	require.NoError(
		t,
		handshake.ApplyOptions(t.Context(), emptyRefreshRecord, "s1", opts, true, "claude", "high", "plan", nil),
	)

	// Assert empty configOptions: [] cleared stale thinking/mode options without legacy fallback.
	require.Len(t, calls, 1)
	require.Equal(t, framing.MethodSessionSetConfigOpt, calls[0].method)
	require.Contains(t, calls[0].params, `"configId":"vendor-model-id"`)

	// Act with custom profile fallback option IDs when category is omitted.
	calls = nil
	customOpts := []handshake.ConfigOption{
		{ID: "custom_think", Category: "", Type: "", Options: nil, CurrentValue: ""},
	}
	require.NoError(t, handshake.ApplyOptions(
		t.Context(),
		record,
		"s1",
		customOpts,
		true,
		"",
		"high",
		"",
		map[string][]string{handshake.CategoryThoughtLevel: {"custom_think"}},
	))

	// Assert custom fallback ID matched when category was absent.
	require.Len(t, calls, 1)
	require.Equal(t, framing.MethodSessionSetConfigOpt, calls[0].method)
	require.Contains(t, calls[0].params, `"configId":"custom_think"`)

	// Act without configOptions to trigger legacy fallback.
	calls = nil
	require.NoError(t, handshake.ApplyOptions(t.Context(), record, "s1", nil, false, "gpt-5", "high", "auto", nil))

	// Assert legacy session/set_model and session/set_mode were used.
	require.Len(t, calls, 2)
	require.Equal(t, framing.MethodSessionSetModel, calls[0].method)
	require.Equal(t, framing.MethodSessionSetMode, calls[1].method)

	// Act when the agent advertises options, but none can select the requested model.
	calls = nil
	err := handshake.ApplyOptions(t.Context(), record, "s1", opts[1:], true, "gpt-5", "", "", nil)

	// Assert the explicit model is not silently ignored.
	require.ErrorContains(t, err, "gpt-5")
	require.Empty(t, calls)
}
