//go:build integration

package execution_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	api "github.com/n-r-w/subfleet/api/operator"
	controller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestFollowupWriteFault distinguishes a live follow-up from a failed send over a settled turn.
func TestFollowupWriteFault(t *testing.T) {
	t.Parallel()
	// Arrange a completed turn and a cold follow-up that cannot commit its input barrier.
	db, writer := openStores(t)
	repo := store.New(db, nil)
	queries := inspection.New(db.Reader)
	observations := live.New()
	parent := status.New(queries, observations, nil, time.Now)
	monitor := webmonitor.New(queries, observations, nil, nil, "")
	ops := operator.New(queries, observations, nil, nil, nil, nil)
	handler := controller.New("80", "/mcp", http.NotFoundHandler(), nil, ops, nil, nil, nil)
	done, _ := answerFirstPrompt(t, repo, reserveSession(t, repo), mo.None[string]())
	candidate := done.View
	candidate.State = candidate.Admit()
	require.NoError(t, repo.AdmitAttempt(t.Context(), candidate.State, 2, mo.None[string]()))
	_, err := writer.ExecContext(t.Context(), `CREATE TRIGGER reject_input BEFORE UPDATE ON execution_attempts
 BEGIN SELECT RAISE(ABORT,'input rejected'); END`)
	require.NoError(t, err)
	input := inputUpdate(candidate)
	input.EventPromptNumber = 2
	_, writeErr := repo.CommitTurn(t.Context(), input)
	require.ErrorContains(t, writeErr, "input rejected")
	fault := candidate
	fault.State = fault.WithWriteFault(candidate.Attempt.Failure("storage_write_failed", writeErr))
	stale := fault
	stale.Version.Revision--
	observations.PublishFault(stale)

	// Act by publishing the matching fault only after wait has observed the pending attempt.
	var settled []int
	wait, err := parent.Wait(t.Context(), "orch-1", mcp.WaitRequest{
		LocalIDs: []string{candidate.LocalID},
		Any:      false,
		Timeout:  time.Second,
	}, func(ctx context.Context, progress mcp.WaitProgress) {
		require.NoError(t, ctx.Err())
		settled = append(settled, progress.Settled)
		if progress.Settled == 0 {
			observations.PublishFault(fault)
		}
	})
	// Assert only the matching fault ends the wait, restoring the last accepted result.
	require.NoError(t, err)
	require.Equal(t, []int{0, 1}, settled)
	require.Len(t, wait.Results, 1)
	assert.Equal(t, mo.Some(execution.Completed), wait.Results[0].Outcome)
	assert.Equal(t, done.View.Response, wait.Results[0].WaitResponse())
	assert.Equal(t, mo.Some(done.View.Version.AttemptID), wait.Results[0].ResultAttempt)
	assert.True(t, wait.Results[0].Failure.IsNone())

	// Act through status at that same execution version.
	views, err := parent.Status(t.Context(), "orch-1", candidate.LocalID)
	// Assert current status exposes the failed send and its diagnostic, not the old answer.
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, execution.Error, views[0].Status)
	assert.Equal(t, mo.Some(execution.Failed), views[0].Outcome)
	assert.True(t, views[0].Response.IsNone())
	assert.Equal(t, fault.Failure, views[0].Failure)

	// Act through the Operator handler, including its response mapper.
	response, err := handler.GetSessions(t.Context(), api.GetSessionsRequestObject{})
	// Assert the separate diagnostic is present without replaying the previous answer.
	require.NoError(t, err)
	listing := response.(api.GetSessions200JSONResponse)
	require.Len(t, listing.Sessions, 1)
	session := listing.Sessions[0]
	assert.Equal(t, api.Error, session.Status)
	assert.Equal(t, new(api.SessionOutcomeFailed), session.Outcome)
	assert.Nil(t, session.Response)
	assert.Nil(t, session.Failure)
	require.NotNil(t, session.WriteFault)
	assert.Equal(t, writeErr.Error(), session.WriteFault.Message)

	// Act through detail and the project status filter using the same snapshot.
	detail, err := monitor.GetSessionDetail(t.Context(), candidate.ID)
	require.NoError(t, err)
	page, err := monitor.ListProjectSessions(t.Context(), web.ProjectSessionsQuery{
		ProjectKey: detail.ProjectKey,
		Status:     mo.Some(execution.Error),
		Role:       mo.None[string](),
		Query:      mo.None[string](),
		Limit:      1,
		Offset:     0,
	})
	// Assert the failed follow-up and the historical completion remain distinct.
	require.NoError(t, err)
	require.Len(t, page.Sessions, 1)
	assert.Zero(t, page.Summary.Active)
	assert.EqualValues(t, 1, page.Summary.Faulted)
	assert.Equal(t, detail.Session.Summary, page.Sessions[0])
	assert.Equal(t, mo.Some(execution.Failed), detail.Session.Summary.Outcome)
	assert.Equal(t, fault.Failure, detail.Session.Summary.WriteFault)
	assert.True(t, detail.Session.Summary.Failure.IsNone())
	assert.True(t, detail.Session.Response.IsNone())
	assert.Equal(t, mo.Some(execution.Completed), detail.History[len(detail.History)-1].Outcome)
}

