//go:build integration

package execution_test

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
)

// TestDirectSessionStreamVerifiedAction verifies an action without a session event still updates a direct stream.
func TestDirectSessionStreamVerifiedAction(t *testing.T) {
	t.Parallel()
	// Arrange a session with an unmatched Subfleet delegation invocation.
	repo, writer := openOperatorRepo(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	seedOperatorSession(t, writer, "sf-1", "orchestrator", "/project", execution.Running, time.UnixMilli(1))
	seedOrchestrator(t, writer, "nested", mo.Some("sf-1"))
	const observed = `UPDATE sessions SET last_event_seq=1 WHERE id='sf-1';
 INSERT INTO session_events VALUES('sf-1',1,1,'output',
 '{"kind":"tool_call","tool_server":"subfleet","tool":"subagent_send",
 "tool_id":"native-send","tool_args":{"session_id":"sf-local"}}',1);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES('orch-1','orch-1','sf-1',1);`
	_, err := writer.ExecContext(ctx, observed)
	require.NoError(t, err)
	source := live.New()
	monitor := newCheckoutMonitor(repo, source, nil, nil, "")
	stream, err := monitor.OpenStream(ctx, web.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-1"),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	t.Cleanup(stream.Close)

	// Act by reading the initial patch delivery.
	initial := nextSessionPatch(t, ctx, stream)
	// Assert the native call is visible before a verified operation exists.
	require.Len(t, initial.Patches, 1)
	require.False(t, initial.Patches[0].Entry.Hidden)
	require.Equal(t, "subfleet", initial.Patches[0].Entry.ToolServer)
	// Drain catch-up so the journal notification is strictly a live change.
	summary, err := stream.ReadNext(ctx)
	require.NoError(t, err)
	require.Equal(t, web.StreamEventSessionUpdated, summary.Kind)

	// Act by journalizing a call for the same caller prompt and sending its normal daemon wake.
	const journal = `INSERT INTO managed_calls(id,owner,epoch,tool,caller_session,caller_prompt)
 VALUES('verified-send','nested',0,'subagent_send','sf-1',1);
 INSERT INTO call_targets(call_id,ordinal,local_id) VALUES('verified-send',0,'sf-local');
 INSERT INTO session_activity(task_id,caller_id,created_at_ms,call_id,phase)
 VALUES('orch-1','nested',2,'verified-send','tool_call');`
	_, err = writer.ExecContext(ctx, journal)
	require.NoError(t, err)
	source.CallCommitted("nested")
	update := nextSessionPatch(t, ctx, stream)

	// Assert the stable entry is retracted without advancing the session sequence, matching the snapshot.
	require.Equal(t, initial.Seq, update.Seq)
	require.Len(t, update.Patches, 1)
	require.Equal(t, "update", update.Patches[0].Op)
	require.Equal(t, initial.Patches[0].Entry.Index, update.Patches[0].Entry.Index)
	require.True(t, update.Patches[0].Entry.Hidden)
	snapshot, err := monitor.GetSessionDetail(ctx, web.SessionQuery{
		ID: "sf-1",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        50,
		},
	})
	require.NoError(t, err)
	// The native echo lies outside the visible REST window but is retained as a live SSE correction.
	require.Len(t, snapshot.History, 1)
	require.True(t, snapshot.History[0].Entry.IsNone())
	require.Len(t, update.Actions, 1)
	require.Equal(t, "verified-send", update.Actions[0].Action.ID)
	require.Equal(t, snapshot.History[0].Action.MustGet(), update.Actions[0])

	// Act by reconnecting a subscriber that disconnected before the journal committed.
	resumed, err := monitor.OpenStream(ctx, web.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("sf-1"),
		AfterSeq:    initial.Seq,
	})
	require.NoError(t, err)
	t.Cleanup(resumed.Close)
	sync, err := resumed.ReadNext(ctx)
	require.NoError(t, err)
	replay, err := resumed.ReadNext(ctx)
	// Assert the cursor-free opening precedes reconciliation of the delivered entry at the same sequence.
	require.NoError(t, err)
	require.Equal(t, web.StreamEventStreamSynced, sync.Kind)
	require.Equal(t, source.FleetCut().BootID, sync.Sync.MustGet().BootID)
	require.True(t, sync.Sync.MustGet().TaskSynced.IsNone())
	require.Equal(t, web.StreamEventTranscriptPatches, replay.Kind)
	require.Equal(t, update, replay.TranscriptPatches.MustGet())

	// Act by completing the verified send without any more native observations.
	_, err = writer.ExecContext(ctx, `INSERT INTO session_activity(task_id,caller_id,created_at_ms,call_id,phase)
 VALUES('orch-1','nested',3,'verified-send','tool_result');`)
	require.NoError(t, err)
	source.CallCommitted("nested")
	finished := nextSessionPatch(t, ctx, stream)
	// Assert the outcome arrives as an update even though native visibility did not change.
	require.Equal(t, initial.Seq, finished.Seq)
	require.Empty(t, finished.Patches)
	require.Len(t, finished.Actions, 1)
	require.Equal(t, update.Actions[0].Action.ID, finished.Actions[0].Action.ID)
	require.True(t, finished.Actions[0].Action.Returned.IsSome())
	snapshot, err = monitor.GetSessionDetail(ctx, web.SessionQuery{
		ID: "sf-1",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        50,
		},
	})
	require.NoError(t, err)
	require.Equal(t, snapshot.History[0].Action.MustGet(), finished.Actions[0])
}

