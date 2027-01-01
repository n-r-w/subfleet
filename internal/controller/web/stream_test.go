//go:build !integration

package web

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestWorkspaceChangedEventFrame encodes a revision without setting a replay cursor.
func TestWorkspaceChangedEventFrame(t *testing.T) {
	t.Parallel()
	// Arrange a workspace revision unrelated to the fleet revision.
	ev := taskWorkspaceEventFixture()
	// Act by encoding the invalidation.
	frame, err := encodeStreamEvent(&ev, false)
	// Assert the SSE frame contains the workspace revision and no cursor.
	require.NoError(t, err)
	require.Equal(t, "event: workspace_changed\ndata: {\"rev\":12}\n\n", string(frame))
}

// taskWorkspaceEventFixture returns an invalidation carrying only workspace state.
func taskWorkspaceEventFixture() StreamEvent {
	return StreamEvent{
		Monitor:           mo.None[MonitorEvent](),
		Kind:              StreamEventWorkspaceChanged,
		WorkspaceRev:      mo.Some(int64(12)),
		QuotaRev:          mo.None[int64](),
		Sync:              mo.None[StreamSync](),
		Activity:          mo.None[TaskActivity](),
		DeletedTaskIDs:    nil,
		Session:           mo.None[SessionDetail](),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[TranscriptPatchesEvent](),
	}
}

// TestQuotaChangedEventFrame verifies quota revisions never advance the SSE resume cursor.
func TestQuotaChangedEventFrame(t *testing.T) {
	t.Parallel()
	// Arrange a quota invalidation with an independent revision.
	event := taskWorkspaceEventFixture()
	event.Kind = StreamEventQuotaChanged
	event.WorkspaceRev = mo.None[int64]()
	event.QuotaRev = mo.Some(int64(27))

	// Act by framing the event for a Workbench stream.
	frame, err := encodeStreamEvent(&event, false)

	// Assert the named payload and absence of an SSE id line.
	require.NoError(t, err)
	require.Equal(t, "event: quota_changed\ndata: {\"quota_rev\":27}\n\n", string(frame))
}

// TestOutcomesChangedEventFrame verifies attention invalidation is cursor-free and uses an empty object.
func TestOutcomesChangedEventFrame(t *testing.T) {
	t.Parallel()
	// Arrange an attention invalidation with no durable fact to replay.
	event := StreamEvent{
		Monitor:           mo.None[MonitorEvent](),
		Kind:              StreamEventOutcomesChanged,
		DeletedTaskIDs:    nil,
		Sync:              mo.None[StreamSync](),
		WorkspaceRev:      mo.None[int64](),
		QuotaRev:          mo.None[int64](),
		Session:           mo.None[SessionDetail](),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[TranscriptPatchesEvent](),
		Activity:          mo.None[TaskActivity](),
	}

	// Act by encoding the invalidation.
	frame, err := encodeStreamEvent(&event, false)

	// Assert the event does not advance the replay cursor or carry a null payload.
	require.NoError(t, err)
	require.Equal(t, "event: outcomes_changed\ndata: {}\n\n", string(frame))
}

// TestTasksDeletedEventFrame carries committed task IDs without advancing the replay cursor.
func TestTasksDeletedEventFrame(t *testing.T) {
	t.Parallel()
	// Arrange a deletion notice for two roots.
	event := StreamEvent{
		Monitor:           mo.None[MonitorEvent](),
		Kind:              StreamEventTasksDeleted,
		DeletedTaskIDs:    []string{"orch-1", "orch-2"},
		Activity:          mo.None[TaskActivity](),
		Sync:              mo.None[StreamSync](),
		WorkspaceRev:      mo.None[int64](),
		QuotaRev:          mo.None[int64](),
		Session:           mo.None[SessionDetail](),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[TranscriptPatchesEvent](),
	}

	// Act by encoding the deletion event in the SSE writer's format.
	frame, err := encodeStreamEvent(&event, false)

	// Assert the event name and payload are present and there is no SSE id field.
	require.NoError(t, err)
	require.Equal(t, "event: tasks_deleted\ndata: {\"task_ids\":[\"orch-1\",\"orch-2\"]}\n\n", string(frame))
}

