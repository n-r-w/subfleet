//go:build integration

package execution_test

import (
	"errors"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/inspection"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	workflows "github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// TestCommitTurnAfterWorkflow checks that only execution changes invalidate a prepared batch.
func TestCommitTurnAfterWorkflow(t *testing.T) {
	t.Parallel()
	// Arrange a pending input and acceptance based on a snapshot taken before a workflow append.
	db, writer := openStores(t)
	runs := runstore.New(db)
	repo := store.New(db, runs)
	queries := inspection.New(db.Reader)
	view := reserveSession(t, repo)
	input := inputUpdate(view)
	accepted := input
	accepted.Event = execution.TurnAccepted
	accepted.View.State = accepted.View.BeginTurn()
	accepted.View.Version.Revision++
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
	require.Equal(t, view.Version.Revision, record.View.Version.Revision)

	// Act with a failed disposition write after allocating the acceptance's activity.
	_, err = writer.ExecContext(t.Context(), `CREATE TRIGGER reject_acceptance BEFORE UPDATE ON execution_attempts
 WHEN NEW.phase='acknowledged' BEGIN SELECT RAISE(ABORT,'acceptance rejected'); END`)
	require.NoError(t, err)
	_, err = repo.CommitTurn(t.Context(), input, accepted)
	require.ErrorContains(t, err, "acceptance rejected")
	rolledBack, err := queries.ReadSessions(t.Context(), "orch-1", view.LocalID)

	// Assert the input, acceptance and activity positions rolled back together.
	require.NoError(t, err)
	require.Equal(t, []delegation.View{record.View}, rolledBack)
	_, err = writer.ExecContext(t.Context(), `DROP TRIGGER reject_acceptance`)
	require.NoError(t, err)

	// Act by committing both execution events without reloading the session.
	seq, err := repo.CommitTurn(t.Context(), input, accepted)

	// Assert recovery and history agree on the new boundary and event order.
	require.NoError(t, err)
	records, err := repo.ReadRecovery(t.Context())
	require.NoError(t, err)
	require.Len(t, records, 1)
	current := records[0].View
	require.Equal(t, execution.Running, current.Status)
	require.Equal(t, view.Version.Revision+2, current.Version.Revision)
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
	first.View.Attempt = current.Attempt
	seq, err = repo.CommitTurn(t.Context(), first, input)
	require.Error(t, err)
	require.Zero(t, seq)

	// Assert the rejected batch has not changed the session or consumed a history position.
	views, err := queries.ReadSessions(t.Context(), "orch-1", view.LocalID)
	require.NoError(t, err)
	require.Equal(t, []delegation.View{current}, views)

	// Arrange a failed tool result with a different normalized payload and original diagnostic text.
	output := accepted
	output.View = current
	output.View.Version.Revision++
	output.Event = execution.Output
	output.Progress = execution.Progress{
		NestedTools: nil,
		Background:  false,
		Kind:        execution.ToolResult,
		Text:        `{"raw":"tool failed"}`,
		Tool:        "workflow_inspect",
		ToolServer:  "subfleet",
		ToolOutput:  "tool failed\n ",
		ToolID:      "native",
		Subject:     "",
		Args:        nil,
		Failed:      true,
	}

	// Act by committing the observation and reading the new event through history inspection.
	upper, err := repo.CommitTurn(t.Context(), output)
	require.NoError(t, err)
	tail, err := queries.ReadWebEventPage(t.Context(), webmonitor.WebEventQuery{
		ID:    view.ID,
		After: current.LastSeq,
		Upper: upper,
		Limit: 10,
	})

	// Assert the normalized text survives without changing the original tool evidence.
	require.NoError(t, err)
	require.Len(t, tail, 1)
	require.Equal(t, mo.Some(output.Progress.Tool), tail[0].Facts.ToolName)
	require.Equal(t, mo.Some(output.Progress.ToolServer), tail[0].Facts.ToolServer)
	require.Equal(t, mo.Some(output.Progress.ToolOutput), tail[0].Facts.ToolOutput)
	require.Equal(t, mo.Some(output.Progress.Text), tail[0].Facts.Text)
	require.Equal(t, mo.Some(true), tail[0].Facts.Failed)
	require.True(t, tail[0].Facts.ToolBackground.IsNone())

	// Act by committing a background confirmation and reading it back from history.
	output.View.Version.Revision++
	output.Progress.Kind = execution.ToolCall
	output.Progress.Background = true
	output.Progress.Text, output.Progress.ToolOutput, output.Progress.Failed = "", "", false
	confirmed, err := repo.CommitTurn(t.Context(), output)
	require.NoError(t, err)
	tail, err = queries.ReadWebEventPage(t.Context(), webmonitor.WebEventQuery{
		ID:    view.ID,
		After: upper,
		Upper: confirmed,
		Limit: 10,
	})

	// Assert the marker survives persistence without producing a terminal result.
	require.NoError(t, err)
	require.Len(t, tail, 1)
	require.Equal(t, mo.Some(execution.ToolCall), tail[0].Facts.OutputKind)
	require.Equal(t, mo.Some(true), tail[0].Facts.ToolBackground)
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

	// Act with a current revision but an unrelated attempt identity.
	wrong := input
	wrong.View.Version.Revision++
	wrong.View.Version.AttemptID++
	_, err = repo.CommitTurn(t.Context(), wrong)

	// Assert identity is checked independently of the revision.
	require.Error(t, err)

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
	sessions := executionuc.New(repo, queries, nil, nil, nil, observations, nil)
	reader := status.New(queries, repo, observations, sessions.Shutdown(), time.Now)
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
	}, nil)
	require.NoError(t, err)
	require.False(t, result.TimedOut)
	require.Equal(t, views, result.Results)
	_, err = identity.Identify(t.Context(), mo.Some(view.ID))
	require.ErrorContains(t, err, "recovery write rejected")

	// Act with a fault from another attempt at the same revision.
	fault, found := observations.WriteFault(view.ID)
	require.True(t, found)
	wrong := fault
	wrong.Version.AttemptID++
	observations.PublishFault(wrong)
	views, err = reader.Status(t.Context(), "orch-1", view.LocalID)

	// Assert neither status nor identity verification accepts that fault.
	require.NoError(t, err)
	require.True(t, views[0].Failure.IsNone())
	_, err = identity.IdentifyForDiscovery(t.Context(), mo.Some(view.ID))
	require.NoError(t, err)

	// Act by committing a newer execution while the old live snapshot is still present.
	observations.PublishFault(fault)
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

