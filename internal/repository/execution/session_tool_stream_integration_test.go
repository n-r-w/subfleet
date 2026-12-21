//go:build integration

package execution_test

import (
	"context"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestDirectSessionStreamVerifiedAction verifies an action without a session event still updates a direct stream.
func TestDirectSessionStreamVerifiedAction(t *testing.T) {
	t.Parallel()
	// Arrange a session with an unmatched Subfleet delegation invocation.
	repo, writer := openOperatorRepo(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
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
	monitor := webmonitor.New(repo, source, nil, nil, "")
	stream, err := monitor.OpenStream(ctx, web.StreamRequest{
		TaskID:    mo.None[string](),
		SessionID: mo.Some("sf-1"),
		AfterSeq:  0,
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
	snapshot, err := monitor.GetSessionDetail(ctx, "sf-1")
	require.NoError(t, err)
	require.True(t, snapshot.Entries[0].Hidden)
	require.Len(t, update.Actions, 1)
	require.Equal(t, "verified-send", update.Actions[0].ID)
	require.Equal(t, snapshot.History[1].Action.MustGet(), update.Actions[0])

	// Act by reconnecting a subscriber that disconnected before the journal committed.
	resumed, err := monitor.OpenStream(ctx, web.StreamRequest{
		TaskID:    mo.None[string](),
		SessionID: mo.Some("sf-1"),
		AfterSeq:  initial.Seq,
	})
	require.NoError(t, err)
	t.Cleanup(resumed.Close)
	replay, err := resumed.ReadNext(ctx)
	// Assert the first frame reconciles the already delivered entry at the same sequence.
	require.NoError(t, err)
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
	require.Equal(t, update.Actions[0].ID, finished.Actions[0].ID)
	require.True(t, finished.Actions[0].Returned.IsSome())
	snapshot, err = monitor.GetSessionDetail(ctx, "sf-1")
	require.NoError(t, err)
	require.Equal(t, snapshot.History[1].Action.MustGet(), finished.Actions[0])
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
