//go:build integration

package session_test

import (
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/inspection"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	store "github.com/n-r-w/subfleet/internal/repository/session"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	workflows "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// TestCommitTurnAfterWorkflow checks that only execution changes invalidate a prepared batch.
func TestCommitTurnAfterWorkflow(t *testing.T) {
	t.Parallel()
	// Arrange a pending input and acceptance based on a snapshot taken before a workflow append.
	db, _ := openStores(t)
	runs := runstore.New(db)
	repo := store.New(db, runs)
	queries := inspection.New(db.Reader)
	view := reserveSession(t, repo)
	input := inputUpdate(view)
	accepted := input
	accepted.Event = execution.TurnAccepted
	accepted.View.Status = execution.Running
	accepted.View.Revision++
	accepted.StartedAt = accepted.At
	accepted.Prompt = "review"
	observations := live.New()
	history, release := observations.SubscribeHistory(view.ID)
	defer release()
	fault := view
	fault.Status = execution.Error
	observations.PublishFault(fault)

	// Act through the workflow use case while the resident execution retains its prepared input.
	activation, err := activate(t, runs, observations, view.ID, true)
	require.NoError(t, err)
	require.Len(t, history, 1)

	// Assert the resident event counts as activity without changing execution or retiring its fault.
	retained, ok := observations.WriteFault(view.ID)
	require.True(t, ok)
	require.Equal(t, fault, retained)
	record, found, err := queries.GetWebSession(t.Context(), view.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, activation.CreatedAt.Truncate(time.Millisecond), record.LastActivityAt)
	require.Equal(t, view.Revision, record.View.Revision)

	// Act by committing both execution events without reloading the session.
	seq, err := repo.CommitTurn(t.Context(), input, accepted)

	// Assert recovery and history agree on the new boundary and event order.
	require.NoError(t, err)
	records, err := repo.ReadRecovery(t.Context())
	require.NoError(t, err)
	require.Len(t, records, 1)
	current := records[0].View
	require.Equal(t, execution.Running, current.Status)
	require.Equal(t, view.Revision+2, current.Revision)
	require.Equal(t, int64(4), current.LastSeq)
	require.Equal(t, current.LastSeq, seq)
	events, err := queries.ReadWebEventPage(t.Context(), webmonitor.WebEventQuery{
		ID:    view.ID,
		After: 0,
		Upper: current.LastSeq,
		Limit: 10,
	})
	require.NoError(t, err)
	require.Len(t, events, 4)
	require.Equal(t, activation, events[1].Facts.Workflow.MustGet())
	kinds := []execution.EventKind{
		execution.SessionCreated, execution.WorkflowEvent, execution.InputSent, execution.TurnAccepted,
	}
	for i, kind := range kinds {
		require.Equal(t, int64(i+1), events[i].Seq)
		require.Equal(t, kind, events[i].Kind)
	}

	// Act with a stale tail after a valid first update.
	first := inputUpdate(current)
	first.Event = execution.CheckpointSaved
	seq, err = repo.CommitTurn(t.Context(), first, input)
	require.Error(t, err)
	require.Zero(t, seq)

	// Assert the rejected batch has not changed the session or consumed a history position.
	views, err := queries.ReadSessions(t.Context(), "orch-1", view.LocalID)
	require.NoError(t, err)
	require.Equal(t, []delegation.View{current}, views)
}

// TestStaleExecutionRejectsCurrentCursor verifies an up-to-date cursor cannot authorize an old execution.
func TestStaleExecutionRejectsCurrentCursor(t *testing.T) {
	t.Parallel()
	// Arrange an execution snapshot superseded by a committed input.
	db, _ := openStores(t)
	repo := store.New(db, nil)
	queries := inspection.New(db.Reader)
	view := reserveSession(t, repo)
	input := inputUpdate(view)
	_, err := repo.CommitTurn(t.Context(), input)
	require.NoError(t, err)

	// Act by retrying the stale input with the current history cursor.
	input.View.LastSeq++
	_, err = repo.CommitTurn(t.Context(), input)

	// Assert the stale write cannot extend the journal.
	require.Error(t, err)
	views, err := queries.ReadSessions(t.Context(), "orch-1", view.LocalID)
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, view.LastSeq+1, views[0].LastSeq)
}

