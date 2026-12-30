//go:build !integration

package settlement

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedAnswerInterruption requires a unique, still open final answer.
func TestManagedAnswerInterruption(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, phase, delivery, want string
		complete                    bool
	}{
		{"final", "final_answer", "", "a", false},
		{"commentary", "commentary", "", "", false},
		{"fallback", "", "", "", false},
		{"async", "final_answer", "async", "", false},
		{"completed", "final_answer", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a native snapshot at start and optional completion.
			var turn ObservedTurn
			turn.StartManagedTurn("turn", 1)
			var events []uc.DriverEvent
			observe := func(method, fields string) {
				t.Helper()
				var frame framing.Envelope
				frame.Method = method
				frame.Params = jsontext.Value(`{"threadId":"thread","turnId":"turn",` + fields + `}`)
				require.NoError(
					t,
					turn.Observe(t.Context(), "thread", 1, frame, func(_ context.Context, e uc.DriverEvent) error {
						events = append(events, e)
						return nil
					}),
				)
			}
			item := `"item":{"type":"agentMessage","id":"a","text":"draft","phase":"` + tc.phase +
				`","delivery":"` + tc.delivery + `"}`
			observe(framing.ItemStarted, item)
			if tc.complete {
				observe(framing.ItemCompleted, item)
			}
			// Act after an intervening diagnostic.
			observe(framing.TurnDiagnostic, `"error":{"message":"warning"}`)
			observe(framing.TurnCompleted, `"turn":{"id":"turn","status":"failed"}`)
			// Assert the terminal reference is separate from the streamed body.
			require.Equal(t, "draft", events[0].Progress.MustGet().Text)
			last := events[len(events)-1]
			require.Empty(t, last.ItemID)
			require.Equal(t, tc.want, last.InterruptedAnswerID.OrEmpty())
		})
	}
}

// TestNativeToolProgressKeepsStatus verifies that a nonzero command exit is tool progress, not a result.
func TestNativeToolProgressKeepsStatus(t *testing.T) {
	t.Parallel()
	// Arrange a native item whose command failed after writing output.
	n := framing.Notification{
		ThreadID:  "thread",
		TurnID:    "turn",
		Turn:      framing.NativeTurn{},
		Error:     framing.TurnError{},
		WillRetry: false,
		Item: jsontext.Value(
			`{"type":"commandExecution","id":"cmd","command":"fixture","exitCode":2,"aggregatedOutput":"native detail"}`,
		),
	}

	// Act on the started and completed item notifications.
	var turn ObservedTurn
	started, _ := turn.progress(n, framing.ItemStarted)
	finished, _ := turn.progress(n, framing.ItemCompleted)

	// Assert correlation and useful failure details at the progress boundary.
	require.Equal(t, execution.ToolCall, started.Kind)
	require.Equal(t, "cmd", started.ToolID)
	require.Equal(t, "fixture", started.Text)
	require.Equal(t, execution.ToolResult, finished.Kind)
	require.Equal(t, started.ToolID, finished.ToolID)
	require.True(t, finished.Failed)
	require.Contains(t, finished.Text, "code 2\nnative detail")
}

// TestChangeArguments preserves numeric values in the recorded file change kind.
func TestChangeArguments(t *testing.T) {
	t.Parallel()

	// Arrange a file change with escaped paths and a precise numeric operation descriptor.
	var item nativeItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"fileChange","changes":[`+
		`{"path":"docs/\"notes\".md","kind":{"id":9007199254740993}},`+
		`{"path":"src/one\\two.go","diff":"not an argument"}]}`), &item))

	// Act on the started item and encode its arguments as journal data.
	started := item.progress(true)
	data, err := json.Marshal(started.Args)

	// Assert canonical paths and operation metadata survive without including diffs or rounding numbers.
	require.Equal(t, execution.ToolCall, started.Kind)
	require.Equal(t, []string{`docs/"notes".md`, `src/one\two.go`}, started.Args["paths"])
	require.NoError(t, err)
	require.Contains(t, string(data), `"changes":[`)
	require.Contains(t, string(data), `"id":9007199254740993`)
	require.NotContains(t, string(data), `"diff"`)
}

// TestChangeCompletion associates each supplied diff with its path even on failure.
func TestChangeCompletion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, changes, text string
	}{
		{"no diff", `[{"path":"a"},{"path":"b","diff":null}]`, "a, b"},
		{"empty file", `[{"path":"a","diff":""}]`, `[{"path":"a","diff":""}]`},
		{
			"partial", `[{"path":"a"},{"path":"b","kind":{"type":"delete"},"diff":"old\n"}]`,
			`[{"path":"b","diff":"old\n"}]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a failed patch with the reported changes.
			var item nativeItem
			raw := `{"type":"fileChange","status":"failed","changes":` + tc.changes + `}`
			require.NoError(t, json.Unmarshal([]byte(raw), &item))

			// Act on the completed item.
			result := item.progress(false)

			// Assert the failure and only the supplied bodies, falling back to paths without diffs.
			require.True(t, result.Failed)
			require.Equal(t, tc.text, result.Text)
		})
	}
}

