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

// TestPrivateObservations checks credential omission and masking before a recovered batch reaches storage.
func TestPrivateObservations(t *testing.T) {
	t.Parallel()
	// Arrange a structured observation with nested secrets and a tool result echoing credentials.
	a, repo, _ := newFaultActor(t, state.View{})
	a.view.Status = state.Running
	proof := "sfs_" + strings.Repeat("a", 64)
	owner := "sfo_" + strings.Repeat("b", 64)
	progress := state.Progress{
		Kind:    state.ToolCall,
		Text:    owner,
		Tool:    "subagent_start",
		ToolID:  "t",
		Subject: proof,
		Args: map[string]any{
			"session_token": proof,
			"nested":        []any{map[string]any{"orchestrator_token": owner, "task": "keep"}},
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
	// Assert neither credential remains in arguments, labels or results.
	require.NoError(t, err)
	require.Len(t, saved, 2)
	for _, u := range saved {
		require.Equal(t, map[string]any{"nested": []any{map[string]any{"task": "keep"}}}, u.Progress.Args)
		require.NotContains(t, u.Progress.Text, owner)
		require.NotContains(t, u.Progress.Subject, proof)
	}
}

// TestMisplacedSessionProof checks the lookup uses the original ID but the refusal omits the proof.
func TestMisplacedSessionProof(t *testing.T) {
	t.Parallel()
	// Arrange an authenticated owner that confuses its session proof with an ID.
	proof := "sfs_" + strings.Repeat("a", 64)
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	repo.EXPECT().OrchestratorID(gomock.Any(), tokenVerifier("token"), testActor()).Return("owner", nil)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", proof).Return(nil, nil)

	// Act by looking up the misplaced proof.
	_, err := svc.Status(t.Context(), testCredentials("token"), proof)

	// Assert the rejection does not quote the credential.
	require.Error(t, err)
	require.NotContains(t, err.Error(), proof)
}

// testCredentials pairs an owner token with the main registration used in session tests.
func testCredentials(token string) mcp.Credentials {
	return mcp.Credentials{
		Access: state.Access{
			Registration: state.Registration{
				Name:      "reader",
				Delegated: false,
			},
			SessionToken: mo.None[string](),
		},
		Token: token,
	}
}

// testActor is the expected direct identity for the reader registration.
func testActor() state.Identity {
	return state.Identity{
		Origin:    state.Origin{},
		Agent:     "reader",
		Depth:     0,
		SessionID: mo.None[string](),
	}
}
