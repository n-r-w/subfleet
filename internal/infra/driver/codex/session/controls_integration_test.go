//go:build integration

package session

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestModelImageSupport verifies that advertised image modality enables images without publishing count ceilings.
func TestModelImageSupport(t *testing.T) {
	t.Parallel()

	// Arrange a small model discovery exchange on the Codex RPC transport.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	frames := make(chan framing.Envelope, 1)
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Error:   nil,
		Result: jsontext.Value(`{"data":[{"model":"vision","inputModalities":["text","image"]},` +
			`{"model":"text-only","inputModalities":["text"]}]}`),
	}
	transport := Transport{
		Process: &proc.Process{
			Input:      w,
			Output:     nil,
			LaunchedAt: time.Time{},
		},
		Frames:              frames,
		ReadScanErr:         nil,
		AnswerRequest:       nil,
		OnLoss:              nil,
		OnUsage:             nil,
		OnRateLimits:        nil,
		usageThread:         "",
		usageEpoch:          0,
		pendingUsage:        nil,
		pendingSessionUsage: nil,
		nextID:              0,
		controls:            sessionControls{},
		toolPolicies:        nil,
	}

	// Act by discovering image support from the native catalog.
	_, limits, err := transport.ListModels(t.Context(), "")
	require.NoError(t, err)

	// Assert vision support is independent of count limits and absent for the text-only model.
	vision := limits["vision"]
	require.True(t, vision.Supported)
	require.True(t, vision.MaxPerMessage.IsNone())
	require.True(t, vision.MaxPerRequest.IsNone())
	require.False(t, limits["text-only"].Supported)
}

// TestWriteFrameBrokenPipeDrainsUsageViaDispatch verifies buffered usage notifications dispatch during EPIPE drain.
func TestWriteFrameBrokenPipeDrainsUsageViaDispatch(t *testing.T) {
	t.Parallel()

	// Arrange a broken command pipe with buffered usage, server-request, and ordinary frames before EOF.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	require.NoError(t, r.Close())
	t.Cleanup(func() { _ = w.Close() })

	frames := make(chan framing.Envelope, 3)
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      nil,
		Method:  usageUpdated,
		Params: jsontext.Value(
			`{"threadId":"thr-epipe","tokenUsage":{"last":{"totalTokens":4200},` +
				`"total":{"totalTokens":9100,"inputTokens":7000,"outputTokens":2100,"cachedInputTokens":3000},` +
				`"modelContextWindow":128000}}`,
		),
		Result: nil,
		Error:  nil,
	}
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("77"),
		Method:  "item/commandExecution/requestApproval",
		Params:  jsontext.Value(`{}`),
		Result:  nil,
		Error:   nil,
	}
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      nil,
		Method:  framing.AgentDelta,
		Params:  jsontext.Value(`{"threadId":"thr-epipe","delta":"final"}`),
		Result:  nil,
		Error:   nil,
	}
	close(frames)

	var emitted []uc.DriverEvent
	var observed []framing.Envelope
	answered := false
	transport := Transport{
		Process: &proc.Process{
			Input:      w,
			Output:     nil,
			LaunchedAt: time.Time{},
		},
		Frames:      frames,
		ReadScanErr: func() error { return io.EOF },
		AnswerRequest: func(string) map[string]any {
			answered = true
			return map[string]any{}
		},
		OnLoss: nil,
		OnUsage: func(_ context.Context, ev uc.DriverEvent) error {
			emitted = append(emitted, ev)
			return nil
		},
		OnRateLimits:        nil,
		usageThread:         "",
		usageEpoch:          0,
		pendingUsage:        nil,
		pendingSessionUsage: nil,
		nextID:              0,
		controls:            sessionControls{},
		toolPolicies:        nil,
	}
	require.NoError(t, transport.BindUsage(t.Context(), "thr-epipe", 15))

	// Act by writing a frame to the broken pipe so writeFrame enters the EPIPE drain loop.
	writeErr := transport.writeFrame(
		t.Context(),
		"turn/interrupt",
		map[string]any{"method": "turn/interrupt"},
		func(f framing.Envelope) error {
			observed = append(observed, f)
			return nil
		},
	)

	// Assert the original EPIPE write error is retained, usage dispatched via OnUsage,
	// server requests were skipped, and ordinary notifications reached observe.
	require.ErrorIs(t, writeErr, syscall.EPIPE)
	require.False(t, answered)
	require.Len(t, observed, 1)
	require.Equal(t, framing.AgentDelta, observed[0].Method)
	require.Len(t, emitted, 2)
	require.Equal(t, uc.ContextUsageUpdated, emitted[0].Kind)
	require.Equal(t, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(4200)),
		LimitTokens: 128000,
	}), emitted[0].ContextUsage)
	require.Equal(t, uc.SessionUsageUpdated, emitted[1].Kind)
	require.Equal(t, mo.Some(execution.SessionUsage{
		TotalTokens:       mo.Some(int64(9100)),
		InputTokens:       mo.Some(int64(7000)),
		OutputTokens:      mo.Some(int64(2100)),
		CachedInputTokens: mo.Some(int64(3000)),
		Cost:              mo.None[execution.SessionCost](),
	}), emitted[1].SessionUsage)
}