// TestSearchProgress keeps the reported action independent of the display label and result body.
func TestSearchProgress(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, fields, args, text string
	}{
		{"query only", `"query":"label","action":null,"results":null`, `{"query":"label"}`, "label"},
		{
			"navigation", `"action":{"type":"findInPage","url":"https://example.org","pattern":"needle"}`,
			`{"action":{"type":"findInPage","url":"https://example.org","pattern":"needle"}}`, "",
		},
		{
			"empty label", `"query":"","action":{"type":"openPage","url":"https://example.org"},"results":[]`,
			`{"action":{"type":"openPage","url":"https://example.org"}}`, "[]",
		},
		{
			"opaque results", `"query":"q","action":{"type":"search","queries":["q","r"]},` +
				`"results":[{"n":9007199254740993,"isError":true}],"result":{"isError":true}`,
			`{"query":"q","action":{"type":"search","queries":["q","r"]}}`, `[{"n":9007199254740993,"isError":true}]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a native search with optional navigation or search inputs.
			var item nativeItem
			require.NoError(t, json.Unmarshal([]byte(`{"type":"webSearch",`+tc.fields+`}`), &item))

			// Act on start and completion with the same inputs.
			start := item.progress(true)
			result := item.progress(false)

			// Assert only completion supplies output and neither phase loses inputs.
			require.Equal(t, item.Query, start.Text)
			require.Equal(t, item.Query, result.Subject)
			require.Equal(t, tc.text, result.Text)
			require.False(t, result.Failed)
			require.Empty(t, result.ToolServer)
			require.Empty(t, result.ToolOutput)
			require.Equal(t, start.Args, result.Args)
			args, err := json.Marshal(result.Args)
			require.NoError(t, err)
			require.JSONEq(t, tc.args, string(args))
		})
	}
}

// TestMCPCompletion keeps supplied result data separate from tool failure classification.
func TestMCPCompletion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, server, status, result, nativeError, output string
		failed                                            bool
	}{
		{"bodyless", "subfleet", "completed", "null", "", "", false},
		{"native error only", "subfleet", "completed", "null", "problem", "", true},
		{"foreign", "other", "completed", `{"content":[{"type":"text","text":"first"},` +
			`{"type":"image","data":"AA=="},{"type":"text","text":"second"}]}`, "", "first\nsecond", false},
		{
			"MCP error", "subfleet", "completed", `{"content":[{"type":"text","text":"problem"}],"isError":true}`,
			"", "problem", true,
		},
		{"native error and raw result", "subfleet", "failed", `{"content":[{"type":"text","text":"problem"}],` +
			`"isError":true,"_meta":{"source":"server"}}`, "native failure", "native failure\nproblem", true},
		{
			"native error repeated in a text block", "other", "failed",
			`{"content":[{"type":"text","text":"problem"},{"type":"text","text":"another cause"}]}`,
			"problem", "problem\nanother cause", true,
		},
		{
			"structured", "subfleet", "completed", `{"structuredContent":{"n":9007199254740993},"_meta":{"flag":false}}`,
			"", `{"n":9007199254740993}`, false,
		},
		{"unwrapped result stays raw", "other", "completed", `{"opaque":true}`, "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a native item whose tool name may also occur on a foreign server.
			var turn ObservedTurn
			n := framing.Notification{
				ThreadID:  "thread",
				TurnID:    "turn",
				Turn:      framing.NativeTurn{},
				Error:     framing.TurnError{},
				WillRetry: false,
				Item: jsontext.Value(
					`{"type":"mcpToolCall","id":"query","server":"` + tc.server + `","tool":"subagent_start",` +
						`"status":"` + tc.status + `","result":` + tc.result +
						`,"error":{"message":"` + tc.nativeError + `"}}`,
				),
			}

			// Act on start, completion and a repeated completion.
			start, _ := turn.progress(n, framing.ItemStarted)
			result, _ := turn.progress(n, framing.ItemCompleted)
			repeat, _ := turn.progress(n, framing.ItemCompleted)

			// Assert canonical identity, original evidence and at most one normalized result.
			require.Equal(t, execution.ToolCall, start.Kind)
			require.Equal(t, tc.server, start.ToolServer)
			require.Equal(t, "subagent_start", start.Tool)
			require.Equal(t, execution.ToolResult, result.Kind)
			require.Equal(t, tc.server, result.ToolServer)
			require.Equal(t, start.Tool, result.Tool)
			var raw string
			if tc.result != "null" && tc.nativeError != "" {
				raw = tc.nativeError + "\n" + tc.result
			} else if tc.result != "null" {
				raw = tc.result
			} else {
				raw = tc.nativeError
			}
			require.Equal(t, raw, result.Text)
			require.Equal(t, tc.output, result.ToolOutput)
			require.Equal(t, tc.failed, result.Failed)
			require.Empty(t, repeat.Kind)
		})
	}
}

// TestAnswerSelectionPrefersExplicitFinal verifies final, fallback and unavailable snapshot evidence.
func TestAnswerSelectionPrefersExplicitFinal(t *testing.T) {
	t.Parallel()
	// Arrange an observed final answer and a loaded snapshot with commentary on both sides of legacy text.
	turn := ObservedTurn{
		id:      "turn",
		attempt: 0,
		text: answerText{
			async:      nil,
			final:      " explicit ",
			finalID:    "",
			unphasedID: "",
			unphased:   "observed legacy",
		},
		segment:      0,
		partitioned:  false,
		terminalOnly: false,
		items:        nil,
		reasoning:    nil,
	}
	terminal := framing.NativeTurn{
		ID:        turn.id,
		Status:    completed,
		Error:     framing.TurnError{},
		ItemsView: "full",
		Items: []jsontext.Value{
			jsontext.Value(`{"type":"agentMessage","phase":"commentary","text":"first progress"}`),
			jsontext.Value(`{"type":"agentMessage","phase":null,"text":"legacy snapshot"}`),
			jsontext.Value(`{"type":"agentMessage","phase":"partial_answer","text":"last progress"}`),
		},
	}

	// Act on loaded and unloaded snapshots, with and without a proven final answer.
	withFinal := turn.answer(terminal)
	turn.text.final = ""
	withLegacySnapshot := turn.answer(terminal)
	terminal.ItemsView = itemsUnloaded
	withUnloaded := turn.answer(terminal)

	// Assert that only the appropriate phase and loaded view can change the answer.
	require.Equal(t, " explicit ", withFinal)
	require.Equal(t, "legacy snapshot", withLegacySnapshot)
	require.Equal(t, "observed legacy", withUnloaded)
}

// TestAsyncDeliverySettlementPreservation verifies async agentMessage preservation and replay deduplication.
func TestAsyncDeliverySettlementPreservation(t *testing.T) {
	t.Parallel()

	t.Run(
		"preserves live async message when summary terminal omits it and adds later final_answer",
		func(t *testing.T) {
			t.Parallel()

			// Arrange a live turn emitting an async caveat followed by a short final_answer,
			// with a summary turn/completed snapshot containing only the later final_answer.
			var turn ObservedTurn
			turn.StartTurn("turn-1")

			asyncNotif := framing.Notification{
				ThreadID:  "thread",
				TurnID:    "turn-1",
				Turn:      framing.NativeTurn{},
				Error:     framing.TurnError{},
				WillRetry: false,
				Item: jsontext.Value(
					`{"type":"agentMessage","id":"msg-async","phase":"final_answer",` +
						`"delivery":"async","text":"Caveat: head mismatch"}`,
				),
			}
			finalNotif := framing.Notification{
				ThreadID:  "thread",
				TurnID:    "turn-1",
				Turn:      framing.NativeTurn{},
				Error:     framing.TurnError{},
				WillRetry: false,
				Item: jsontext.Value(
					`{"type":"agentMessage","id":"msg-final","phase":"final_answer","delivery":null,"text":"Done."}`,
				),
			}
			terminal := framing.NativeTurn{
				ID:        "turn-1",
				Status:    completed,
				Error:     framing.TurnError{},
				ItemsView: "summary",
				Items: []jsontext.Value{
					finalNotif.Item,
				},
			}

			// Act: observe both live item completions and settle from the summary snapshot.
			_, _ = turn.progress(asyncNotif, framing.ItemCompleted)
			_, _ = turn.progress(finalNotif, framing.ItemCompleted)
			got := turn.answer(terminal)

			// Assert async text precedes the final answer without loss.
			require.Equal(t, "Caveat: head mismatch\n\nDone.", got)
		},
	)

	t.Run("deduplicates async messages across live completion and full or summary terminal replay", func(t *testing.T) {
		t.Parallel()

		// Arrange multiple live async messages followed by a full replay containing duplicates and a final answer.
		var turn ObservedTurn
		turn.StartTurn("turn-2")

		async1 := jsontext.Value(
			`{"type":"agentMessage","id":"a1","phase":"final_answer","delivery":"async","text":"Blocker 1"}`,
		)
		async2 := jsontext.Value(
			`{"type":"agentMessage","id":"a2","phase":"final_answer","delivery":"async","text":"Blocker 2"}`,
		)
		async3 := jsontext.Value(
			`{"type":"agentMessage","id":"a3","phase":"final_answer","delivery":"async","text":"Blocker 3"}`,
		)
		finalItem := jsontext.Value(
			`{"type":"agentMessage","id":"f1","phase":"final_answer","text":"Final summary"}`,
		)
		for _, raw := range []jsontext.Value{async1, async2} {
			_, _ = turn.progress(framing.Notification{
				ThreadID:  "thread",
				TurnID:    "turn-2",
				Turn:      framing.NativeTurn{},
				Error:     framing.TurnError{},
				WillRetry: false,
				Item:      raw,
			}, framing.ItemCompleted)
		}

		fullTerminal := framing.NativeTurn{
			ID:        "turn-2",
			Status:    completed,
			Error:     framing.TurnError{},
			ItemsView: "full",
			Items:     []jsontext.Value{async1, async2, async3, finalItem},
		}

		// Act: settle with a snapshot appending an unseen async item, then settle again without it.
		gotFirst := turn.answer(fullTerminal)
		gotSecond := turn.answer(framing.NativeTurn{
			ID:        "turn-2",
			Status:    completed,
			Error:     framing.TurnError{},
			ItemsView: "summary",
			Items:     []jsontext.Value{async1},
		})

		// Assert chronological deduplication and that snapshot-appended async items do not mutate live state.
		require.Equal(t, "Blocker 1\n\nBlocker 2\n\nBlocker 3\n\nFinal summary", gotFirst)
		require.Equal(t, "Blocker 1\n\nBlocker 2", gotSecond)
	})

	t.Run("handles async-only turns from live replay, snapshot-only, and ID-less items", func(t *testing.T) {
		t.Parallel()

		// Arrange a turn with an ID-less live async message replayed in summary turn/completed.
		var liveTurn ObservedTurn
		liveTurn.StartTurn("turn-3")
		idlessAsync := jsontext.Value(
			`{"type":"agentMessage","phase":"final_answer","delivery":"async","text":"Need approval"}`,
		)
		// Act: observe the live ID-less async item and settle with its summary replay.
		_, _ = liveTurn.progress(framing.Notification{
			ThreadID:  "thread",
			TurnID:    "turn-3",
			Turn:      framing.NativeTurn{},
			Error:     framing.TurnError{},
			WillRetry: false,
			Item:      idlessAsync,
		}, framing.ItemCompleted)

		gotLive := liveTurn.answer(framing.NativeTurn{
			ID:        "turn-3",
			Status:    completed,
			Error:     framing.TurnError{},
			ItemsView: "summary",
			Items:     []jsontext.Value{idlessAsync},
		})

		// Assert the replayed ID-less async message appears once.
		require.Equal(t, "Need approval", gotLive)

		// Arrange a turn with no live items and an async message delivered only in turn/completed,
		// alongside ignored blank and commentary items.
		var snapTurn ObservedTurn
		snapTurn.StartTurn("turn-4")

		// Act: settle directly from the terminal snapshot.
		gotSnap := snapTurn.answer(framing.NativeTurn{
			ID:        "turn-4",
			Status:    completed,
			Error:     framing.TurnError{},
			ItemsView: "summary",
			Items: []jsontext.Value{
				jsontext.Value(
					`{"type":"agentMessage","id":"c1","phase":"commentary","delivery":"async","text":"skip commentary"}`,
				),
				jsontext.Value(
					`{"type":"agentMessage","id":"b1","phase":"final_answer","delivery":"async","text":"   "}`,
				),
				jsontext.Value(
					`{"type":"agentMessage","id":"a1","phase":"final_answer","delivery":"async","text":"Snapshot async"}`,
				),
			},
		})

		// Assert only the eligible nonblank async message is returned.
		require.Equal(t, "Snapshot async", gotSnap)
	})

	t.Run("clears async messages across steered segment boundaries", func(t *testing.T) {
		t.Parallel()

		// Arrange an async item in segment 0 followed by steering to segment 1 with a new final answer.
		var turn ObservedTurn
		turn.StartTurn("turn-5")
		_, _ = turn.progress(framing.Notification{
			ThreadID:  "thread",
			TurnID:    "turn-5",
			Turn:      framing.NativeTurn{},
			Error:     framing.TurnError{},
			WillRetry: false,
			Item: jsontext.Value(
				`{"type":"agentMessage","id":"a0","phase":"final_answer","delivery":"async","text":"Old segment async"}`,
			),
		}, framing.ItemCompleted)

		turn.MarkPartitioned()
		turn.AdvanceSegment()
		seg1Final := framing.Notification{
			ThreadID:  "thread",
			TurnID:    "turn-5",
			Turn:      framing.NativeTurn{},
			Error:     framing.TurnError{},
			WillRetry: false,
			Item: jsontext.Value(
				`{"type":"agentMessage","id":"f1","phase":"final_answer","text":"Segment 1 answer"}`,
			),
		}
		_, _ = turn.progress(seg1Final, framing.ItemStarted)
		_, _ = turn.progress(seg1Final, framing.ItemCompleted)

		// Act & Assert settlement contains only segment 1 text.
		got := turn.answer(framing.NativeTurn{
			ID:        "turn-5",
			Status:    completed,
			Error:     framing.TurnError{},
			ItemsView: "full",
			Items: []jsontext.Value{
				jsontext.Value(
					`{"type":"agentMessage","id":"a0","phase":"final_answer","delivery":"async","text":"Old segment async"}`,
				),
				seg1Final.Item,
			},
		})
		require.Equal(t, "Segment 1 answer", got)
	})
}

// TestManagedReasoningDeltas verifies Codex reasoning summary/text deltas stream live and stop after completion.
func TestManagedReasoningDeltas(t *testing.T) {
	t.Parallel()

	// Arrange a managed turn receiving reasoning summary deltas across sections, raw text delta, and completion.
	var turn ObservedTurn
	turn.StartManagedTurn("turn-r", 7)
	var emitted []uc.DriverEvent
	emit := func(_ context.Context, e uc.DriverEvent) error {
		emitted = append(emitted, e)
		return nil
	}
	notify := func(method, params string) {
		frame := framing.Envelope{
			Version: framing.RPCVersion,
			ID:      nil,
			Method:  method,
			Params:  jsontext.Value(params),
			Result:  nil,
			Error:   nil,
		}
		var n framing.Notification
		_ = json.Unmarshal(frame.Params, &n)
		require.NoError(t, turn.managedProgress(t.Context(), 1, frame, n, emit))
	}

	// Act by feeding summary deltas (index 0 and 1), content delta, item completion, and a late delta.
	notify(framing.ReasoningSummaryDelta, `{"turnId":"turn-r","itemId":"rs-1","summaryIndex":0,"delta":"Check "}`)
	notify(framing.ReasoningSummaryDelta, `{"turnId":"turn-r","itemId":"rs-1","summaryIndex":0,"delta":"files"}`)
	notify(framing.ReasoningSummaryDelta, `{"turnId":"turn-r","itemId":"rs-1","summaryIndex":1,"delta":"Next step"}`)
	notify(framing.ReasoningTextDelta, `{"turnId":"turn-r","itemId":"rs-1","contentIndex":0,"delta":"Raw detail"}`)
	notify(
		framing.ItemCompleted,
		`{"turnId":"turn-r","item":{"id":"rs-1","type":"reasoning",`+
			`"summary":["Check files","Next step"],"content":["Raw detail"]}}`,
	)
	notify(framing.ReasoningSummaryDelta, `{"turnId":"turn-r","itemId":"rs-1","summaryIndex":1,"delta":"late"}`)

	// Assert live deltas stream with section newlines and final completion replaces without late deltas.
	require.Len(t, emitted, 5)
	for i := range 4 {
		require.True(t, emitted[i].Delta)
		require.Equal(t, "rs-1", emitted[i].ItemID)
		require.Equal(t, int64(7), emitted[i].AttemptID)
		require.Equal(t, execution.Thinking, emitted[i].Progress.OrEmpty().Kind)
	}
	require.Equal(t, "Check ", emitted[0].Progress.OrEmpty().Text)
	require.Equal(t, "files", emitted[1].Progress.OrEmpty().Text)
	require.Equal(t, "\nNext step", emitted[2].Progress.OrEmpty().Text)
	require.Equal(t, "\nRaw detail", emitted[3].Progress.OrEmpty().Text)
	require.Equal(t, uc.BlockClosed, emitted[4].Kind)
	require.Equal(t, "Check files\nNext step\nRaw detail", emitted[4].Progress.OrEmpty().Text)
}

// TestManagedMessageCompletion closes an assistant message with or without a terminal replacement.
func TestManagedMessageCompletion(t *testing.T) {
	t.Parallel()
	for _, final := range []string{"", "final answer"} {
		t.Run("replacement="+final, func(t *testing.T) {
			t.Parallel()

			// Arrange a managed turn and collect its ordered output observations.
			var turn ObservedTurn
			turn.StartManagedTurn("turn", 7)
			var emitted []uc.DriverEvent
			emit := func(_ context.Context, event uc.DriverEvent) error {
				emitted = append(emitted, event)
				return nil
			}

			// Act by streaming a delta and then completing the same assistant message twice.
			delta := framing.Envelope{
				Version: framing.RPCVersion,
				ID:      nil,
				Method:  framing.AgentDelta,
				Result:  nil,
				Error:   nil,
				Params:  jsontext.Value(`{"threadId":"thread","turnId":"turn","itemId":"answer","delta":"draft"}`),
			}
			completion := framing.Envelope{
				Version: framing.RPCVersion,
				ID:      nil,
				Method:  framing.ItemCompleted,
				Result:  nil,
				Error:   nil,
				Params: jsontext.Value(`{"threadId":"thread","turnId":"turn","item":` +
					`{"id":"answer","type":"agentMessage","text":"` + final + `"}}`),
			}
			for _, frame := range []framing.Envelope{delta, completion, completion} {
				require.NoError(t, turn.Observe(t.Context(), "thread", 2, frame, emit))
			}

			// Assert one closure follows the delta, without synthesizing output for an empty completion.
			require.Len(t, emitted, 2)
			require.Equal(t, uc.Output, emitted[0].Kind)
			require.True(t, emitted[0].Delta)
			closed := emitted[1]
			require.Equal(t, uc.BlockClosed, closed.Kind)
			require.EqualValues(t, 2, closed.HandleEpoch)
			require.EqualValues(t, 7, closed.AttemptID)
			require.Equal(t, "answer", closed.ItemID)
			if final == "" {
				require.True(t, closed.Progress.IsNone())
			} else {
				require.Equal(t, final, closed.Progress.MustGet().Text)
			}
		})
	}
}
