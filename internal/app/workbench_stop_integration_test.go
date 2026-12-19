//go:build integration

package app

import (
	"context"
	"testing"
	"time"

	"github.com/samber/mo"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

func checkStop(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	id, dir, scenario string,
	open fixtureOpen,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	preview := func(session *string) *operator.WebStopScope {
		r, e := c.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{SessionId: session})
		require.NoError(t, e)
		require.NotNil(t, r.JSON200, string(r.Body))
		return r.JSON200
	}
	// Arrange a busy root and retain its initial review.
	scope := preview(nil)
	require.True(t, scope.Available)
	require.Zero(t, scope.Descendants)
	request := operator.WebStop{
		OperationId: "stop",
		TaskId:      id,
		SessionId:   nil,
		ScopeToken:  scope.ScopeToken,
	}
	if scenario == "branch" || scenario == "idle-branch" {
		session := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
		defer func() { _ = session.Close() }()
		for range 2 {
			callMCPTool(
				t,
				ctx,
				session,
				"subagent_start",
				map[string]any{
					"orchestrator_token": "managed",
					"subagent":           "worker",
					"cwd":                dir,
					"description":        "Child",
					"prompt":             "hold-for-operator",
				},
			)
		}
		// Act with stale confirmation after a reservation wins admission.
		stale, e := c.StopWorkWithResponse(ctx, request)
		require.NoError(t, e)
		require.NotNil(t, stale.JSON409, string(stale.Body))
		require.EqualValues(t, 2, stale.JSON409.Scope.Descendants)
		if scenario == "idle-branch" {
			// Act after the root settles naturally, leaving only children.
			event := uc.NewSettlementEvent(open.request.Request.Epoch, execution.Settlement{
				Response:     "done",
				Failure:      nil,
				Stopped:      false,
				NonResumable: false,
			}).ForAttempt(1)
			event.Ack = make(chan error, 1)
			require.NoError(t, event.Publish(ctx, open.events))
			require.True(t, preview(nil).Available)
			request.ScopeToken = stale.JSON409.Scope.ScopeToken
			accepted, err := c.StopWorkWithResponse(ctx, request)
			require.NoError(t, err)
			require.NotNil(t, accepted.JSON202)
			awaitStop(t, ctx, c, "stop", 2, false)
			// Assert the idle parent's binding and answer remain usable.
			require.True(t, snapshot().Chat.CanSend)
			require.Equal(t, operator.WebSessionOutcomeCompleted, *snapshot().Chat.Outcome)
			callMCPTool(t, ctx, session, "subagent_status", map[string]any{"orchestrator_token": "managed"})
			return
		}
		// Assert the old review did nothing; stop only one child and compare with its sibling.
		var target string
		for _, s := range snapshot().Sessions {
			require.Nil(t, s.Outcome)
			if s.LocalId == "sf-1" {
				target = s.Id
			}
		}
		require.NotEmpty(t, target)
		request.SessionId = &target
		request.ScopeToken = preview(&target).ScopeToken
		confirmStop(t, ctx, c, request, false)
		args := map[string]any{"orchestrator_token": "managed", "session_ids": []string{"sf-1"}}
		result := callMCPTool(t, ctx, session, "subagent_wait", args)
		require.Equal(t, "user", result["results"].([]any)[0].(map[string]any)["stopped_by"])
		require.EqualValues(t, 1, preview(nil).Descendants)
		callMCPTool(
			t,
			ctx,
			session,
			"subagent_stop",
			map[string]any{"orchestrator_token": "managed", "session_id": "sf-2"},
		)
		for i, who := range []string{"user", "parent"} {
			status := callMCPTool(
				t,
				ctx,
				session,
				"subagent_status",
				map[string]any{"orchestrator_token": "managed", "session_id": []string{"sf-1", "sf-2"}[i]},
			)
			require.Equal(t, who, status["sessions"].([]any)[0].(map[string]any)["stopped_by"])
		}
		return
	}
	queued, e := upload.QueueMessage(ctx, t, c, id, operator.WebQueuedMessage{
		OperationId: "queue",
		Text:        "later",
	})
	require.NoError(t, e)
	require.NotNil(t, queued.JSON202)
	// Act while a submission worker is blocked.
	confirmStop(t, ctx, c, request, scenario == "stop-error")
	// Assert no claim even for a natural answer returned in the drain.
	view := snapshot().Chat
	require.True(t, view.Controls.Paused)
	require.Len(t, view.Controls.Queue, 1)
	if scenario == "drain" {
		require.Equal(t, operator.WebSessionOutcomeCompleted, *view.Outcome)
		require.Nil(t, view.StoppedBy)
	} else if scenario == "stop" {
		require.Equal(t, operator.WebSessionOutcomeStopped, *view.Outcome)
		require.Equal(t, "user", *view.StoppedBy)
	}
	require.False(t, preview(nil).Available)
}

