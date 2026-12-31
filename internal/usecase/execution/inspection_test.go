//go:build !integration

package execution

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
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
		turnState := execution.State{
			StoppedBy:     mo.None[string](),
			CandidateStop: mo.None[string](),
			ID:            "sf-10",
			Status:        execution.Running,
			Version: execution.Version{
				Revision:  1,
				AttemptID: 1,
			},
			Attempt:      execution.Acknowledged,
			LastSeq:      1,
			HasRuntime:   false,
			Outcome:      mo.None[execution.Outcome](),
			Response:     mo.None[string](),
			Failure:      mo.None[execution.FailureError](),
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),
		}
		a, _, _ := newFaultActor(t, delegation.View{
			Delivered:          false,
			CandidateDelivered: false,
			ResultAttempt:      mo.None[int64](),

			State:       turnState,
			LocalID:     "sf-1",
			Agent:       "worker",
			Description: "plain handle",
		})
		a.startReply = nil
		a.saved.Request.Epoch = a.epoch
		handle := NewMockAgentHandle(ctrl)

		// Act on an obsolete worker completion before the current one.
		a.finishSubmit(t.Context(), workerResult{
			attemptID: a.view.Version.AttemptID,
			epoch:     a.epoch - 1,
			handle:    handle,
			released:  false,
			drained:   nil,
			err:       nil,
			closeErr:  nil,
		})

		// Assert an obsolete generation never becomes the actor's current handle.
		require.Nil(t, a.handle)

		// Act by finishing submission with the plain handle.
		a.finishSubmit(t.Context(), workerResult{
			attemptID: a.view.Version.AttemptID,
			epoch:     a.epoch,
			handle:    handle,
			released:  false,
			drained:   nil,
			err:       nil,
			closeErr:  nil,
		})

		// Assert no attach hint is published for the session.
		require.Same(t, handle, a.handle)
	})

	t.Run("AttachableHandle publishes and clears attach hint", func(t *testing.T) {
		t.Parallel()
		// Arrange an actor whose submitted handle implements both AgentHandle and AttachableHandle.
		ctrl := gomock.NewController(t)
		turnState := execution.State{
			StoppedBy:     mo.None[string](),
			CandidateStop: mo.None[string](),
			ID:            "sf-11",
			Status:        execution.Running,
			Version: execution.Version{
				Revision:  1,
				AttemptID: 1,
			},
			Attempt:      execution.Acknowledged,
			LastSeq:      1,
			HasRuntime:   false,
			Outcome:      mo.None[execution.Outcome](),
			Response:     mo.None[string](),
			Failure:      mo.None[execution.FailureError](),
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),
		}
		a, _, _ := newFaultActor(t, delegation.View{
			Delivered:          false,
			CandidateDelivered: false,
			ResultAttempt:      mo.None[int64](),

			State:       turnState,
			LocalID:     "sf-2",
			Agent:       "worker",
			Description: "attachable handle",
		})
		a.startReply = nil
		a.saved.Request.Epoch = a.epoch
		expected := execution.AttachHint{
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
			attemptID: a.view.Version.AttemptID,
			epoch:     a.epoch,
			handle:    handle,
			released:  false,
			drained:   nil,
			err:       nil,
			closeErr:  nil,
		})
		// Assert the hint was published before detaching.
		require.True(t, ctrl.Satisfied())

		// Act and assert detach removes the hint.
		publisher.EXPECT().SetAttachHint(a.view.ID, execution.AttachHint{})
		a.detach()
		require.True(t, ctrl.Satisfied())
	})
}
