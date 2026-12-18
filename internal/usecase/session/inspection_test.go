//go:build !integration

package session

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	state "github.com/n-r-w/subfleet/internal/domain/session"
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
