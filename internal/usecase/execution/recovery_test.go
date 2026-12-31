//go:build !integration

package execution

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestCleanupKeepsUnacceptedStartPending preserves the first input for recovery after a failed terminal write.
func TestCleanupKeepsUnacceptedStartPending(t *testing.T) {
	t.Parallel()
	// Arrange an unaccepted reservation whose retained driver is unavailable during shutdown.
	repo := NewMockSessionRepository(gomock.NewController(t))
	service := New(repo, nil, nil, nil, nil, newPublisher(t), nil)
	record := RecoveryRecord{
		PendingRunID: mo.Some("run"),
		View: delegation.View{
			Delivered:          false,
			CandidateDelivered: false,
			ResultAttempt:      mo.None[int64](),

			State: execution.State{
				StoppedBy:     mo.None[string](),
				CandidateStop: mo.None[string](),
				ID:            "sf-1",
				Status:        execution.Starting,
				Version: execution.Version{
					Revision:  4,
					AttemptID: 1,
				},
				Attempt:      execution.Dispatching,
				LastSeq:      4,
				HasRuntime:   true,
				Outcome:      mo.None[execution.Outcome](),
				Response:     mo.None[string](),
				Failure:      mo.None[execution.FailureError](),
				ContextUsage: mo.None[execution.ContextUsage](),
				SessionUsage: mo.None[execution.SessionUsage](),
			},
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "task",
		},
		Saved:       SavedLaunch{},
		Runtime:     "retained",
		Interrupted: false,
		StartedAt:   time.Time{},
		IdleSince:   time.Time{},
		LaunchError: nil,
	}
	repo.EXPECT().ReadRecovery(gomock.Any()).Return([]RecoveryRecord{record}, nil)
	var cleanup TurnUpdate
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, u TurnUpdate, _ ...TurnUpdate) (int64, error) { cleanup = u; return 5, nil },
	)
	// Act by retrying the cold resource release after the actors have drained.
	err := service.Close(t.Context())
	// Assert the cleanup failure is journaled without settling the start or moving recovery to the next prompt.
	require.Error(t, err)
	require.Equal(t, execution.RuntimeReleaseFailed, cleanup.Event)
	require.Equal(t, execution.Starting, cleanup.View.Status)
	require.True(t, cleanup.View.Outcome.IsNone())
	require.True(t, cleanup.FailedAssignment.IsNone())
}

// TestRestoreUnobservableTurnCommitsBeforeReturning verifies that a startup caller cannot see an unfinished stdio turn.
func TestRestoreUnobservableTurnCommitsBeforeReturning(t *testing.T) {
	t.Parallel()
	// Arrange a committed accepted turn whose driver is unavailable.
	repo := NewMockSessionRepository(gomock.NewController(t))
	service := New(repo, nil, nil, nil, nil, newPublisher(t), nil)
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-8",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  13,
			AttemptID: 1,
		},
		Attempt:      execution.Dispatching,
		LastSeq:      13,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	view := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "accepted task",
	}
	started := time.Unix(100, 0)
	saved := SavedLaunch{
		Accepted: true,
		Request: LaunchRequest{
			ID:           view.ID,
			PhysicalCWD:  "/project",
			Agent:        view.Agent,
			Depth:        1,
			Epoch:        0,
			AttemptID:    0,
			BackendID:    "native",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		},
		Prepared:       PreparedLaunch{},
		Backend:        "local",
		Initiator:      "pi",
		GitCommonDir:   mo.None[string](),
		Model:          "",
		Thinking:       "",
		IdleTTLSeconds: 30,
		PromptNumber:   2,
		CleanupBlocked: false,
	}
	original := errors.New("saved launch diagnostic")
	record := RecoveryRecord{
		PendingRunID: mo.None[string](),
		View:         view,
		Saved:        saved,
		Runtime:      "",
		Interrupted:  false,
		StartedAt:    started,
		IdleSince:    started,
		LaunchError:  original,
	}
	repo.EXPECT().ReadRecovery(gomock.Any()).Return([]RecoveryRecord{record}, nil)
	var current, candidate TurnUpdate
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, update TurnUpdate, following ...TurnUpdate) (int64, error) {
			current, candidate = update, following[0]
			return view.LastSeq + 2, nil
		},
	)

	// Act by reconciling the durable record with no inherited process.
	err := service.Restore(t.Context())

	// Assert startup failed the original turn and recorded the candidate separately in the same commit.
	require.NoError(t, err)
	require.Equal(t, execution.TurnFinished, current.Event)
	require.Equal(t, AssignmentClearPending, current.Assignment)
	require.Equal(t, int64(2), current.PromptNumber)
	require.Equal(t, view.Version.Revision+1, current.View.Version.Revision)
	require.Equal(t, started, current.StartedAt)
	require.Equal(t, execution.Error, current.View.Status)
	require.Equal(t, execution.Failed, current.View.Outcome.OrEmpty())
	require.False(t, current.View.Failure.OrEmpty().Uncertain)
	require.ErrorContains(t, current.View.Failure.OrEmpty(), original.Error())
	require.ErrorIs(t, current.View.Failure.OrEmpty(), original)
	require.ErrorIs(t, candidate.SubmissionFailure.OrEmpty(), original)
	require.Equal(t, execution.SubmissionFailed, candidate.Event)
	require.Equal(t, execution.Uncertain, candidate.View.Attempt)
	require.Equal(t, AssignmentKeep, candidate.Assignment)
	require.Equal(t, int64(2), candidate.PromptNumber)
	require.Equal(t, int64(3), candidate.EventPromptNumber)
	require.Equal(t, view.Version.Revision+2, candidate.View.Version.Revision)
	require.True(t, candidate.SubmissionFailure.OrEmpty().Uncertain)
	require.Empty(t, service.resident)
}

