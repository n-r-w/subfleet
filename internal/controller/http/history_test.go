//go:build !integration

package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestSelectHistoryMedia verifies defaults, wildcards, quality and explicit exclusions.
func TestSelectHistoryMedia(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		accept []string
		want   string
	}{
		{name: "default", accept: nil, want: "application/x-ndjson"},
		{name: "wildcard", accept: []string{"*/*"}, want: "application/x-ndjson"},
		{name: "live", accept: []string{"text/event-stream, */*"}, want: "text/event-stream"},
		{
			name:   "weighted",
			accept: []string{"text/event-stream;q=0.1", "application/x-ndjson;q=0.8"},
			want:   "application/x-ndjson",
		},
		{name: "excluded", accept: []string{"text/event-stream;q=0, */*"}, want: "application/x-ndjson"},
		{name: "unacceptable", accept: []string{"text/event-stream;q=0, application/json"}, want: ""},
		{name: "malformed media", accept: []string{"text/event-stream; q"}, want: ""},
		{name: "invalid weight", accept: []string{"text/event-stream;q=2, application/x-ndjson;q=0.1"}, want: jsonlMedia},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the request's declared preferences.
			accept := tc.accept

			// Act by negotiating the available representations.
			got := selectHistoryMedia(accept)

			// Assert the representation selected by those preferences.
			require.Equal(t, tc.want, got)
		})
	}
}

// TestParseHistoryRequestRejectsAmbiguousInput rejects malformed query encoding and repeated resume headers.
func TestParseHistoryRequestRejectsAmbiguousInput(t *testing.T) {
	t.Parallel()

	// Arrange requests that cannot identify a single resume cursor or inspection scope.
	duplicated := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/sessions/sf-1/events", nil)
	duplicated.Header.Add(lastEventIDHeader, "1")
	duplicated.Header.Add(lastEventIDHeader, "2")
	badScope := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/sessions/sf-1/events", nil)
	badScope.URL.RawQuery = "project=%zz"

	// Act by parsing the request before opening a history subscription.
	_, cursorErr := parseHistoryRequest(duplicated, true)
	_, scopeErr := parseHistoryRequest(badScope, false)

	// Assert ambiguous cursors and malformed scope encoding both produce errors.
	require.ErrorContains(t, cursorErr, lastEventIDHeader)
	require.ErrorContains(t, scopeErr, "%zz")
}

// TestParseSequencePreservesNumericCause distinguishes parser failures from a valid negative integer.
func TestParseSequencePreservesNumericCause(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value string
		cause error
	}{
		{value: "not-a-number", cause: strconv.ErrSyntax},
		{value: "9223372036854775808", cause: strconv.ErrRange},
		{value: "-1", cause: nil},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Parallel()
			// Arrange the original parser result for the supplied cursor.
			_, parseErr := strconv.ParseInt(tc.value, 10, 64)

			// Act by validating the Operator cursor.
			_, err := parseSequence(tc.value, "after_seq")

			// Assert parse failures retain the original NumError, unlike a parsed negative value.
			require.Error(t, err)
			var numeric *strconv.NumError
			if tc.cause == nil {
				require.NoError(t, parseErr)
				require.NotErrorAs(t, err, &numeric)
				return
			}
			require.ErrorIs(t, err, tc.cause)
			require.ErrorAs(t, err, &numeric)
			require.Equal(t, parseErr, numeric)
		})
	}
}