// TestTaskActivitySubagentFrame preserves typed setup and shares its encoding with snapshot activity.
func TestTaskActivitySubagentFrame(t *testing.T) {
	t.Parallel()

	// Arrange a projected setup with catalog data and an opaque raw credential.
	call := makeSubagentCall("init", "succeeded")
	call.RawResult = `{"orchestrator_token":"fixture-secret"}`
	call.InitSubagents = []TranscriptSubagentListItem{{Name: "coder", Description: "Writes code"}}
	item := TaskActivity{
		Outgoing:            mo.None[Outgoing](),
		OutgoingChange:      mo.None[OutgoingChange](),
		AttentionEligible:   false,
		ChildSettlement:     mo.None[ChildSettlement](),
		ToolArgLinks:        nil,
		FileLinks:           nil,
		Action:              mo.None[delegation.Action](),
		Seq:                 mo.None[int64](),
		Chat:                mo.None[chat.Item](),
		Cursor:              14,
		EndCursor:           mo.None[int64](),
		ToolPreview:         "",
		ToolPayloadDeferred: false,
		ToolAnchorCursor:    mo.None[int64](),
		CreatedAt:           time.Unix(1, 0).UTC(),
		CompletedAt:         mo.Some(time.Unix(2, 0).UTC()),
		Kind:                execution.EventKind(execution.ToolResult),
		SessionID:           mo.None[string](),
		PromptNumber:        mo.None[int64](),
		Outcome:             mo.None[execution.Outcome](),
		StoppedBy:           mo.None[string](),
		Workflow:            mo.None[workflow.Event](),
		WorkflowCall:        mo.None[WorkflowCall](),
		Subagent:            mo.Some(call),
		Hidden:              false,
		Update:              false,
	}
	event := StreamEvent{
		Monitor:           mo.None[MonitorEvent](),
		Kind:              StreamEventTaskActivity,
		DeletedTaskIDs:    nil,
		Sync:              mo.None[StreamSync](),
		WorkspaceRev:      mo.None[int64](),
		QuotaRev:          mo.None[int64](),
		Session:           mo.None[SessionDetail](),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[TranscriptPatchesEvent](),
		Activity:          mo.Some(item),
	}

	// Act by encoding the snapshot and SSE projections.
	frame, err := encodeStreamEvent(&event, false)
	require.NoError(t, err)
	snapshot, err := json.Marshal(mapTaskActivity(&item))
	require.NoError(t, err)

	// Assert resume identity and payload parity without leaking raw setup contents.
	require.Contains(t, string(frame), "id: 14\nevent: task_activity\ndata: "+string(snapshot))
	require.Contains(t, string(snapshot), `"completed_at":"1970-01-01T00:00:02Z"`)
	require.Contains(t, string(snapshot), `"init_subagents":[{"description":"Writes code","name":"coder"}]`)
	require.NotContains(t, string(snapshot), "fixture-secret")
	require.NotContains(t, string(snapshot), "attention_eligible")

	// Arrange a command moving to the background instead of a structured setup result.
	item.Chat = mo.Some(chat.Item{
		NestedTools:         nil,
		ID:                  "shell",
		AttemptID:           1,
		ToolID:              "shell",
		Tool:                "bash",
		ToolBackground:      true,
		InterruptedAnswerID: mo.None[string](),
		ToolArgs:            nil,
		ToolFailed:          false,
		Images:              nil,
		MessageID:           0,
		Text:                "",
		CallID:              "",
		TargetID:            "",
		Diagnostic:          "",
		Delivery:            "",
		Delta:               false,
		ToolServer:          "",
		ToolSubject:         "",
		ToolOutput:          "",
	})
	item.Subagent, item.Kind = mo.None[TranscriptSubagentCall](), execution.EventKind(execution.ToolCall)
	event.Activity = mo.Some(item)

	// Act by encoding both managed activity surfaces.
	frame, err = encodeStreamEvent(&event, false)
	require.NoError(t, err)
	snapshot, err = json.Marshal(mapTaskActivity(&item))
	require.NoError(t, err)
	// Assert the same background marker travels in the snapshot and live payload.
	require.Contains(t, string(snapshot), `"tool_background":true`)
	require.Contains(t, string(frame), "data: "+string(snapshot))
}