func answerFirstPrompt(
	t *testing.T,
	repo *store.Service,
	view delegation.View,
	runtime mo.Option[string],
) (executionuc.TurnUpdate, int64) {
	t.Helper()
	input, accepted := firstPrompt(view, runtime)
	done := accepted
	done.View.Version.Revision++
	done.Event = execution.TurnFinished
	done.View.State = done.View.Settle(execution.Settlement{
		Response:     "prior",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	})
	if runtime.IsNone() {
		done.View.Status = execution.Suspended
	}
	cursor, err := repo.CommitTurn(t.Context(), input, accepted, done)
	require.NoError(t, err)
	return done, cursor
}

func firstPrompt(view delegation.View, runtime mo.Option[string]) (executionuc.TurnUpdate, executionuc.TurnUpdate) {
	input := inputUpdate(view)
	accepted := input
	accepted.Event = execution.TurnAccepted
	accepted.View.Version.Revision++
	accepted.View.State = accepted.View.BeginTurn()
	accepted.BackendID = "native"
	accepted.StartedAt = accepted.At
	accepted.DriverState.Runtime = runtime
	return input, accepted
}

// TestFollowupAdmission verifies that a crash before dispatch cannot replace or replay an accepted answer.
func TestFollowupAdmission(t *testing.T) {
	t.Parallel()
	// Arrange a cold conversation with an accepted answer.
	db, writer := openStores(t)
	repo := store.New(db, nil)
	queries := inspection.New(db.Reader)
	view := reserveSession(t, repo)
	done, cursor := answerFirstPrompt(t, repo, view, mo.None[string]())
	candidate := done.View.Admit()

	// Act by trying a follow-up before the accepted answer was read.
	err := repo.AdmitAttempt(t.Context(), candidate, 2, mo.None[string]())
	// Assert the rejection leaves the result available to the first waiter.
	rejection, ok := errors.AsType[delegation.RejectionError](err)
	require.True(t, ok)
	require.Equal(t, delegation.UnreadResult, rejection.Reason())
	require.NoError(t, repo.ConsumeDelivery(t.Context(), view.ID, 1, time.Now()))

	// Act with a failed insert after advancing the execution version.
	_, err = writer.ExecContext(t.Context(), `CREATE TRIGGER reject_admission BEFORE INSERT ON execution_attempts
 BEGIN SELECT RAISE(ABORT,'attempt rejected'); END`)
	require.NoError(t, err)
	require.ErrorContains(t, repo.AdmitAttempt(t.Context(), candidate, 2, mo.None[string]()), "attempt rejected")
	before, err := queries.ReadSessions(t.Context(), "orch-1", view.LocalID)

	// Assert rollback retained both the version and the accepted result.
	require.NoError(t, err)
	require.Len(t, before, 1)
	require.Equal(t, done.View.Version, before[0].Version)
	require.Equal(t, execution.Acknowledged, before[0].Attempt)
	require.Equal(t, "prior", before[0].Response.OrEmpty())
	_, err = writer.ExecContext(t.Context(), `DROP TRIGGER reject_admission`)
	require.NoError(t, err)

	// Act by admitting a verified follow-up without reaching the first driver barrier.
	const callID = "verified-send"
	_, err = repo.BeginCall(t.Context(), mcp.CallOwner{
		Owner: "orch-1",
		Epoch: mo.None[int64](),
	}, callID,
		mcp.Invocation{
			Tool:     delegation.Send,
			LocalIDs: []string{view.LocalID},
			Timeout:  0,
		})
	require.NoError(t, err)
	require.NoError(t, repo.AdmitAttempt(t.Context(), candidate, 2, mo.Some(callID)))
	require.NoError(t, repo.FinishCall(t.Context(), callID, mcp.CallCompletion{}))
	observations := live.New()
	monitor := newCheckoutMonitor(queries, observations, nil, nil, "")
	query := web.TaskQuery{
		ID: "orch-1",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        1,
		},
	}
	page, err := monitor.GetTask(t.Context(), query)
	// Assert the effect refers to the admitted attempt rather than the previous answer.
	require.NoError(t, err)
	require.Equal(t, 1, page.Task.ActiveCount)
	require.Equal(t, execution.Starting, page.Sessions[0].Status)
	require.Len(t, page.Timeline, 1)
	action := page.Timeline[0].Action.MustGet()
	require.Equal(t, candidate.Version.AttemptID, action.TargetAttempt.MustGet())
	require.True(t, action.TargetSeq.IsNone())
	require.True(t, action.TargetPrompt.IsNone())
	require.Greater(t, action.Effect.MustGet(), action.Invoked)
	require.Greater(t, action.Returned.MustGet(), action.Effect.MustGet())
	detail, err := monitor.GetSessionDetail(t.Context(), web.SessionQuery{
		ID: view.ID,
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        50,
		},
	})
	require.NoError(t, err)
	require.True(t, detail.Session.Response.IsNone())
	last := detail.History[len(detail.History)-1]
	require.Equal(t, execution.Completed, last.Outcome.MustGet())
	require.EqualValues(t, 1, last.PromptNumber)

	// Act with a matching write fault while the cold follow-up is still pending.
	fault := done.View
	fault.State = candidate
	fault.Status = execution.Error
	observations.PublishFault(fault)
	affected, err := monitor.GetTask(t.Context(), query)
	// Assert the fault takes precedence over pending activity in both projections.
	require.NoError(t, err)
	require.Zero(t, affected.Task.ActiveCount)
	require.True(t, affected.Sessions[0].HasWriteFault)
	require.Error(t, repo.AdmitAttempt(t.Context(), candidate, 2, mo.None[string]()))
	records, err := repo.ReadRecovery(t.Context())

	// Assert the admission advanced execution only, not the current prompt or activity cursor.
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, candidate.Version, records[0].View.Version)
	require.Equal(t, execution.Preparing, records[0].View.Attempt)
	require.EqualValues(t, 1, records[0].Saved.PromptNumber)
	require.Equal(t, cursor, records[0].View.LastSeq)
	require.Equal(t, "prior", records[0].View.Response.OrEmpty())

	// Act through restore, then read the parent-visible result and candidate diagnostics.
	svc := executionuc.New(repo, queries, nil, nil, nil, live.New(), nil)
	require.NoError(t, svc.Restore(t.Context()))
	views, err := queries.ReadSessions(t.Context(), "orch-1", view.LocalID)

	// Assert preparation was canceled without suggesting delivery or creating a new prompt.
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, execution.Canceled, views[0].Attempt)
	require.Equal(t, "prior", views[0].WaitResponse().OrEmpty())
	var uncertain bool
	require.NoError(t, writer.QueryRowContext(t.Context(), `SELECT json_extract(payload_json,'$.failure.uncertain')
 FROM session_events WHERE prompt_number=2 AND kind='submission_failed'`).Scan(&uncertain))
	require.False(t, uncertain)
	records, err = repo.ReadRecovery(t.Context())
	require.NoError(t, err)
	require.Empty(t, records)
}

func inputUpdate(view delegation.View) executionuc.TurnUpdate {
	view.Version.Revision++
	view.Attempt = execution.Dispatching
	return executionuc.TurnUpdate{
		ConsumeDelivery:   false,
		FailedAssignment:  mo.None[string](),
		View:              view,
		Event:             execution.InputSent,
		BackendID:         "",
		Prompt:            "",
		Assignment:        executionuc.AssignmentKeep,
		Progress:          execution.Progress{},
		Detail:            nil,
		SubmissionFailure: mo.None[execution.FailureError](),
		Binding:           executionuc.PreparedLaunch{},
		DriverState:       executionuc.DriverState{},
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
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		Agent:               config.Orchestrator,
		SessionID:           mo.Some(id),
		OrchestratorID:      mo.None[string](),
		Depth:               1,
		Origin:              delegation.Origin{},
	}
	change, err := service.Activate(
		t.Context(),
		mcp.WorkflowCaller{
			CallID:   mo.None[string](),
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
