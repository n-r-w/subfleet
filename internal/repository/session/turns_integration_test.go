//go:build integration

package session

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestCommitTurnAfterWorkflow checks that only execution changes invalidate a prepared batch.
func TestCommitTurnAfterWorkflow(t *testing.T) {
	t.Parallel()
	// Arrange a pending input and acceptance based on a snapshot taken before a workflow append.
	repo, _ := openOperatorRepo(t)
	view := reserveSession(t, repo)
	input := inputUpdate(view)
	accepted := input
	accepted.Event = state.TurnAccepted
	accepted.View.Status = state.Running
	accepted.View.Revision++
	accepted.StartedAt = accepted.At
	accepted.Prompt = "review"
	require.NoError(t, repo.AppendWorkflowEvent(t.Context(), view.ID, activation(), true))

	// Assert the resident event counts as activity without changing execution.
	record, found, err := repo.GetWebSession(t.Context(), view.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, activation().CreatedAt.UTC(), record.LastActivityAt)
	require.Equal(t, view.Revision, record.View.Revision)

	// Act by committing both execution events without reloading the session.
	seq, err := repo.CommitTurn(t.Context(), input, accepted)

	// Assert recovery and history agree on the new boundary and event order.
	require.NoError(t, err)
	records, err := repo.ReadRecovery(t.Context())
	require.NoError(t, err)
	require.Len(t, records, 1)
	current := records[0].View
	require.Equal(t, state.Running, current.Status)
	require.Equal(t, view.Revision+2, current.Revision)
	require.Equal(t, int64(4), current.LastSeq)
	require.Equal(t, current.LastSeq, seq)
	events, err := repo.ReadWebEventPage(t.Context(), webmonitor.WebEventQuery{
		ID:    view.ID,
		After: 0,
		Upper: current.LastSeq,
		Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, events, 4)
	kinds := []state.EventKind{state.SessionCreated, state.WorkflowEvent, state.InputSent, state.TurnAccepted}
	for i, kind := range kinds {
		require.Equal(t, int64(i+1), events[i].Seq)
		require.Equal(t, kind, events[i].Kind)
	}

	// Act with a stale tail after a valid first update.
	first := inputUpdate(current)
	first.Event = state.CheckpointSaved
	seq, err = repo.CommitTurn(t.Context(), first, input)
	require.Error(t, err)
	require.Zero(t, seq)

	// Assert the rejected batch has not changed the session or consumed a history position.
	views, err := repo.ReadSessions(t.Context(), "orch-1", view.LocalID)
	require.NoError(t, err)
	require.Equal(t, []state.View{current}, views)
}

// TestStaleExecutionRejectsCurrentCursor verifies an up-to-date cursor cannot authorize an old execution.
func TestStaleExecutionRejectsCurrentCursor(t *testing.T) {
	t.Parallel()
	// Arrange an execution snapshot superseded by a committed input.
	repo, _ := openOperatorRepo(t)
	view := reserveSession(t, repo)
	input := inputUpdate(view)
	_, err := repo.CommitTurn(t.Context(), input)
	require.NoError(t, err)

	// Act by retrying the stale input with the current history cursor.
	input.View.LastSeq++
	_, err = repo.CommitTurn(t.Context(), input)

	// Assert the stale write cannot extend the journal.
	require.Error(t, err)
	views, err := repo.ReadSessions(t.Context(), "orch-1", view.LocalID)
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, view.LastSeq+1, views[0].LastSeq)
}