// TestRecoveryFaultLifetime checks live faults against real durable changes and history-only appends.
func TestRecoveryFaultLifetime(t *testing.T) {
	t.Parallel()
	// Arrange a failed recovery commit for an unaccepted reservation.
	db, writer := openStores(t)
	runs := runstore.New(db)
	repo := store.New(db, runs)
	queries := inspection.New(db.Reader)
	view := reserveSession(t, repo)
	observations := live.New()
	history, release := observations.SubscribeHistory(view.ID)
	defer release()
	sessions := session.New(repo, queries, nil, nil, nil, observations, nil)
	reader := status.New(queries, observations, sessions.Shutdown(), time.Now)
	identity := orchestrator.New(registration.New(db), nil, observations, time.Now)
	_, err := writer.ExecContext(t.Context(), `CREATE TRIGGER reject_result BEFORE INSERT ON turn_results
 BEGIN SELECT RAISE(ABORT, 'recovery write rejected'); END`)
	require.NoError(t, err)
	require.ErrorContains(t, sessions.Restore(t.Context()), "recovery write rejected")
	_, err = writer.ExecContext(t.Context(), `DROP TRIGGER reject_result`)
	require.NoError(t, err)

	// Assert a failed recovery does not invent a history entry.
	require.Empty(t, history)

	// Arrange a deferred failure after the selected activity has been inserted.
	_, err = writer.ExecContext(t.Context(), `CREATE TABLE guard(
 id TEXT REFERENCES workflow_runs(id) DEFERRABLE INITIALLY DEFERRED);
 CREATE TRIGGER reject_at_commit AFTER INSERT ON session_activity WHEN NEW.run_id IS NOT NULL
 BEGIN INSERT INTO guard VALUES ('missing'); END`)
	require.NoError(t, err)
	fleet := observations.SubscribeChanges()

	// Act through a cold workflow activation whose final commit fails.
	_, err = activate(t, runs, observations, view.ID, false)

	// Assert neither history nor fleet readers saw uncommitted activity.
	require.ErrorIs(t, err, workflow.ErrWorkflowStart)
	require.Empty(t, history)
	select {
	case <-fleet:
		t.Fatal("rolled-back activity woke fleet readers")
	default:
	}

	// Act by retrying without the deferred failure, without changing execution.
	_, err = writer.ExecContext(t.Context(), `DROP TRIGGER reject_at_commit`)
	require.NoError(t, err)
	_, err = activate(t, runs, observations, view.ID, false)
	require.NoError(t, err)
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
	record, found, err := queries.GetWebSession(t.Context(), view.ID)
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
	require.Equal(t, execution.Starting, views[0].Status)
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

func inputUpdate(view delegation.View) session.TurnUpdate {
	view.Revision++
	return session.TurnUpdate{
		FailedAssignment:  mo.None[string](),
		View:              view,
		Event:             execution.InputSent,
		BackendID:         "",
		Prompt:            "",
		Assignment:        session.AssignmentKeep,
		Progress:          execution.Progress{},
		Detail:            nil,
		SubmissionFailure: mo.None[execution.FailureError](),
		Binding:           session.PreparedLaunch{},
		DriverState:       session.DriverState{},
		PaneScreen:        "",
		PromptNumber:      1,
		EventPromptNumber: 1,
		At:                time.Unix(103, 0),
		StartedAt:         time.Time{},
	}
}

func activate(
	t *testing.T,
	runs *runstore.Service,
	observations *live.Service,
	id string,
	resident bool,
) (workflow.Event, error) {
	t.Helper()
	def, err := workflow.Compile("review", "Review", mo.None[string](), []workflow.Stage{{
		ID:          "review",
		Goal:        "Review",
		Description: mo.None[string](),
		Prompt:      "Inspect",
		Initial:     true,
		Final:       true,
		Outgoing:    nil,
	}}, nil)
	require.NoError(t, err)
	service := workflows.New(runs, observations, nil, nil, workflows.ActivationText{})
	actor := delegation.Identity{
		Agent:          config.Orchestrator,
		SessionID:      mo.Some(id),
		OrchestratorID: mo.None[string](),
		Depth:          1,
		Origin:         delegation.Origin{},
	}
	change, err := service.Activate(
		t.Context(),
		mcp.WorkflowCaller{
			Identity: actor,
			Resident: resident,
		},
		mcp.Activation{
			Catalog: config.WorkflowCatalog{
				Definitions: map[string]workflow.Definition{def.ID: def},
				Agents:      nil,
				Orchestrator: config.Permissions{
					Agents: config.Grants{},
					Workflows: config.Grants{
						All:   true,
						Names: nil,
					},
				},
			},
			WorkflowID:  def.ID,
			CWD:         mo.None[string](),
			Description: mo.None[string](),
			Replace:     mo.None[mcp.Selection](),
		},
	)
	if err != nil {
		return workflow.Event{}, err
	}
	return workflow.NewStartEvent(change, workflow.EventActivate), nil
}