// TestWebStreamHeadAcceptAndQueryValidation checks HEAD fast path, 406 Accept negotiation, and parameter errors.
func TestWebStreamHeadAcceptAndQueryValidation(t *testing.T) {
	t.Parallel()
	// Arrange controller with a mock monitor that only handles the OpenStream error case.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	reloader := NewMockReloadUsecase(ctrl)
	monitor.EXPECT().OpenStream(gomock.Any(), StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
	}).Return(nil, errors.New("stream open failed"))

	svc := New(
		monitor,
		NewMockFileUsecase(ctrl),
		reloader,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil, nil,
	)

	// Act & Assert 406 on unsupported or q=0 Accept headers.
	for _, accept := range []string{
		"application/json",
		"text/event-stream;q=0, */*;q=1",
		"text/event-stream;q=invalid",
	} {
		req406 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/web/stream", http.NoBody)
		req406.Header.Set("Accept", accept)
		rec406 := httptest.NewRecorder()
		svc.ServeHTTP(rec406, req406)
		require.Equal(t, http.StatusNotAcceptable, rec406.Code, accept)
	}

	// Act & Assert 400 on negative/invalid/duplicate after_seq, session, and Last-Event-ID.
	for _, tc := range []struct {
		url         string
		lastEventID string
	}{
		{url: "/api/v1/web/stream?after_seq=-1", lastEventID: ""},
		{url: "/api/v1/web/stream?after_seq=abc", lastEventID: ""},
		{url: "/api/v1/web/stream?after_seq=1&after_seq=2", lastEventID: ""},
		{url: "/api/v1/web/stream?session=", lastEventID: ""},
		{url: "/api/v1/web/stream?session=a&session=b", lastEventID: ""},
		{url: "/api/v1/web/stream", lastEventID: "not-a-number"},
		{url: "/api/v1/web/stream", lastEventID: "-5"},
		{url: "/api/v1/web/stream?monitor=maybe", lastEventID: ""},
		{url: "/api/v1/web/stream?monitor=true&monitor=false", lastEventID: ""},
		{url: "/api/v1/web/stream?monitor_only=", lastEventID: ""},
		{url: "/api/v1/web/stream?monitor_only=true&after_seq=0", lastEventID: ""},
		{url: "/api/v1/web/stream?monitor_only=true&task=task", lastEventID: ""},
		{url: "/api/v1/web/stream?monitor_only=true&session=session", lastEventID: ""},
		{url: "/api/v1/web/stream?monitor_only=true", lastEventID: "0"},
		{url: "/api/v1/web/stream?task=task&task_digest=invalid", lastEventID: ""},
		{url: "/api/v1/web/stream?task=task&task_digest=" + strings.Repeat("a", 64), lastEventID: ""},
		{url: "/api/v1/web/stream?task=task&task_digest=:" + strings.Repeat("a", 64), lastEventID: ""},
		{url: "/api/v1/web/stream?task=task&task_digest=a&task_digest=b", lastEventID: ""},
		{url: "/api/v1/web/stream?task_digest=boot:" + strings.Repeat("a", 64), lastEventID: ""},
		{url: "/api/v1/web/stream?fleet_cut=a&fleet_cut=b", lastEventID: ""},
		{url: "/api/v1/web/stream?outcomes_cut=a&outcomes_cut=b", lastEventID: ""},
		{url: "/api/v1/web/stream?monitor_only=true&task_digest=a", lastEventID: ""},
		{url: "/api/v1/web/stream?monitor_only=true&fleet_cut=a", lastEventID: ""},
		{url: "/api/v1/web/stream?monitor_only=true&outcomes_cut=a", lastEventID: ""},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.url, http.NoBody)
		req.Header.Set("Accept", "text/event-stream")
		if tc.lastEventID != "" {
			req.Header.Set("Last-Event-ID", tc.lastEventID)
		}
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, tc.url+" "+tc.lastEventID)
	}

	// Act & Assert HEAD /api/v1/web/stream returns 200 + SSE headers immediately for wildcard/category/empty Accept.
	for _, accept := range []string{"", "*/*", "text/*;q=0.8", "text/event-stream"} {
		reqHead := httptest.NewRequestWithContext(t.Context(), http.MethodHead, "/api/v1/web/stream", http.NoBody)
		if accept != "" {
			reqHead.Header.Set("Accept", accept)
		}
		recHead := httptest.NewRecorder()
		svc.ServeHTTP(recHead, reqHead)
		require.Equal(t, http.StatusOK, recHead.Code, accept)
		require.Equal(t, "text/event-stream", recHead.Header().Get("Content-Type"), accept)
		require.Equal(t, "no-store", recHead.Header().Get("Cache-Control"), accept)
		require.Empty(t, recHead.Body.String(), accept)
	}

	// Act & Assert 500 when OpenStream returns an error.
	req500 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/web/stream", http.NoBody)
	req500.Header.Set("Accept", "text/event-stream")
	rec500 := httptest.NewRecorder()
	svc.ServeHTTP(rec500, req500)
	require.Equal(t, http.StatusInternalServerError, rec500.Code)
}