// TestActivateRecoveredPublishesAttachHintOnlyForAttachableHandle checks recovery attach-hint handling.
func TestActivateRecoveredPublishesAttachHintOnlyForAttachableHandle(t *testing.T) {
	t.Parallel()
	t.Run("plain AgentHandle omits attach hint on recovery", func(t *testing.T) {
		t.Parallel()
		// Arrange a recovered actor whose handle implements only AgentHandle.
		ctrl := gomock.NewController(t)
		repo := NewMockSessionRepository(ctrl)
		service := New(repo, nil, nil, nil, nil, newPublisher(t), nil)
		turnState := execution.State{
			StoppedBy:     mo.None[string](),
			CandidateStop: mo.None[string](),
			ID:            "sf-12",
			Status:        execution.Suspended,
			Version: execution.Version{
				Revision:  4,
				AttemptID: 1,
			},
			Attempt:      execution.Acknowledged,
			LastSeq:      4,
			HasRuntime:   true,
			Outcome:      mo.Some(execution.Completed),
			Response:     mo.None[string](),
			Failure:      mo.None[execution.FailureError](),
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),
		}
		a := newActor(service, delegation.View{
			Delivered:          false,
			CandidateDelivered: false,
			ResultAttempt:      mo.None[int64](),

			State:       turnState,
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "recovered plain",
		})
		handle := NewMockAgentHandle(ctrl)
		handle.EXPECT().Close().Return(nil)
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any())
		repo.EXPECT().ReadRecovery(gomock.Any()).Return(nil, nil)
		activated := false

		// Act by activating the recovered handle, verifying hints, and shutting down the actor.
		a.activateRecovered(t.Context(), RecoveredHandle{
			Handle:           handle,
			Activate:         func(context.Context) { activated = true },
			Observations:     nil,
			LossProgress:     nil,
			InspectionFailed: false,
			Gone:             false,
			PaneScreen:       "",
			Exited:           false,
		})
		service.BeginShutdown()
		require.NoError(t, service.Close(t.Context()))

		// Assert Activate ran and no attach hint was published.
		require.True(t, activated)
	})

	t.Run("AttachableHandle publishes attach hint on recovery", func(t *testing.T) {
		t.Parallel()
		// Arrange a recovered actor whose handle implements AttachableHandle.
		ctrl := gomock.NewController(t)
		repo := NewMockSessionRepository(ctrl)
		publisher := NewMockLivePublisher(ctrl)
		service := New(repo, nil, nil, nil, nil, publisher, nil)
		turnState := execution.State{
			StoppedBy:     mo.None[string](),
			CandidateStop: mo.None[string](),
			ID:            "sf-13",
			Status:        execution.Suspended,
			Version: execution.Version{
				Revision:  4,
				AttemptID: 1,
			},
			Attempt:      execution.Acknowledged,
			LastSeq:      4,
			HasRuntime:   true,
			Outcome:      mo.Some(execution.Completed),
			Response:     mo.None[string](),
			Failure:      mo.None[execution.FailureError](),
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),
		}
		a := newActor(service, delegation.View{
			Delivered:          false,
			CandidateDelivered: false,
			ResultAttempt:      mo.None[int64](),

			State:       turnState,
			LocalID:     "sf-2",
			Agent:       "worker",
			Description: "recovered attachable",
		})
		expected := execution.AttachHint{
			SocketPath: "/tmp/tmux-rec.sock",
			PaneID:     "%9",
		}
		publisher.EXPECT().ExecutionCommitted(a.view.ID)
		gomock.InOrder(
			publisher.EXPECT().SetAttachHint(a.view.ID, expected),
			publisher.EXPECT().SetAttachHint(a.view.ID, execution.AttachHint{}).MinTimes(1),
		)
		attachable := NewMockAttachableHandle(ctrl)
		attachable.EXPECT().AttachHint().Return(expected)
		agentHandle := NewMockAgentHandle(ctrl)
		agentHandle.EXPECT().Close().Return(nil)
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any())
		repo.EXPECT().ReadRecovery(gomock.Any()).Return(nil, nil)
		handle := attachableMockHandle{
			MockAgentHandle:      agentHandle,
			MockAttachableHandle: attachable,
		}
		activated := false

		// Act by activating the recovered handle, verifying hints, and shutting down the actor.
		a.activateRecovered(t.Context(), RecoveredHandle{
			Handle:           handle,
			Activate:         func(context.Context) { activated = true },
			Observations:     nil,
			LossProgress:     nil,
			InspectionFailed: false,
			Gone:             false,
			PaneScreen:       "",
			Exited:           false,
		})
		service.BeginShutdown()
		require.NoError(t, service.Close(t.Context()))

		// Assert Activate ran, the attach hint was published, and shutdown cleared it.
		require.True(t, activated)
	})
}
