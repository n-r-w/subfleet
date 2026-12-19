//go:build !integration

package chat

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestSendReadiness distinguishes recoverable sends from controls requiring a live idle handle.
func TestSendReadiness(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status                                string
		blocked, stopping, active, send, idle bool
	}{
		{Ready, false, false, false, true, true},
		{Released, false, false, false, true, false},
		{Released, true, false, false, false, false},
		{Failed, false, false, false, false, false},
		{Starting, false, false, false, false, false},
		{Working, false, false, false, false, false},
		{Ready, false, true, false, false, false},
		{Released, false, true, false, false, false},
		{Ready, false, false, true, false, false},
		{Released, false, false, true, false, false},
	} {
		// Arrange a held message and a matching model selection, even on a stale handle.
		s := State{
			Status:     tc.status,
			Blocked:    tc.blocked,
			Stopping:   tc.stopping,
			Active:     mo.TupleToOption(Action{}, tc.active),
			ID:         "chat",
			Epoch:      1,
			Version:    execution.Version{},
			Delivery:   "",
			Outcome:    mo.None[execution.Outcome](),
			Diagnostic: "",
			Controls:   Controls{},
			Queue:      []Message{{}},
		}
		s.Controls.Paused = true
		s.Controls.Capabilities.Models = []Model{{Name: "model", Thinking: nil, ModelOnly: true}}
		var req Request
		req.Epoch = s.Epoch
		req.Choice.Model = "model"

		// Act before changing the queue.
		send, idle, resume := s.CanSend(), s.ReadyIdle(), s.CanResume()
		selected := s.Select(req)
		_, claimed := s.Claim(true)

		// Assert only Send can reopen a released handle; selection also works during a turn.
		require.Equal(t, tc.send, send, tc)
		require.Equal(t, tc.idle, idle, tc)
		require.Equal(t, tc.idle, resume, tc)
		require.Equal(t, tc.idle || tc.status == Working, selected, tc)
		require.Equal(t, tc.idle, claimed, tc)
	}
}