// TestWebStreamFramingKeepaliveAndIDExclusivity verifies immediate : connected flush, id: only on transcript_patches,
// keepalive comments, init raw_result omission, empty-string JSON parity, and Last-Event-ID resume.
func TestWebStreamFramingKeepaliveAndIDExclusivity(t *testing.T) {
	t.Parallel()
	// Arrange a stream emitting transcript_patches, keepalive timeout, session_updated, fleet_changed, session_missing.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	reloader := NewMockReloadUsecase(ctrl)
	stream := NewMockTranscriptStream(ctrl)

	now := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)

	monitor.EXPECT().OpenStream(gomock.Any(), StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-1"),
		AfterSeq:    42, // Last-Event-ID takes precedence over after_seq=5.
	}).Return(stream, nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	initCall := makeSubagentCall("init", "succeeded")
	initCall.RawResult = "secret-should-be-omitted"
	initEntry := makeTranscriptEntry(0, "subagent", "success", now)
	initEntry.Subagent = mo.Some(initCall)
	answer := makeTranscriptEntry(1, "answer", "success", now)
	answer.FileLinks = []TranscriptFileLink{
		{RawTarget: "x", Token: "entry-grant", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
	}
	tool := makeTranscriptEntry(2, "tool", "success", now)
	tool.ToolArgs = []TranscriptToolArgument{{Key: "file", Value: "x", FileLinks: []TranscriptFileLink{
		{RawTarget: "x", Token: "arg-grant", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
	}}}

	gomock.InOrder(
		// 1. transcript_patches (ONLY event type that emits id: <seq>; omits init raw_result).
		stream.EXPECT().ReadNext(gomock.Any()).Return(StreamEvent{
			Monitor:          mo.None[MonitorEvent](),
			DeletedTaskIDs:   nil,
			Activity:         mo.None[TaskActivity](),
			Kind:             StreamEventTranscriptPatches,
			Sync:             mo.None[StreamSync](),
			WorkspaceRev:     mo.None[int64](),
			QuotaRev:         mo.None[int64](),
			Session:          mo.None[SessionDetail](),
			MissingSessionID: "",
			TranscriptPatches: mo.Some(TranscriptPatchesEvent{
				Seq:     43,
				Actions: nil,
				Patches: []TranscriptPatch{
					{Op: "append", Entry: initEntry},
					{Op: "append", Entry: answer},
					{Op: "update", Entry: tool},
				},
				SubagentRoles: map[string]string{"sf-child": "coder"},
			}),
		}, nil),
		// 2. Per-call timeout triggers : keepalive comment while request ctx is still live.
		stream.EXPECT().ReadNext(gomock.Any()).Return(StreamEvent{}, context.DeadlineExceeded),
		// 3. session_updated (NO id:, preserves explicit empty response: "").
		stream.EXPECT().ReadNext(gomock.Any()).Return(StreamEvent{
			Monitor:        mo.None[MonitorEvent](),
			DeletedTaskIDs: nil,
			Activity:       mo.None[TaskActivity](),
			Kind:           StreamEventSessionUpdated,
			Sync:           mo.None[StreamSync](),
			WorkspaceRev:   mo.None[int64](),
			QuotaRev:       mo.None[int64](),
			Session: mo.Some(SessionDetail{
				Summary:       makeSessionSummary("sf-1", now),
				Backend:       "local",
				Driver:        "pi_rpc",
				Model:         mo.None[string](),
				Thinking:      mo.None[string](),
				LastEventSeq:  43,
				HasRuntime:    false,
				Response:      mo.Some(""),
				TurnStartedAt: mo.None[time.Time](),
			}),
			MissingSessionID:  "",
			TranscriptPatches: mo.None[TranscriptPatchesEvent](),
		}, nil),
		// 4. fleet_changed (NO id:).
		stream.EXPECT().ReadNext(gomock.Any()).Return(StreamEvent{
			Monitor:           mo.None[MonitorEvent](),
			DeletedTaskIDs:    nil,
			Activity:          mo.None[TaskActivity](),
			Kind:              StreamEventFleetChanged,
			Sync:              mo.None[StreamSync](),
			WorkspaceRev:      mo.None[int64](),
			QuotaRev:          mo.None[int64](),
			Session:           mo.None[SessionDetail](),
			MissingSessionID:  "",
			TranscriptPatches: mo.None[TranscriptPatchesEvent](),
		}, nil),
		// 5. session_missing (NO id:).
		stream.EXPECT().ReadNext(gomock.Any()).Return(StreamEvent{
			Monitor:           mo.None[MonitorEvent](),
			DeletedTaskIDs:    nil,
			Activity:          mo.None[TaskActivity](),
			Kind:              StreamEventSessionMissing,
			Sync:              mo.None[StreamSync](),
			WorkspaceRev:      mo.None[int64](),
			QuotaRev:          mo.None[int64](),
			Session:           mo.None[SessionDetail](),
			MissingSessionID:  "sf-1",
			TranscriptPatches: mo.None[TranscriptPatchesEvent](),
		}, nil),
		// 6. A role-only update and an update without roles both carry empty patch arrays.
		stream.EXPECT().ReadNext(gomock.Any()).Return(StreamEvent{
			Monitor:          mo.None[MonitorEvent](),
			DeletedTaskIDs:   nil,
			Activity:         mo.None[TaskActivity](),
			Kind:             StreamEventTranscriptPatches,
			Sync:             mo.None[StreamSync](),
			WorkspaceRev:     mo.None[int64](),
			QuotaRev:         mo.None[int64](),
			Session:          mo.None[SessionDetail](),
			MissingSessionID: "",
			TranscriptPatches: mo.Some(TranscriptPatchesEvent{
				Seq:           44,
				Actions:       nil,
				Patches:       nil,
				SubagentRoles: map[string]string{"sf-child": "reviewer"},
			}),
		}, nil),
		stream.EXPECT().ReadNext(gomock.Any()).Return(StreamEvent{
			Monitor:          mo.None[MonitorEvent](),
			DeletedTaskIDs:   nil,
			Activity:         mo.None[TaskActivity](),
			Kind:             StreamEventTranscriptPatches,
			Sync:             mo.None[StreamSync](),
			WorkspaceRev:     mo.None[int64](),
			QuotaRev:         mo.None[int64](),
			Session:          mo.None[SessionDetail](),
			MissingSessionID: "",
			TranscriptPatches: mo.Some(TranscriptPatchesEvent{
				Seq:           45,
				Actions:       nil,
				Patches:       nil,
				SubagentRoles: map[string]string{},
			}),
		}, nil),
		// 7. Client disconnects cleanly.
		stream.EXPECT().ReadNext(gomock.Any()).DoAndReturn(func(_ context.Context) (StreamEvent, error) {
			cancel()
			return StreamEvent{}, context.Canceled
		}),
	)
	stream.EXPECT().Close()

	svc := New(
		monitor,
		NewMockFileUsecase(ctrl),
		reloader,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil, nil,
	)
	svc.keepAliveInterval = 20 * time.Millisecond

	req := httptest.NewRequestWithContext(
		ctx,
		http.MethodGet,
		"/api/v1/web/stream?session=sf-1&after_seq=5",
		http.NoBody,
	)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Last-Event-ID", "42")
	rec := httptest.NewRecorder()

	// Act by serving the SSE request to completion.
	svc.ServeHTTP(rec, req)

	// Assert immediate : connected flush, exact SSE frame structure, id: exclusivity, keepalive, and JSON parity.
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	require.Equal(t, "Accept", rec.Header().Get("Vary"))

	frames := strings.Split(strings.TrimSuffix(rec.Body.String(), "\n\n"), "\n\n")
	require.Len(t, frames, 8)

	require.Equal(t, ": connected", frames[0])

	require.True(t, strings.HasPrefix(frames[1], "id: 43\nevent: transcript_patches\ndata: "))
	require.NotContains(t, frames[1], "secret-should-be-omitted")
	require.Contains(t, frames[1], `"token":"entry-grant"`)
	require.Contains(t, frames[1], `"token":"arg-grant"`)
	require.Contains(t, frames[1], `"subagent_roles":{"sf-child":"coder"}`)

	var payload webapi.WebStreamTranscriptPatches
	_, data, ok := strings.Cut(frames[1], "\ndata: ")
	require.True(t, ok)
	require.NoError(t, json.Unmarshal([]byte(data), &payload))
	require.Len(t, payload.Patches, 3)
	for i, op := range []string{"append", "append", "update"} {
		require.Equal(t, op, string(payload.Patches[i].Op))
		require.Equal(t, i, payload.Patches[i].Entry.Index)
	}

	require.Equal(t, ": keepalive", frames[2])

	require.True(t, strings.HasPrefix(frames[3], "event: session_updated\ndata: "))
	require.NotContains(t, frames[3], "\nid:")
	require.Contains(t, frames[3], `"response":""`)

	require.Equal(t, "event: fleet_changed\ndata: {}", frames[4])
	require.Equal(t, "event: session_missing\ndata: {\"session_id\":\"sf-1\"}", frames[5])

	data, ok = strings.CutPrefix(frames[6], "id: 44\nevent: transcript_patches\ndata: ")
	require.True(t, ok)
	require.JSONEq(t, `{"seq":44,"patches":[],"subagent_roles":{"sf-child":"reviewer"}}`, data)
	data, ok = strings.CutPrefix(frames[7], "id: 45\nevent: transcript_patches\ndata: ")
	require.True(t, ok)
	require.JSONEq(t, `{"seq":45,"patches":[]}`, data)
}