// TestHistoryFramesProjectRecordedFacts checks the public names and omission rule independently of SQLite.
func TestHistoryFramesProjectRecordedFacts(t *testing.T) {
	t.Parallel()
	// Arrange neutral facts with explicit zeros and original multiline text.
	event := execution.HistoryEvent{
		SessionID:    "sf-7",
		Seq:          9,
		PromptNumber: 3,
		Kind:         execution.TurnFinished,
		CreatedAt:    time.UnixMilli(17).UTC(),
		Facts: execution.HistoryFacts{
			NestedTools:      nil,
			ToolBackground:   mo.None[bool](),
			StoppedBy:        mo.None[string](),
			BackendID:        mo.Some("conversation"),
			Prompt:           mo.Some("question"),
			OutputKind:       mo.Some(execution.ToolResult),
			Text:             mo.Some("result\nline two"),
			ToolName:         mo.Some("Inspect"),
			ToolServer:       mo.Some("subfleet"),
			ToolOutput:       mo.Some("normalized\nresult  "),
			ToolCallID:       mo.Some("native-id"),
			ToolSubject:      mo.None[string](),
			ToolArgs:         nil,
			Failed:           mo.Some(false),
			Outcome:          mo.Some(execution.Failed),
			Response:         mo.Some(""),
			Detail:           mo.None[string](),
			PaneScreen:       mo.Some("screen\nlast line  "),
			HandlerID:        mo.Some("handler"),
			InstalledVersion: mo.Some("1.2.3"),
			Workflow:         mo.None[workflow.Event](),
			Failure: mo.Some(execution.HistoryFailure{
				Code:           "turn_failed",
				Message:        "outer: inner!\nsecond line.\n{\"original\":true}",
				Uncertain:      false,
				MayHaveEffects: mo.Some(false),
			}),
		},
	}
	const record = `{"session_id":"sf-7","seq":9,"prompt_number":3,"kind":"turn_finished",
		"created_at":"1970-01-01T00:00:00.017Z",
		"payload":{"backend_session_id":"conversation","prompt":"question","kind":"tool_result","text":"result\nline two",
		"tool":"Inspect","tool_server":"subfleet","tool_output":"normalized\nresult  ","tool_id":"native-id",
		"is_error":false,"outcome":"failed","response":"",
		"failure":{"code":"turn_failed","message":"outer: inner!\nsecond line.\n{\"original\":true}",
		"uncertain":false,"may_have_effects":false},
		"pane_screen":"screen\nlast line  ","handler_id":"handler","installed_version":"1.2.3"}}`

	// Act by encoding the same record as JSONL and SSE.
	snapshot, err := encodeHistoryEvent(event, false)
	require.NoError(t, err)
	replay, err := encodeHistoryEvent(event, true)
	require.NoError(t, err)

	// Assert exact fields, a single physical JSONL line, and the same JSON record in one SSE data line.
	require.Equal(t, 1, strings.Count(string(snapshot), "\n"))
	require.True(t, strings.HasSuffix(string(snapshot), "\n"))
	require.JSONEq(t, record, string(snapshot))
	require.Equal(t, "id: 9\ndata: "+string(snapshot)+"\n", string(replay))

	// Act by projecting an event without recorded facts.
	event.Facts = execution.HistoryFacts{}
	event.Kind = execution.SessionCreated
	snapshot, err = encodeHistoryEvent(event, false)
	require.NoError(t, err)

	// Assert payload is an empty object, not null or an omitted member.
	require.JSONEq(t, `{"session_id":"sf-7","seq":9,"prompt_number":3,"kind":"session_created",`+
		`"created_at":"1970-01-01T00:00:00.017Z","payload":{}}`, string(snapshot))
}

// TestHistoryFramesProjectToolArguments checks structured arguments and the background marker in both formats.
func TestHistoryFramesProjectToolArguments(t *testing.T) {
	t.Parallel()
	// Arrange facts for one recorded call and one explicitly empty call.
	var event execution.HistoryEvent
	event.Kind = execution.Output
	event.Seq = 1
	event.Facts.OutputKind = mo.Some(execution.ToolCall)
	event.Facts.ToolCallID = mo.Some("native-id")
	event.Facts.ToolSubject = mo.Some("docs/report.md")
	event.Facts.ToolArgs = map[string]any{"options": []any{17, false, nil}}

	// Act by projecting the same facts as a snapshot and live event.
	snapshot, err := encodeHistoryEvent(event, false)
	require.NoError(t, err)
	replay, err := encodeHistoryEvent(event, true)
	require.NoError(t, err)

	// Assert both transports carry the same structured argument values.
	require.Contains(t, string(snapshot), `"args":{"options":[17,false,null]}`)
	require.Contains(t, string(snapshot), `"subject":"docs/report.md"`)
	require.NotContains(t, string(snapshot), `"tool_background"`)
	require.Equal(t, "id: 1\ndata: "+string(snapshot)+"\n", string(replay))

	// Act by publishing a background confirmation for the same tool call.
	event.Facts.ToolBackground = mo.Some(true)
	snapshot, err = encodeHistoryEvent(event, false)
	require.NoError(t, err)
	replay, err = encodeHistoryEvent(event, true)
	require.NoError(t, err)

	// Assert the confirmation is explicit in both transports.
	require.Contains(t, string(snapshot), `"tool_background":true`)
	require.Equal(t, "id: 1\ndata: "+string(snapshot)+"\n", string(replay))

	// Act by publishing explicitly empty arguments without a background confirmation.
	event.Facts.ToolBackground = mo.Some(false)
	event.Facts.ToolArgs = map[string]any{}
	snapshot, err = encodeHistoryEvent(event, false)
	require.NoError(t, err)

	// Assert it remains present on the wire, unlike an absent object.
	require.Contains(t, string(snapshot), `"args":{}`)
	require.NotContains(t, string(snapshot), `"tool_background"`)
}

// TestLiveHistorySendsKeepalive verifies silence at the committed tail produces a comment rather than an event.
func TestLiveHistorySendsKeepalive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange an idle stream whose next read waits for the bounded observation context.
		stream := NewMockHistoryStream(gomock.NewController(t))
		stream.EXPECT().Next(gomock.Any()).DoAndReturn(func(ctx context.Context) (execution.HistoryEvent, error) {
			<-ctx.Done()
			return execution.HistoryEvent{}, ctx.Err()
		})

		// Act by waiting for the next SSE frame under the fake clock.
		frame, err := historyFrame(t.Context(), stream, true)

		// Assert a comment has no event ID and cannot advance the resume cursor.
		require.NoError(t, err)
		require.Equal(t, ": keepalive\n\n", string(frame))
	})
}