// TestSessionStreamWaitResponses verifies that newly available answers update an already delivered action.
func TestSessionStreamWaitResponses(t *testing.T) {
	t.Parallel()
	// Arrange a verified wait after the subscriber has already seen the native tool call.
	repo, writer := openOperatorRepo(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for _, id := range []string{"caller", "empty", "stopped", "failed"} {
		seedOperatorSession(t, writer, id, "orchestrator", "/project", execution.Running, time.UnixMilli(1))
	}
	seedOrchestrator(t, writer, "nested", mo.Some("caller"))
	const journal = `UPDATE sessions SET last_event_seq=1 WHERE id='caller';
 INSERT INTO session_events VALUES('caller',1,1,'output',
 '{"kind":"tool_call","tool_server":"subfleet","tool":"subagent_wait","tool_id":"native"}',1);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES('orch-1','orch-1','caller',1);
 INSERT INTO managed_calls(id,owner,epoch,tool,caller_session,caller_prompt)
 VALUES('wait','nested',0,'subagent_wait','caller',1);
 INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase) VALUES
 ('empty',1,1,'acknowledged'),('stopped',1,1,'canceled'),('failed',1,1,'refused');
 INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms) VALUES
 ('stopped',1,'stopped',NULL,2,1),('failed',1,'failed',NULL,2,1);
 INSERT INTO call_targets(call_id,ordinal,local_id,session_id,attempt,outcome,stopped_by,inactive) VALUES
 ('wait',0,'sf-1','empty',1,'completed',NULL,0),('wait',1,'sf-2','stopped',1,'stopped','user',0),
 ('wait',2,'sf-3','failed',1,'failed',NULL,0),('wait',3,'sf-4',NULL,NULL,NULL,NULL,1);
 INSERT INTO session_activity(task_id,caller_id,created_at_ms,call_id,phase) VALUES
 ('orch-1','nested',1,'wait','tool_call'),('orch-1','nested',2,'wait','tool_result');`
	_, err := writer.ExecContext(ctx, journal)
	require.NoError(t, err)
	source := live.New()
	monitor := newCheckoutMonitor(repo, source, nil, nil, "")
	server := httptest.NewServer(
		web.New(monitor, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
	)
	defer server.Close()
	client, err := operator.NewClientWithResponses(server.URL)
	require.NoError(t, err)

	// Act by opening an SSE stream before the historical answer is readable.
	stream := openWaitSSE(t, ctx, client)
	defer func() { require.NoError(t, stream.Body.Close()) }()
	scanner := bufio.NewScanner(stream.Body)
	initial := readWaitSSE(t, scanner)

	// Assert the initial frame has no historical answers, but retains all verified target facts.
	require.Len(t, *initial.Actions, 1)
	before := (*initial.Actions)[0]
	for _, target := range before.Targets {
		require.Nil(t, target.Response)
	}
	require.Equal(t, new(true), before.Targets[3].Inactive)

	// Act by making the empty answer available without changing the action or native sequence.
	const answer = `INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms)
 VALUES('empty',1,'completed','',2,1)`
	_, err = writer.ExecContext(ctx, answer)
	require.NoError(t, err)
	source.CallCommitted("nested")
	update := readWaitSSE(t, scanner)

	// Assert an explicit empty answer is distinct from absent stopped, failed, and inactive responses.
	require.Equal(t, initial.Seq, update.Seq)
	require.Empty(t, update.Patches)
	require.Len(t, *update.Actions, 1)
	want := before
	want.Targets[0].Response = new("")
	require.Equal(t, want, (*update.Actions)[0])

	// Act by reconnecting at the same native sequence and reloading the session snapshot.
	resumed := openWaitSSE(t, ctx, client)
	defer func() { require.NoError(t, resumed.Body.Close()) }()
	replay := readWaitSSE(t, bufio.NewScanner(resumed.Body))
	snapshot, err := client.GetSessionDetailWithResponse(ctx, "caller", nil)
	require.NoError(t, err)

	// Assert both replay and snapshot agree with the live action at the unchanged sequence.
	require.Equal(t, update.Seq, replay.Seq)
	require.Equal(t, update.Actions, replay.Actions)
	require.NotNil(t, snapshot.JSON200)
	require.Equal(t, &want, snapshot.JSON200.History[len(snapshot.JSON200.History)-1].Action)
}

// openWaitSSE connects to the caller's session after its only native event.
func openWaitSSE(t *testing.T, ctx context.Context, client *operator.ClientWithResponses) *http.Response {
	t.Helper()
	params := operator.GetWebStreamParams{
		Monitor:     nil,
		MonitorOnly: nil,
		Task:        nil,
		Session:     new("caller"),
		AfterSeq:    nil,
		LastEventID: new("1"),
		TaskDigest:  nil,
		FleetCut:    nil,
		OutcomesCut: nil,
	}
	accept := func(_ context.Context, req *http.Request) error {
		req.Header.Set("Accept", "text/event-stream")
		return nil
	}
	response, err := client.GetWebStream(ctx, &params, accept)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, response.StatusCode)
	return response
}

// readWaitSSE reads the next action-bearing transcript frame from the HTTP event stream.
func readWaitSSE(t *testing.T, scanner *bufio.Scanner) operator.WebStreamTranscriptPatches {
	t.Helper()
	for scanner.Scan() {
		if scanner.Text() != "event: transcript_patches" {
			continue
		}
		require.True(t, scanner.Scan())
		data, ok := strings.CutPrefix(scanner.Text(), "data: ")
		require.True(t, ok)
		var frame operator.WebStreamTranscriptPatches
		require.NoError(t, json.Unmarshal([]byte(data), &frame))
		if frame.Actions != nil {
			return frame
		}
	}
	require.NoError(t, scanner.Err())
	t.Fatal("no action-bearing transcript frame")
	return operator.WebStreamTranscriptPatches{}
}

// nextSessionPatch waits for a transcript patch rather than a notification-only frame.
func nextSessionPatch(t *testing.T, ctx context.Context, stream web.TranscriptStream) web.TranscriptPatchesEvent {
	t.Helper()
	for {
		event, err := stream.ReadNext(ctx)
		require.NoError(t, err)
		if patch, ok := event.TranscriptPatches.Get(); ok {
			return patch
		}
	}
}