// TestListModelsPaginationHiddenImagesAndRepeatedCursor verifies paginated model listing and loop protection.
func TestListModelsPaginationHiddenImagesAndRepeatedCursor(t *testing.T) {
	t.Parallel()

	t.Run("multi-page hidden and thinking-free", func(t *testing.T) {
		t.Parallel()
		// Arrange a two-page model/list exchange including a hidden image model and a thinking-free model.
		r, w, err := os.Pipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		frames := make(chan framing.Envelope, 2)
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Error:   nil,
			Result: jsontext.Value(`{"data":[` +
				`{"model":"gpt-5.4","hidden":false,"inputModalities":["text","image"],` +
				`"supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"high"}]},` +
				`{"model":"hidden-vision","hidden":true,"inputModalities":["text","image"]}` +
				`],"nextCursor":"page-2"}`),
		}
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("2"),
			Method:  "",
			Params:  nil,
			Error:   nil,
			Result: jsontext.Value(`{"data":[` +
				`{"model":"gpt-bare","hidden":false,"inputModalities":["text"],"supportedReasoningEfforts":[]}` +
				`]}`),
		}
		transport := newPipeTransport(w, frames)

		// Act by listing all pages.
		models, images, listErr := transport.ListModels(t.Context(), "openai")
		require.NoError(t, listErr)

		// Assert visible models, ModelOnly flag, and image support (including hidden model).
		require.Equal(t, []chat.Model{
			{Name: "gpt-5.4", Thinking: []string{"low", "high"}, ModelOnly: false},
			{Name: "gpt-bare", Thinking: []string{}, ModelOnly: true},
		}, models)
		require.True(t, images["gpt-5.4"].Supported)
		require.True(t, images["hidden-vision"].Supported)
		require.False(t, images["gpt-bare"].Supported)
	})

	t.Run("repeated cursor aborts loop", func(t *testing.T) {
		t.Parallel()
		// Arrange two pages returning the same pagination cursor.
		r, w, err := os.Pipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		frames := make(chan framing.Envelope, 2)
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Error:   nil,
			Result:  jsontext.Value(`{"data":[{"model":"gpt-5.4"}],"nextCursor":"stuck"}`),
		}
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("2"),
			Method:  "",
			Params:  nil,
			Error:   nil,
			Result:  jsontext.Value(`{"data":[{"model":"gpt-5.4-mini"}],"nextCursor":"stuck"}`),
		}
		close(frames)
		transport := newPipeTransport(w, frames)

		// Act by listing models against the repeating cursor.
		_, _, listErr := transport.ListModels(t.Context(), "")

		// Assert pagination fails explicitly instead of looping forever.
		require.Error(t, listErr)
		require.Contains(t, listErr.Error(), "cursor")
	})
}

