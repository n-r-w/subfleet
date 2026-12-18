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
			Revision:    1,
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
		require.Same(t, handle, a.handle)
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
			Revision:    1,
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

		publisher := NewMockLivePublisher(ctrl)
		a.manager.live = publisher
		publisher.EXPECT().SetAttachHint(a.view.ID, expected)
		// Act by finishing submission and then detaching the actor.
		a.finishSubmit(t.Context(), workerResult{
			epoch:    a.epoch,
			handle:   handle,
			released: false,
			drained:  nil,
			err:      nil,
			closeErr: nil,
		})
		// Assert the hint was published before detaching.
		require.True(t, ctrl.Satisfied())

		// Act and assert detach removes the hint.
		publisher.EXPECT().SetAttachHint(a.view.ID, state.AttachHint{})
		a.detach()
		require.True(t, ctrl.Satisfied())
	})
}

// TestRecordWorkflowEventPublishesAfterCommit checks publication on both journal paths.
func TestRecordWorkflowEventPublishesAfterCommit(t *testing.T) {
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

	t.Run("persisted event publishes a workflow change", func(t *testing.T) {
		t.Parallel()
		// Arrange a non-resident session with a live publisher.
		repo := NewMockSessionRepository(gomock.NewController(t))
		repo.EXPECT().AppendWorkflowEvent(gomock.Any(), "sf-1", event, false).Return(nil)
		publisher := NewMockLivePublisher(gomock.NewController(t))
		service := New(repo, nil, nil, nil, publisher, nil)
		// Assert only a workflow commit is published.
		publisher.EXPECT().WorkflowCommitted("sf-1")
		// Act through the non-resident path.
		service.RecordWorkflowEvent(t.Context(), "sf-1", event)
	})

	t.Run("resident workflow change preserves an execution fault", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			// Arrange a resident actor pinned by an execution write fault.
			repo := NewMockSessionRepository(gomock.NewController(t))
			publisher := NewMockLivePublisher(gomock.NewController(t))
			service := New(repo, nil, nil, nil, publisher, nil)
			view := state.View{
				ID:          "sf-1",
				LocalID:     "sf-1",
				Agent:       "worker",
				Description: "fault",
				Status:      state.Error,
				Revision:    3,
				LastSeq:     5,
				HasRuntime:  false,
				Outcome:     mo.Some(state.Failed),
				Response:    mo.None[string](),
				Failure: mo.Some(state.FailureError{
					Code:           codeStorage,
					Cause:          errors.New("write failed"),
					Uncertain:      false,
					MayHaveEffects: false,
				}),
			}
			publisher.EXPECT().WorkflowCommitted(view.ID)
			publisher.EXPECT().SetAttachHint(view.ID, state.AttachHint{}).AnyTimes()
			a := newActor(service, view)
			service.resident[view.ID] = a
			service.actors.Add(1)
			go a.run(t.Context())
			repo.EXPECT().AppendWorkflowEvent(gomock.Any(), view.ID, event, true).Return(nil)

			// Act through the resident mailbox.
			service.RecordWorkflowEvent(t.Context(), view.ID, event)
			close(service.shutdown)

			// Assert only the history changed.
			service.actors.Wait()
			require.Equal(t, view, a.view)
		})
	})

	t.Run("append error does not wake fleet or history", func(t *testing.T) {
		t.Parallel()
		// Arrange a repository failure when appending a workflow event to a non-resident session.
		repo := NewMockSessionRepository(gomock.NewController(t))
		repo.EXPECT().AppendWorkflowEvent(gomock.Any(), "sf-1", event, false).Return(errors.New("write failed"))
		service := New(repo, nil, nil, nil, NewMockLivePublisher(gomock.NewController(t)), nil)
		// Act and assert no notification reaches the publisher.
		service.RecordWorkflowEvent(t.Context(), "sf-1", event)
	})
}
