//go:build !integration

package session

import (
	"context"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestUnacceptedRelease checks a bound native ID cannot make an interrupted first submission resumable.
func TestUnacceptedRelease(t *testing.T) {
	t.Parallel()
	for _, reason := range []releaseReason{releaseStop, releaseShutdown} {
		t.Run(string(reason), func(t *testing.T) {
			t.Parallel()
			// Arrange an attempted submission with a native ID but no accepted input.
			a, repo, _ := newFaultActor(t, state.View{
				ID:          "sf-1",
				LocalID:     "sf-1",
				Agent:       "a",
				Description: "task",
				Status:      state.Starting,
				LastSeq:     3,
				HasRuntime:  false,
				Outcome:     mo.None[state.Outcome](),
				Response:    mo.None[string](),
				Failure:     mo.None[state.FailureError](),
			})
			a.saved.Request.BackendID = "native"
			repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Return(nil)
			// Act by releasing before acceptance.
			err := a.commitRelease(t.Context(), reason, nil, workerResult{})
			// Assert the actual terminal outcome survives without allowing continuation.
			require.NoError(t, err)
			require.Equal(t, state.Error, a.view.Status)
			if reason == releaseStop {
				require.Equal(t, state.Stopped, a.view.Outcome.OrEmpty())
			} else {
				require.Equal(t, state.Failed, a.view.Outcome.OrEmpty())
			}
		})
	}
}

// TestIdentifyReservation distinguishes retryable startup from a failed write and a committed acceptance.
func TestIdentifyReservation(t *testing.T) {
	t.Parallel()
	// Arrange a starting reservation with no committed input.
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	const id = "sf-7"
	actor := testActor()
	actor.Agent, actor.SessionID, actor.Depth = "worker", mo.Some(id), 1
	gomock.InOrder(
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, false, nil).Times(2),
		repo.EXPECT().ReadIdentity(gomock.Any(), id).Return(actor, true, nil),
		repo.EXPECT().ReadIdentity(gomock.Any(), "sf-8").Return(state.Identity{}, false, nil),
	)
	// Act before acceptance and then after a failed write with the same persisted state.
	_, pending := svc.Identify(t.Context(), actor.SessionID)
	var fault state.View
	fault.ID = id
	var failure state.FailureError
	failure.Message = "acceptance write failed"
	fault.Failure = mo.Some(failure)
	svc.publishFault(fault)
	_, failed := svc.Identify(t.Context(), actor.SessionID)
	// Assert only the pending call can retry, and operators retain the write cause.
	require.Error(t, pending)
	require.NotEqual(t, pending, failed)
	require.ErrorIs(t, failed, failure)
	// Act and assert: a later write fault does not invalidate an accepted identity.
	actual, err := svc.Identify(t.Context(), actor.SessionID)
	require.NoError(t, err)
	require.Equal(t, actor, actual)
	// Act and assert: an unknown ID cannot become an external caller.
	_, err = svc.Identify(t.Context(), mo.Some("sf-8"))
	require.Error(t, err)
	require.NotEqual(t, pending, err)
}

// TestPrivateObservations checks credential omission and masking before a recovered batch reaches storage.
func TestPrivateObservations(t *testing.T) {
	t.Parallel()
	// Arrange a structured observation with nested secrets and a tool result echoing credentials.
	a, repo, _ := newFaultActor(t, state.View{})
	a.view.Status = state.Running
	credential := "sfo_" + strings.Repeat("a", 64)
	owner := "sfo_" + strings.Repeat("b", 64)
	progress := state.Progress{
		Kind:    state.ToolCall,
		Text:    owner,
		Tool:    "subagent_start",
		ToolID:  "t",
		Subject: credential,
		Args: map[string]any{
			"orchestrator_token": credential,
			"nested":             []any{map[string]any{"orchestrator_token": owner, "task": "keep"}},
		},
		Failed: false,
	}
	var saved []TurnUpdate
	repo.EXPECT().
		CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, first TurnUpdate, rest ...TurnUpdate) error {
			saved = append(saved, first)
			saved = append(saved, rest...)
			return nil
		})
	// Act through the batch path shared with recovery.
	result := progress
	result.Kind = state.ToolResult
	err := a.commitObservation(t.Context(), []state.Progress{progress, result}, a.update(state.CheckpointSaved))
	// Assert no credential remains in arguments, labels or results.
	require.NoError(t, err)
	require.Len(t, saved, 2)
	for _, u := range saved {
		require.Equal(t, map[string]any{"nested": []any{map[string]any{"task": "keep"}}}, u.Progress.Args)
		require.NotContains(t, u.Progress.Text, owner)
		require.NotContains(t, u.Progress.Subject, credential)
	}
}

// TestMisplacedOwnerToken checks the lookup uses the original ID but the refusal omits the credential.
func TestMisplacedOwnerToken(t *testing.T) {
	t.Parallel()
	// Arrange an authenticated owner that confuses its owner token with an ID.
	credential := "sfo_" + strings.Repeat("a", 64)
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	repo.EXPECT().OrchestratorID(gomock.Any(), tokenVerifier("token"), mo.None[string]()).Return("owner", nil)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", credential).Return(nil, nil)

	// Act by looking up the misplaced credential.
	_, err := svc.Status(t.Context(), testCredentials("token"), credential)

	// Assert the rejection does not quote the credential.
	require.Error(t, err)
	require.NotContains(t, err.Error(), credential)
}

// testCredentials pairs an owner token with the external connection used in session tests.
func testCredentials(token string) mcp.Credentials {
	return mcp.Credentials{
		SessionID: mo.None[string](),
		Token:     token,
	}
}

// testActor is the external initiator.
func testActor() state.Identity {
	return state.Identity{
		Origin:    state.Origin{},
		Agent:     "orchestrator",
		Depth:     0,
		SessionID: mo.None[string](),
	}
}