// TestSelectConfirmsAndMismatchErrors verifies empty-thinking readback and SelectionMismatchError wrapping.
func TestSelectConfirmsAndMismatchErrors(t *testing.T) {
	t.Parallel()

	t.Run("empty thinking confirmed by readback", func(t *testing.T) {
		t.Parallel()
		// Arrange a model-only selection where Codex confirms the requested model with its default effort.
		r, w, err := os.Pipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		frames := make(chan framing.Envelope, 2)
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Error:   nil,
			Result:  jsontext.Value(`{}`),
		}
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      nil,
			Method:  settingsUpdated,
			Params:  jsontext.Value(`{"threadId":"thr-1","threadSettings":{"model":"gpt-bare","effort":"medium"}}`),
			Result:  nil,
			Error:   nil,
		}
		events, collected := startSessionEventSink(t)
		transport := newPipeTransport(w, frames)
		transport.controls = sessionControls{
			thread:   "thr-1",
			provider: "openai",
			epoch:    3,
			events:   events,
			caps: chat.Capabilities{
				Models: []chat.Model{
					{Name: "gpt-bare", Thinking: nil, ModelOnly: true},
				},
				Effective: mo.Some(chat.Selection{
					Model:    "gpt-bare",
					Thinking: "",
				}),
				Revision:        1,
				Images:          nil,
				SteerImages:     false,
				Commands:        nil,
				CommandsPending: false,
				Steer:           false,
				Compact:         false,
				Provisional:     false,
				ImageKnown:      true,
			},
		}
		transport.controls.caps.Effective = mo.Some(chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "high",
		})

		// Act by selecting gpt-bare without specifying thinking.
		selErr := transport.Select(t.Context(), chat.Selection{
			Model:    "gpt-bare",
			Thinking: "",
		}, nil)

		// Assert confirmation succeeds and publishes updated capabilities.
		require.NoError(t, selErr)
		got := collected()
		require.Len(t, got, 1)
		require.Equal(t, uc.CapabilitiesChanged, got[0].Kind)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "gpt-bare",
			Thinking: "medium",
		}), got[0].Capabilities.Effective)
	})

	t.Run("rpc selection rejection returns SelectionMismatchError", func(t *testing.T) {
		t.Parallel()
		// Arrange thread/settings/update returning a model rejection RPC error.
		r, w, err := os.Pipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		frames := make(chan framing.Envelope, 1)
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32602,"message":"unsupported reasoning effort for select-env-secret"}`),
		}
		events, _ := startSessionEventSink(t)
		transport := newPipeTransport(w, frames)
		transport.controls = sessionControls{
			thread:   "thr-1",
			provider: "openai",
			epoch:    3,
			events:   events,
			caps: chat.Capabilities{
				Models: []chat.Model{
					{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false},
				},
				Effective: mo.Some(chat.Selection{
					Model:    "gpt-5.4",
					Thinking: "low",
				}),
				Revision:        1,
				Images:          nil,
				SteerImages:     false,
				Commands:        nil,
				CommandsPending: false,
				Steer:           false,
				Compact:         false,
				Provisional:     false,
				ImageKnown:      true,
			},
		}

		// Act by selecting the rejected effort with a configured secret env.
		selErr := transport.Select(t.Context(), chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "high",
		}, map[string]string{"OPENAI_API_KEY": "select-env-secret"})

		// Assert SelectionMismatchError is returned with configured secrets redacted.
		var mismatch uc.SelectionMismatchError
		require.ErrorAs(t, selErr, &mismatch)
		require.NotContains(t, mismatch.Error(), "select-env-secret")
		require.NotContains(t, mismatch.Reason, "select-env-secret")
	})

	t.Run("readback mismatch publishes actual capabilities and returns SelectionMismatchError", func(t *testing.T) {
		t.Parallel()
		// Arrange thread/settings/updated reporting a different model than requested.
		r, w, err := os.Pipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		frames := make(chan framing.Envelope, 2)
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Error:   nil,
			Result:  jsontext.Value(`{}`),
		}
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      nil,
			Method:  settingsUpdated,
			Params:  jsontext.Value(`{"threadId":"thr-1","threadSettings":{"model":"gpt-5.4","effort":"low"}}`),
			Result:  nil,
			Error:   nil,
		}
		events, collected := startSessionEventSink(t)
		transport := newPipeTransport(w, frames)
		transport.controls = sessionControls{
			thread:   "thr-1",
			provider: "openai",
			epoch:    3,
			events:   events,
			caps: chat.Capabilities{
				Models: []chat.Model{
					{Name: "gpt-5.4", Thinking: []string{"low", "high"}, ModelOnly: false},
				},
				Effective: mo.Some(chat.Selection{
					Model:    "gpt-5.4",
					Thinking: "low",
				}),
				Revision:        1,
				Images:          nil,
				SteerImages:     false,
				Commands:        nil,
				CommandsPending: false,
				Steer:           false,
				Compact:         false,
				Provisional:     false,
				ImageKnown:      true,
			},
		}

		// Act by requesting high effort when Codex reports low.
		selErr := transport.Select(t.Context(), chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "high",
		}, nil)

		// Assert actual capabilities were published and SelectionMismatchError is returned.
		var mismatch uc.SelectionMismatchError
		require.ErrorAs(t, selErr, &mismatch)
		got := collected()
		require.Len(t, got, 1)
		require.Equal(t, uc.CapabilitiesChanged, got[0].Kind)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "low",
		}), got[0].Capabilities.Effective)
	})
}

// TestRefreshCapabilitiesBehavior verifies changed, unchanged, and error paths including concurrent settings notices.
func TestRefreshCapabilitiesBehavior(t *testing.T) {
	t.Parallel()

	t.Run("changed updates catalog retains provider and bumps revision", func(t *testing.T) {
		t.Parallel()
		// Arrange a transport with retained provider and an updated model/list reply.
		r, w, err := os.Pipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		frames := make(chan framing.Envelope, 1)
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Error:   nil,
			Result: jsontext.Value(`{"data":[` +
				`{"model":"gpt-5.4","inputModalities":["text","image"],"supportedReasoningEfforts":[{"reasoningEffort":"high"}]},` +
				`{"model":"gpt-5.5","inputModalities":["text"],"supportedReasoningEfforts":[{"reasoningEffort":"medium"}]}` +
				`]}`),
		}
		events, collected := startSessionEventSink(t)
		transport := newPipeTransport(w, frames)
		transport.controls = sessionControls{
			thread:   "thr-1",
			provider: "retained-provider",
			epoch:    7,
			events:   events,
			caps: chat.Capabilities{
				Models: []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
				Images: map[string]chat.ImageLimits{
					"gpt-5.4": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
				},
				Effective: mo.Some(chat.Selection{
					Model:    "gpt-5.4",
					Thinking: "high",
				}),
				Revision:        2,
				SteerImages:     true,
				Commands:        nil,
				CommandsPending: false,
				Steer:           true,
				Compact:         true,
				Provisional:     false,
				ImageKnown:      true,
			},
		}

		// Act by refreshing capabilities.
		require.NoError(t, transport.Refresh(t.Context(), nil))
		require.NoError(t, w.Close())

		// Assert modelProvider was sent, Revision bumped, Effective preserved, and CapabilitiesChanged emitted.
		rawReq, readErr := io.ReadAll(r)
		require.NoError(t, readErr)
		var req struct {
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.Unmarshal(rawReq, &req))
		require.Equal(t, "retained-provider", req.Params["modelProvider"])

		got := collected()
		require.Len(t, got, 1)
		require.Equal(t, uc.CapabilitiesChanged, got[0].Kind)
		require.Equal(t, int64(3), got[0].Capabilities.Revision)
		require.True(t, got[0].Capabilities.ImageKnown)
		require.False(t, got[0].Capabilities.Provisional)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "high",
		}), got[0].Capabilities.Effective)
		require.Len(t, got[0].Capabilities.Models, 2)
	})

	t.Run("unchanged returns nil without emitting CapabilitiesChanged", func(t *testing.T) {
		t.Parallel()
		// Arrange a model/list reply matching current capabilities.
		r, w, err := os.Pipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		frames := make(chan framing.Envelope, 1)
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Error:   nil,
			Result: jsontext.Value(`{"data":[` +
				`{"model":"gpt-5.4","inputModalities":["text","image"],"supportedReasoningEfforts":[{"reasoningEffort":"high"}]}` +
				`]}`),
		}
		events, collected := startSessionEventSink(t)
		transport := newPipeTransport(w, frames)
		transport.controls = sessionControls{
			thread:   "thr-1",
			provider: "openai",
			epoch:    7,
			events:   events,
			caps: chat.Capabilities{
				Models: []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
				Images: map[string]chat.ImageLimits{
					"gpt-5.4": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
				},
				Effective: mo.Some(chat.Selection{
					Model:    "gpt-5.4",
					Thinking: "high",
				}),
				Revision:        2,
				SteerImages:     true,
				Commands:        nil,
				CommandsPending: false,
				Steer:           true,
				Compact:         true,
				Provisional:     false,
				ImageKnown:      true,
			},
		}

		// Act by refreshing unchanged capabilities.
		require.NoError(t, transport.Refresh(t.Context(), nil))

		// Assert no event was emitted and revision stayed unchanged.
		require.Empty(t, collected())
		require.Equal(t, int64(2), transport.controls.caps.Revision)
	})

	t.Run("rpc error redacts secrets and preserves prior models plus concurrent settings update", func(t *testing.T) {
		t.Parallel()
		// Arrange a concurrent thread/settings/updated notification followed by a secret-bearing RPC error.
		r, w, err := os.Pipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		frames := make(chan framing.Envelope, 2)
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      nil,
			Method:  settingsUpdated,
			Params:  jsontext.Value(`{"threadId":"thr-1","threadSettings":{"model":"gpt-5.4","effort":"low"}}`),
			Result:  nil,
			Error:   nil,
		}
		frames <- framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error: jsontext.Value(
				`{"code":-32000,"message":"auth error Bearer tok-999","data":{"api_key":"cfg-secret-123"}}`,
			),
		}
		events, collected := startSessionEventSink(t)
		transport := newPipeTransport(w, frames)
		transport.controls = sessionControls{
			thread:   "thr-1",
			provider: "openai",
			epoch:    7,
			events:   events,
			caps: chat.Capabilities{
				Models: []chat.Model{{Name: "gpt-5.4", Thinking: []string{"low", "high"}, ModelOnly: false}},
				Images: map[string]chat.ImageLimits{
					"gpt-5.4": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
				},
				Effective: mo.Some(chat.Selection{
					Model:    "gpt-5.4",
					Thinking: "high",
				}),
				Revision:        2,
				SteerImages:     true,
				Commands:        nil,
				CommandsPending: false,
				Steer:           true,
				Compact:         true,
				Provisional:     false,
				ImageKnown:      true,
			},
		}

		// Act by refreshing with configured secret env.
		refreshErr := transport.Refresh(t.Context(), map[string]string{"OPENAI_API_KEY": "cfg-secret-123"})

		// Assert error is redacted, prior models remain intact, and the concurrent settings update survived.
		require.Error(t, refreshErr)
		require.NotContains(t, refreshErr.Error(), "tok-999")
		require.NotContains(t, refreshErr.Error(), "cfg-secret-123")
		require.Contains(t, refreshErr.Error(), "[redacted]")
		require.Len(t, transport.controls.caps.Models, 1)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "low",
		}), transport.controls.caps.Effective)
		got := collected()
		require.Len(t, got, 1)
		require.Equal(t, uc.CapabilitiesChanged, got[0].Kind)
		require.Equal(t, int64(3), got[0].Capabilities.Revision)
	})

	t.Run("canceled publication preserves snapshot so identical retry publishes", func(t *testing.T) {
		t.Parallel()
		// Arrange two identical model/list replies and an unbuffered events channel that blocks the first publish.
		r, w, err := os.Pipe()
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		go func() { _, _ = io.Copy(io.Discard, r) }()
		reply := framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Error:   nil,
			Result: jsontext.Value(`{"data":[` +
				`{"model":"gpt-5.4","inputModalities":["text","image"],"supportedReasoningEfforts":[{"reasoningEffort":"high"}]},` +
				`{"model":"gpt-5.5","inputModalities":["text"],"supportedReasoningEfforts":[{"reasoningEffort":"medium"}]}` +
				`]}`),
		}
		reply2 := reply
		reply2.ID = jsontext.Value("2")
		frames := make(chan framing.Envelope, 2)
		frames <- reply
		frames <- reply2

		events := make(chan uc.DriverEvent)
		transport := newPipeTransport(w, frames)
		transport.controls = sessionControls{
			thread:   "thr-1",
			provider: "openai",
			epoch:    7,
			events:   events,
			caps: chat.Capabilities{
				Models: []chat.Model{{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false}},
				Images: map[string]chat.ImageLimits{
					"gpt-5.4": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
				},
				Effective: mo.Some(chat.Selection{
					Model:    "gpt-5.4",
					Thinking: "high",
				}),
				Revision:        2,
				SteerImages:     true,
				Commands:        nil,
				CommandsPending: false,
				Steer:           true,
				Compact:         true,
				Provisional:     false,
				ImageKnown:      true,
			},
		}

		// Act: cancel the first refresh while event delivery is blocked before acknowledgment.
		cancelCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		firstErr := transport.Refresh(cancelCtx, nil)

		// Assert the first refresh failed without mutating the installed snapshot.
		require.ErrorIs(t, firstErr, context.DeadlineExceeded)
		require.Equal(t, int64(2), transport.controls.caps.Revision)
		require.Len(t, transport.controls.caps.Models, 1)

		// Act: start an event sink and retry with the same catalog.
		var published []uc.DriverEvent
		sinkDone := make(chan struct{})
		go func() {
			defer close(sinkDone)
			for ev := range events {
				published = append(published, ev)
				if ev.Ack != nil {
					ev.Ack <- nil
				}
			}
		}()
		retryErr := transport.Refresh(t.Context(), nil)
		close(events)
		<-sinkDone

		// Assert the retry succeeded and published the updated catalog at Revision 3.
		require.NoError(t, retryErr)
		require.Len(t, published, 1)
		require.Equal(t, uc.CapabilitiesChanged, published[0].Kind)
		require.Equal(t, int64(3), published[0].Capabilities.Revision)
		require.Len(t, published[0].Capabilities.Models, 2)
		require.Equal(t, int64(3), transport.controls.caps.Revision)
	})
}

// startSessionEventSink acknowledges barrier events asynchronously and returns a snapshot reader.
func startSessionEventSink(t *testing.T) (chan uc.DriverEvent, func() []uc.DriverEvent) {
	t.Helper()
	events := make(chan uc.DriverEvent, 16)
	var mu sync.Mutex
	var recorded []uc.DriverEvent
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range events {
			mu.Lock()
			recorded = append(recorded, ev)
			mu.Unlock()
			if ev.Ack != nil {
				ev.Ack <- nil
			}
		}
	}()
	t.Cleanup(func() {
		close(events)
		<-done
	})
	return events, func() []uc.DriverEvent {
		mu.Lock()
		defer mu.Unlock()
		out := make([]uc.DriverEvent, len(recorded))
		copy(out, recorded)
		return out
	}
}

// newPipeTransport constructs a Transport wired to an os.Pipe writer and in-memory frame channel.
func newPipeTransport(w *os.File, frames <-chan framing.Envelope) Transport {
	return Transport{
		Process: &proc.Process{
			Input:      w,
			Output:     nil,
			LaunchedAt: time.Time{},
		},
		Frames:              frames,
		ReadScanErr:         nil,
		AnswerRequest:       nil,
		OnLoss:              nil,
		OnUsage:             nil,
		OnRateLimits:        nil,
		usageThread:         "",
		usageEpoch:          0,
		pendingUsage:        nil,
		pendingSessionUsage: nil,
		nextID:              0,
		controls:            sessionControls{},
		toolPolicies:        nil,
	}
}
