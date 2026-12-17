//go:build !integration

package session

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// attachableMockHandle combines generated mocks for handles that support optional terminal attachment.
type attachableMockHandle struct {
	*MockAgentHandle
	*MockAttachableHandle
}

// TestHistoryWakeupsCoalesceIndependently verifies neither slow readers nor unrelated sessions block the publisher.
func TestHistoryWakeupsCoalesceIndependently(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange two readers for one session and a reader for a different session.
		service := New(nil, nil, nil, nil, nil)
		first, closeFirst := service.SubscribeHistory("sf-1")
		second, closeSecond := service.SubscribeHistory("sf-1")
		unrelated, closeUnrelated := service.SubscribeHistory("sf-2")
		defer closeSecond()
		defer closeUnrelated()

		// Act by publishing many commits without reading from any subscriber.
		for range 100 {
			service.notify("sf-1")
		}

		// Assert each relevant subscriber has one wakeup and explicit release prevents future delivery.
		require.Len(t, first, 1)
		require.Len(t, second, 1)
		require.Empty(t, unrelated)
		<-first
		closeFirst()
		service.notify("sf-1")
		require.Empty(t, first)
		require.Len(t, second, 1)
	})
}

// TestFinishSubmitPublishesAttachHintOnlyForAttachableHandle checks submit attach-hint handling.
func TestFinishSubmitPublishesAttachHintOnlyForAttachableHandle(t *testing.T) {
	t.Parallel()
	t.Run("plain AgentHandle omits attach hint", func(t *testing.T) {
		t.Parallel()
		// Arrange an actor whose submitted handle implements only AgentHandle.
		ctrl := gomock.NewController(t)
		a, _, _ := newFaultActor(t, state.View{
			ID:          "sf-10",
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "plain handle",
			Status:      state.Running,
			LastSeq:     1,
			HasRuntime:  false,
			Outcome:     mo.None[state.Outcome](),
			Response:    mo.None[string](),
			Failure:     mo.None[state.FailureError](),
		})
		a.startReply = nil
		handle := NewMockAgentHandle(ctrl)

		// Act by finishing submission with the plain handle.
		a.finishSubmit(t.Context(), workerResult{
			epoch:    a.epoch,
			handle:   handle,
			released: false,
			drained:  nil,
			err:      nil,
			closeErr: nil,
		})

		// Assert no attach hint is published for the session.
		_, hints := a.manager.InspectLiveSessions()
		require.NotContains(t, hints, a.view.ID)
	})

	t.Run("AttachableHandle publishes and clears attach hint", func(t *testing.T) {
		t.Parallel()
		// Arrange an actor whose submitted handle implements both AgentHandle and AttachableHandle.
		ctrl := gomock.NewController(t)
		a, _, _ := newFaultActor(t, state.View{
			ID:          "sf-11",
			LocalID:     "sf-2",
			Agent:       "worker",
			Description: "attachable handle",
			Status:      state.Running,
			LastSeq:     1,
			HasRuntime:  false,
			Outcome:     mo.None[state.Outcome](),
			Response:    mo.None[string](),
			Failure:     mo.None[state.FailureError](),
		})
		a.startReply = nil
		expected := state.AttachHint{
			SocketPath: "/tmp/tmux.sock",
			PaneID:     "%3",
		}
		attachable := NewMockAttachableHandle(ctrl)
		attachable.EXPECT().AttachHint().Return(expected)
		handle := attachableMockHandle{
			MockAgentHandle:      NewMockAgentHandle(ctrl),
			MockAttachableHandle: attachable,
		}

		// Act by finishing submission and then detaching the actor.
		a.finishSubmit(t.Context(), workerResult{
			epoch:    a.epoch,
			handle:   handle,
			released: false,
			drained:  nil,
			err:      nil,
			closeErr: nil,
		})
		_, hints := a.manager.InspectLiveSessions()
		require.Equal(t, expected, hints[a.view.ID])

		a.detach()

		// Assert detach clears the published attach hint.
		_, hintsAfterDetach := a.manager.InspectLiveSessions()
		require.NotContains(t, hintsAfterDetach, a.view.ID)
	})
}

// TestRecordWorkflowEventNonResidentBroadcastsFleetAndHistory verifies mirrored workflow events on non-resident
// sessions wake both fleet change subscribers and per-session history subscribers when persistence succeeds.
func TestRecordWorkflowEventNonResidentBroadcastsFleetAndHistory(t *testing.T) {
	t.Parallel()
	event := workflow.Event{
		RunID:      "wf-1",
		WorkflowID: "coding",
		Revision:   1,
		Kind:       workflow.EventActivate,
		From:       mo.None[workflow.StageRef](),
		To: mo.Some(workflow.StageRef{
			ID:      "plan",
			Summary: "plan work",
		}),
		Ground:            mo.None[string](),
		Basis:             mo.None[string](),
		Reason:            mo.None[string](),
		SuccessorID:       mo.None[string](),
		SuccessorWorkflow: mo.None[string](),
		SuccessorStage:    mo.None[workflow.StageRef](),
		CreatedAt:         time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC),
	}

	t.Run("persisted event wakes fleet and session history", func(t *testing.T) {
		t.Parallel()
		// Arrange a non-resident session with fleet and per-session history subscribers.
		repo := NewMockSessionRepository(gomock.NewController(t))
		repo.EXPECT().AppendWorkflowEvent(gomock.Any(), "sf-1", event).Return(nil)
		service := New(repo, nil, nil, nil, nil)
		fleetWake := service.SubscribeChanges()
		historyWake, closeHistory := service.SubscribeHistory("sf-1")
		unrelatedWake, closeUnrelated := service.SubscribeHistory("sf-2")
		defer closeHistory()
		defer closeUnrelated()

		// Act by recording a workflow event on the non-resident session.
		service.RecordWorkflowEvent(t.Context(), "sf-1", event)

		// Assert fleet changes are broadcast and only the target session history is signaled.
		select {
		case <-fleetWake:
		default:
			require.FailNow(t, "expected fleet change wakeup to be closed")
		}
		require.Len(t, historyWake, 1)
		require.Empty(t, unrelatedWake)
	})

	t.Run("append error does not wake fleet or history", func(t *testing.T) {
		t.Parallel()
		// Arrange a repository failure when appending a workflow event to a non-resident session.
		repo := NewMockSessionRepository(gomock.NewController(t))
		repo.EXPECT().AppendWorkflowEvent(gomock.Any(), "sf-1", event).Return(errors.New("write failed"))
		service := New(repo, nil, nil, nil, nil)
		fleetWake := service.SubscribeChanges()
		historyWake, closeHistory := service.SubscribeHistory("sf-1")
		defer closeHistory()

		// Act by attempting to record the workflow event.
		service.RecordWorkflowEvent(t.Context(), "sf-1", event)

		// Assert neither fleet nor history subscribers are woken on error.
		select {
		case <-fleetWake:
			require.FailNow(t, "unexpected fleet change wakeup on append error")
		default:
		}
		require.Empty(t, historyWake)
	})
}
