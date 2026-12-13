//go:build !integration

package session

import (
	"testing"
	"testing/synctest"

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
