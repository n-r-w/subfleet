//go:build !integration

package chat

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestPauseQueue checks the item guard independently of live handle availability.
func TestPauseQueue(t *testing.T) {
	t.Parallel()
	for _, status := range []string{Starting, Working, Ready, Released, Failed} {
		// Arrange a pending item and an obsolete edit target.
		var s State
		s.Status = status
		item := s.NewMessage("later", nil)
		s.Queue = []Message{item}
		var req Request
		req.ItemID = item.ID
		// Act with the wrong revision.
		_, ok := s.MutateQueue(Pause, req, nil)
		// Assert no hold was installed.
		require.False(t, ok)
		require.False(t, s.Controls.Paused)

		// Act with two distinct pause requests on the same pending revision.
		req.Revision = item.Revision
		for rev := int64(1); rev <= 2; rev++ {
			_, ok = s.MutateQueue(Pause, req, nil)
			// Assert each hold invalidates prior resume decisions, not the edit target.
			require.True(t, ok)
			require.True(t, s.Controls.Paused)
			require.Equal(t, rev, s.Controls.QueueRevision)
			require.Equal(t, []Message{item}, s.Queue)
		}
	}
}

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
		{Working, false, true, false, false, false},
		{Working, true, false, false, false, false},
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

		// Assert an explicit resume can reopen, but an active turn must finish before claiming.
		require.Equal(t, tc.send, send, tc)
		require.Equal(t, tc.send, s.CanSelectWorkflow(), tc)
		require.Equal(t, tc.idle, idle, tc)
		require.Equal(t, tc.send || tc.status == Working && !tc.stopping && !tc.blocked, resume, tc)
		require.Equal(t, tc.send || tc.status == Working && !tc.stopping, selected, tc)
		require.Equal(t, tc.send, claimed, tc)
	}
}