func checkStopFence(
	t *testing.T,
	ctx context.Context,
	daemon *Service,
	id, dir string,
	open fixtureOpen,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	session := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
	defer func() { _ = session.Close() }()
	callMCPTool(
		t,
		ctx,
		session,
		"subagent_start",
		map[string]any{
			"orchestrator_token": "managed",
			"subagent":           "worker",
			"cwd":                dir,
			"description":        "Child",
			"prompt":             "hold-for-operator",
		},
	)
	target := snapshot().Sessions[0].Id
	// Act at the admission boundary with overlapping child and root operations.
	for _, op := range []struct{ name, session string }{{"child-stop", target}, {"root-stop", ""}} {
		scope, err := daemon.executor.InspectBranch(ctx, branch.Target{
			Task:    id,
			Session: op.session,
		})
		require.NoError(t, err)
		_, fresh, err := daemon.executor.Fence(ctx, chat.Intent{
			ID:     op.name,
			Kind:   branch.Stop,
			Target: scope.Target.ID(),
			Digest: "reviewed",
		}, scope)
		require.NoError(t, err)
		require.Len(t, fresh.Members, 1)
	}
	// Assert every new effect is denied, independent of timer and worker cancellation.
	repo := executionrepo.New(daemon.db, nil)
	require.ErrorIs(t, repo.ReserveLaunch(ctx, "new", id, "late child"), branch.ErrFenced)
	require.ErrorIs(
		t,
		repo.AdmitAttempt(ctx, execution.Reserve(target).Admit(), 2, mo.None[string]()),
		branch.ErrFenced,
	)
	require.ErrorIs(
		t,
		uc.NewBarrierEvent(uc.RetryInput, open.request.Request.Epoch).ForAttempt(1).Publish(ctx, open.events),
		uc.ErrStaleHandle,
	)
	v := snapshot().Chat
	require.True(t, *v.Stopping)
	require.False(t, v.Controls.CanQueue)
	var retry uc.TurnUpdate
	retry.Event = execution.InputSent
	retry.View.ID = target
	_, retryErr := repo.CommitTurn(ctx, retry)
	require.ErrorIs(t, retryErr, branch.ErrFenced)
}

func checkFollowupStop(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	id, dir string,
	open fixtureOpen,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange an accepted first answer and a follow-up blocked before native acknowledgement.
	session := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
	defer func() { _ = session.Close() }()
	callMCPTool(
		t,
		ctx,
		session,
		"subagent_start",
		map[string]any{
			"orchestrator_token": "managed",
			"subagent":           "worker",
			"cwd":                dir,
			"description":        "Child",
			"prompt":             "first",
		},
	)
	args := map[string]any{"orchestrator_token": "managed", "session_ids": []string{"sf-1"}}
	result := callMCPTool(t, ctx, session, "subagent_wait", args)
	require.Equal(t, "fake reply", result["results"].([]any)[0].(map[string]any)["response"])
	target := snapshot().Sessions[0].Id
	sent := make(chan bool, 1)
	go func() {
		//nolint:exhaustruct_v5 // Leave optional SDK request metadata at the default.
		response, err := session.CallTool(
			ctx,
			&mcp.CallToolParams{
				Name: "subagent_send",
				Arguments: map[string]any{
					"orchestrator_token": "managed",
					"session_id":         "sf-1",
					"message":            "hold-before-ack",
				},
			},
		)
		sent <- err == nil && response.IsError
	}()
	// Act when the unaccepted follow-up is the current parent-visible attempt.
	var token string
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		scope, e := c.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{SessionId: &target})
		require.NoError(check, e)
		require.True(check, scope.JSON200.Available)
		token = scope.JSON200.ScopeToken
	}, 3*time.Second, 10*time.Millisecond)
	pending := snapshot()
	require.Nil(t, pending.Sessions[0].Outcome)
	require.Equal(t, 1, pending.Task.ActiveCount)
	confirmStop(t, ctx, c, operator.WebStop{
		OperationId: "stop-pending",
		TaskId:      id,
		SessionId:   &target,
		ScopeToken:  token,
	}, false)
	// Assert B's disposition shadows A, without turning B into an accepted instruction.
	require.True(t, <-sent)
	result = callMCPTool(t, ctx, session, "subagent_wait", args)
	require.Equal(t, "user", result["results"].([]any)[0].(map[string]any)["stopped_by"])
	require.Zero(t, snapshot().Task.ActiveCount)
	detail, err := c.GetSessionDetailWithResponse(ctx, target)
	require.NoError(t, err)
	require.NotNil(t, detail.JSON200)
	require.Equal(t, new(operator.WebSessionOutcomeStopped), detail.JSON200.Session.Outcome)
	require.Equal(t, new("user"), detail.JSON200.Session.StoppedBy)
	require.Nil(t, detail.JSON200.Session.Response)
}

func confirmStop(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	request operator.WebStop,
	failed bool,
) {
	t.Helper()
	admitted, e := c.StopWorkWithResponse(ctx, request)
	require.NoError(t, e)
	require.NotNil(t, admitted.JSON202, string(admitted.Body))
	// Assert a lost-response retry reconciles without a second interrupt.
	replay, e := c.StopWorkWithResponse(ctx, request)
	require.NoError(t, e)
	require.NotNil(t, replay.JSON202, string(replay.Body))
	awaitStop(t, ctx, c, request.OperationId, 1, failed)
}

func awaitStop(t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id string, count int, failed bool) {
	t.Helper()
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		progress, err := c.GetOperationWithResponse(ctx, id)
		require.NoError(check, err)
		require.NotNil(check, progress.JSON200)
		require.NotNil(check, progress.JSON200.Members)
		require.Len(check, *progress.JSON200.Members, count)
		if failed {
			require.Equal(check, "failed", progress.JSON200.Disposition)
			require.Contains(check, *(*progress.JSON200.Members)[0].Error, "interrupt refused")
		} else {
			require.Equal(check, "completed", progress.JSON200.Disposition)
		}
	}, 3*time.Second, 10*time.Millisecond)
}