// TestCurrentAttemptSelection compares SQL selection with the current view before paging.
func TestCurrentAttemptSelection(t *testing.T) {
	t.Parallel()
	// Arrange an old follow-up and newer inactive sessions in its own and another group.
	db, writer := openStores(t)
	repo := store.New(db, nil)
	queries := inspection.New(db.Reader)
	observations := live.New()
	monitor := webmonitor.New(queries, observations, nil, nil, "")
	ops := operator.New(queries, observations, nil, nil, nil, nil)
	done, _ := answerFirstPrompt(t, repo, reserveSession(t, repo), mo.Some("retained"))
	candidate := done.View
	candidate.State = candidate.Admit()
	require.NoError(t, repo.AdmitAttempt(t.Context(), candidate.State, 2, mo.None[string]()))
	const git = "/physical/.git"
	seedOperatorSession(t, writer, "neighbor", "pi", "/physical", execution.Idle, time.Unix(200, 0))
	seedOrchestrator(t, writer, "other", mo.None[string]())
	seedOperatorSession(t, writer, "newest", "pi", "/physical", execution.Idle, time.Unix(300, 0))
	_, err := writer.ExecContext(t.Context(), `UPDATE sessions SET git_common_dir=?,
 orchestrator_id=CASE WHEN id='newest' THEN 'other' ELSE orchestrator_id END`, git)
	require.NoError(t, err)
	stale := candidate
	stale.Version.AttemptID--
	stale.Status = execution.Error
	observations.PublishFault(stale)
	selection := controller.SessionSelection{
		Initiator:    mo.None[string](),
		Project:      mo.None[string](),
		GitCommonDir: mo.Some(git),
	}

	// Act with a stale fault and a page size of one orchestrator group.
	projects, err := monitor.ListProjects(t.Context())
	require.NoError(t, err)
	require.Len(t, projects, 1)
	query := web.ProjectSessionsQuery{
		ProjectKey: projects[0].Key,
		Status:     mo.None[execution.Status](),
		Role:       mo.None[string](),
		Query:      mo.None[string](),
		Limit:      1,
		Offset:     0,
	}
	first, err := monitor.ListProjectSessions(t.Context(), query)
	// Assert both group selection and ordering within the group prioritize the pending attempt.
	require.NoError(t, err)
	assert.EqualValues(t, 1, projects[0].ActiveCount)
	assert.True(t, first.HasMore)
	require.Len(t, first.Sessions, 2)
	assert.Equal(t, candidate.ID, first.Sessions[0].ID)
	assert.Equal(t, candidate.Current().Status, first.Sessions[0].Status)

	// Act through the scoped Operator selection before and after the matching fault.
	active, err := ops.ListSessions(t.Context(), selection)
	require.NoError(t, err)
	fault := candidate
	fault.Status = execution.Error
	observations.PublishFault(fault)
	inactive, err := ops.ListSessions(t.Context(), selection)
	// Assert only the active version bypasses the inactive window.
	require.NoError(t, err)
	require.Len(t, active.Sessions, 1)
	assert.Equal(t, candidate.Current().Status, active.Sessions[0].View.Status)
	assert.Empty(t, inactive.Sessions)
	observations.ExecutionCommitted(candidate.ID)

	// Arrange each durable disposition over the same earlier answer.
	for _, test := range []struct {
		phase  execution.Attempt
		result mo.Option[int64]
	}{
		{phase: execution.Preparing, result: mo.None[int64]()},
		{phase: execution.Dispatching, result: mo.None[int64]()},
		{phase: execution.Queued, result: mo.None[int64]()},
		{phase: execution.Canceled, result: mo.Some(candidate.Version.AttemptID)},
		{phase: execution.Refused, result: mo.Some(done.View.Version.AttemptID)},
	} {
		phase := test.phase
		stopped := mo.TupleToOption("user", phase == execution.Canceled)
		_, updateErr := writer.ExecContext(t.Context(), `UPDATE execution_attempts SET phase=?, stopped_by=?
 WHERE session_id=? AND attempt_id=?`, phase, stopped, candidate.ID, candidate.Version.AttemptID)
		require.NoError(t, updateErr)
		views, readErr := queries.ReadSessions(t.Context(), "orch-1", candidate.LocalID)
		require.NoError(t, readErr)
		require.Len(t, views, 1)
		current := views[0].Current()
		// Assert admission still fences B, even when A owns the visible result.
		assert.Equal(t, candidate.Version, current.Version)
		assert.Equal(t, test.result, current.ResultAttempt, phase)
		// Act with both filters and read the matching task snapshot.
		query.Status = mo.Some(execution.Starting)
		starting, pageErr := monitor.ListProjectSessions(t.Context(), query)
		require.NoError(t, pageErr)
		query.Status = mo.Some(execution.Idle)
		idle, pageErr := monitor.ListProjectSessions(t.Context(), query)
		require.NoError(t, pageErr)
		task, taskErr := monitor.GetTask(
			t.Context(),
			web.TaskQuery{
				ID:     "orch-1",
				Limit:  1,
				Before: mo.None[int64](),
			},
		)
		// Assert counts and filter membership agree with the domain decision before LIMIT.
		require.NoError(t, taskErr)
		want := 0
		if current.Status == execution.Starting {
			want = 1
			require.Len(t, starting.Sessions, 1)
			assert.Equal(t, candidate.ID, starting.Sessions[0].ID)
		}
		assert.EqualValues(t, want, starting.TotalMatching)
		assert.EqualValues(t, want, starting.TotalGroups)
		assert.EqualValues(t, 3-want, idle.TotalMatching)
		assert.EqualValues(t, want, idle.Summary.Active)
		assert.Equal(t, want, task.Task.ActiveCount, phase)
	}
}