// TestRecoveryFaultLifetime checks live faults against real durable changes and history-only appends.
func TestRecoveryFaultLifetime(t *testing.T) {
	t.Parallel()
	// Arrange a failed recovery commit for an unaccepted reservation.
	repo, writer := openOperatorRepo(t)
	view := reserveSession(t, repo)
	observations := live.New()
	history, release := observations.SubscribeHistory(view.ID)
	defer release()
	sessions := session.New(repo, nil, nil, nil, observations, nil)
	reader := status.New(repo, observations, sessions.Shutdown(), time.Now)
	identity := orchestrator.New(repo, nil, observations, time.Now)
	_, err := writer.ExecContext(t.Context(), `CREATE TRIGGER reject_result BEFORE INSERT ON turn_results
 BEGIN SELECT RAISE(ABORT, 'recovery write rejected'); END`)
	require.NoError(t, err)
	require.ErrorContains(t, sessions.Restore(t.Context()), "recovery write rejected")
	_, err = writer.ExecContext(t.Context(), `DROP TRIGGER reject_result`)
	require.NoError(t, err)

	// Assert a failed recovery does not invent a history entry.
	require.Empty(t, history)

	// Act by appending history after the fault, without changing execution.
	fleet := observations.SubscribeChanges()
	sessions.RecordWorkflowEvent(t.Context(), view.ID, activation())
	views, err := reader.Status(t.Context(), "orch-1", view.LocalID)

	// Assert the cold append wakes readers without counting as resident activity.
	select {
	case <-fleet:
	default:
		t.Fatal("missing fleet wake")
	}
	require.Len(t, history, 1)
	<-history
	require.NoError(t, err)
	record, found, err := repo.GetWebSession(t.Context(), view.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, time.Unix(100, 0).UTC(), record.LastActivityAt)

	// Assert status, wait and verification still expose the fault at the new history boundary.
	require.Len(t, views, 1)
	require.Equal(t, view.LastSeq+1, views[0].LastSeq)
	require.ErrorContains(t, views[0].Failure.MustGet(), "recovery write rejected")
	result, err := reader.Wait(t.Context(), "orch-1", mcp.WaitRequest{
		LocalIDs: []string{view.LocalID},
		Timeout:  time.Second,
		Any:      false,
	}, nil)
	require.NoError(t, err)
	require.False(t, result.TimedOut)
	require.Equal(t, views, result.Results)
	_, err = identity.Identify(t.Context(), mo.Some(view.ID))
	require.ErrorContains(t, err, "recovery write rejected")

	// Act by committing a newer execution while the old live snapshot is still present.
	_, err = repo.CommitTurn(t.Context(), inputUpdate(view))
	require.NoError(t, err)
	views, err = reader.Status(t.Context(), "orch-1", view.LocalID)

	// Assert the stale fault cannot override the newer reservation or prevent discovery.
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, state.Starting, views[0].Status)
	require.True(t, views[0].Failure.IsNone())
	_, err = identity.IdentifyForDiscovery(t.Context(), mo.Some(view.ID))
	require.NoError(t, err)

	// Act by completing recovery and publishing the committed result.
	require.NoError(t, sessions.Restore(t.Context()))

	// Assert the successful execution write woke readers and retired the live fault.
	require.Len(t, history, 1)
	_, found = observations.WriteFault(view.ID)
	require.False(t, found)
}

func inputUpdate(view state.View) session.TurnUpdate {
	view.Revision++
	return session.TurnUpdate{
		FailedAssignment:  mo.None[string](),
		View:              view,
		Event:             state.InputSent,
		BackendID:         "",
		Prompt:            "",
		Assignment:        session.AssignmentKeep,
		Progress:          state.Progress{},
		Detail:            nil,
		SubmissionFailure: mo.None[state.FailureError](),
		Binding:           session.PreparedLaunch{},
		DriverState:       session.DriverState{},
		PaneScreen:        "",
		PromptNumber:      1,
		EventPromptNumber: 1,
		At:                time.Unix(103, 0),
		StartedAt:         time.Time{},
	}
}

func activation() workflow.Event {
	return workflow.Event{
		RunID:      "run",
		WorkflowID: "review",
		Revision:   1,
		Kind:       workflow.EventActivate,
		From:       mo.None[workflow.StageRef](),
		To: mo.Some(workflow.StageRef{
			ID:      "review",
			Summary: "review",
		}),
		Ground:            mo.None[string](),
		Basis:             mo.None[string](),
		Reason:            mo.None[string](),
		SuccessorID:       mo.None[string](),
		SuccessorWorkflow: mo.None[string](),
		SuccessorStage:    mo.None[workflow.StageRef](),
		CreatedAt:         time.Unix(102, 0),
	}
}
