//go:build !integration

package execution

import (
	"context"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestUnacceptedRelease checks a bound native ID cannot make an interrupted first submission resumable.
func TestUnacceptedRelease(t *testing.T) {
	t.Parallel()
	for _, reason := range []releaseReason{releaseStop, releaseShutdown} {
		t.Run(string(reason), func(t *testing.T) {
			t.Parallel()
			// Arrange an attempted submission with a native ID but no accepted input.
			turnState := execution.State{
				StoppedBy:     mo.None[string](),
				CandidateStop: mo.None[string](),
				ID:            "sf-1",
				Status:        execution.Starting,
				Version: execution.Version{
					Revision:  3,
					AttemptID: 1,
				},
				Attempt:      execution.Preparing,
				LastSeq:      3,
				HasRuntime:   false,
				Outcome:      mo.None[execution.Outcome](),
				Response:     mo.None[string](),
				Failure:      mo.None[execution.FailureError](),
				ContextUsage: mo.None[execution.ContextUsage](),
				SessionUsage: mo.None[execution.SessionUsage](),
			}
			a, repo, _ := newFaultActor(t, delegation.View{
				Delivered:          false,
				CandidateDelivered: false,
				ResultAttempt:      mo.None[int64](),

				State:       turnState,
				LocalID:     "sf-1",
				Agent:       "a",
				Description: "task",
			})
			a.saved.Request.BackendID = "native"
			repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any())
			// Act by releasing before acceptance.
			err := a.commitRelease(t.Context(), reason, nil, workerResult{})
			// Assert the actual terminal outcome survives without allowing continuation.
			require.NoError(t, err)
			require.Equal(t, execution.Error, a.view.Status)
			if reason == releaseStop {
				require.Equal(t, execution.Stopped, a.view.Outcome.OrEmpty())
			} else {
				require.Equal(t, execution.Failed, a.view.Outcome.OrEmpty())
			}
		})
	}
}

// TestToolObservations checks that the entire recovered batch reaches storage unchanged.
func TestToolObservations(t *testing.T) {
	t.Parallel()
	// Arrange a structured observation with nested secrets and a tool result echoing credentials.
	a, repo, _ := newFaultActor(t, delegation.View{})
	a.view.Status = execution.Running
	credential := "sfo_" + strings.Repeat("a", 64)
	owner := "sfo_" + strings.Repeat("b", 64)
	progress := execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  "",
		ToolOutput:  "",
		Kind:        execution.ToolCall,
		Text:        owner,
		Tool:        "subagent_start-" + owner,
		ToolID:      "t-" + credential,
		Subject:     credential,
		Args: map[string]any{
			"orchestrator_token": credential,
			credential:           owner,
			"nested":             []any{map[string]any{"orchestrator_token": owner, "task": "keep"}},
		},
		Failed: false,
	}
	var saved []TurnUpdate
	repo.EXPECT().
		CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, first TurnUpdate, rest ...TurnUpdate) (int64, error) {
			saved = append(saved, first)
			saved = append(saved, rest...)
			return 2, nil
		})
	// Act through the batch path shared with recovery.
	result := progress
	result.Kind = execution.ToolResult
	err := a.commitObservation(t.Context(), []execution.Progress{progress, result}, a.update(execution.CheckpointSaved))
	// Assert both updates retain labels, nested fields, values and original result text.
	require.NoError(t, err)
	require.Len(t, saved, 2)
	require.Equal(t, progress, saved[0].Progress)
	require.Equal(t, result, saved[1].Progress)
	require.Equal(t, credential, saved[0].Progress.Args["orchestrator_token"])
	require.Equal(t, owner, saved[0].Progress.Args[credential])
	nested := []any{map[string]any{"orchestrator_token": owner, "task": "keep"}}
	require.Equal(t, nested, saved[0].Progress.Args["nested"])
}

// testActor is the external initiator.
func testActor() delegation.Identity {
	return delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		Origin:              delegation.Origin{},
		Agent:               "orchestrator",
		Depth:               0,
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.None[string](),
	}
}
