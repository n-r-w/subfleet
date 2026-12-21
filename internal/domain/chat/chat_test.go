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
		req.EditOwner = "tab"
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
			require.True(t, s.Controls.Held())
			require.Equal(t, rev, s.Controls.QueueRevision)
			require.Equal(t, []Message{item}, s.Queue)
		}
	}
}

// TestGroup checks atomic FIFO admission and aggregate limits.
func TestGroup(t *testing.T) {
	t.Parallel()
	// Arrange two ordinary items.
	var s State
	s.Status = Ready
	a, b := s.NewMessage("a", nil), s.NewMessage("b", nil)
	s.Queue = []Message{a, b}
	// Act at settlement.
	_, ok := s.Claim(false)
	// Assert both items leave together.
	require.True(t, ok)
	require.Empty(t, s.Queue)
	// Arrange a pending group over budget.
	s.Controls.Capabilities.ImageCounts = map[string]int{"": 1}
	s.Controls.Capabilities.ImageBytes = MaxTotalBytes
	a.Images, b.Images = []Image{{}}, []Image{{}}
	s.Queue = []Message{a, b}
	// Act and assert neither member leaves.
	_, ok = s.Claim(false)
	require.False(t, ok)
	require.True(t, s.Controls.Paused)
	require.False(t, s.CanResume())
	require.Len(t, s.Queue, 2)
	// Act with a byte limit smaller than the sum but sufficient for each message.
	s.Controls.Capabilities.ImageCounts[""] = 2
	s.Controls.Capabilities.ImageBytes = 3
	s.Queue[0].Images[0].Size = 2
	s.Queue[1].Images[0].Size = 2
	// Assert explicit recovery remains blocked until aggregate size fits.
	require.False(t, s.CanResume())
	s.Controls.Capabilities.ImageBytes = 4
	require.True(t, s.CanResume())
}

// TestSkillEdits checks both directions of reclassification and adjacent isolated turns.
func TestSkillEdits(t *testing.T) {
	t.Parallel()
	// Arrange a busy queue with two skills followed by an ordinary message.
	var s State
	s.Status = Working
	s.Controls.Capabilities.Commands = []Command{
		{Name: "/review", Kind: PromptBound, Source: "peer", Description: "Review"},
	}
	var r Request
	for _, txt := range []string{"/review one", "/review two", "A"} {
		r.Text = txt
		r.Binding = s.Prompt(txt)
		_, ok := s.MutateQueue(Queue, r, nil)
		require.True(t, ok)
	}
	// Act by replacing the first skill with ordinary text and back again.
	r.EditOwner, r.ItemID = "tab", 1
	for i, txt := range []string{"ordinary", "/review again"} {
		r.Revision = int64(i + 1)
		_, ok := s.MutateQueue(Pause, r, nil)
		require.True(t, ok)
		r.Text, r.Binding = txt, s.Prompt(txt)
		_, ok = s.MutateQueue(Edit, r, nil)
		require.True(t, ok)
		require.Equal(t, i == 1, s.Queue[0].Binding.IsSome())
	}
	// Assert each member claims one turn in its original position.
	s.Status = Ready
	for _, txt := range []string{"/review again", "/review two", "A"} {
		group, ok := s.Claim(false)
		require.True(t, ok)
		require.Len(t, group, 1)
		require.Equal(t, txt, group[0].Text)
	}
}

// TestEditClaim checks ownership, recovery precedence and strict partitioning.
func TestEditClaim(t *testing.T) {
	t.Parallel()
	for _, stop := range []bool{false, true} {
		// Arrange an edit during a turn.
		var s State
		s.Status = Working
		a, skill, b := s.NewMessage("a", nil), s.NewMessage("skill", nil), s.NewMessage("b", nil)
		skill.Binding = mo.Some(PromptBinding{
			Token:              "/review",
			Kind:               PromptBound,
			Epoch:              1,
			CapabilityRevision: 1,
		})
		s.Queue = []Message{a, skill, b}
		var req Request
		req.EditOwner, req.ItemID, req.Revision = "left", a.ID, a.Revision
		_, ok := s.MutateQueue(Pause, req, nil)
		require.True(t, ok)
		// Act from another tab.
		other := req
		other.EditOwner = "right"
		_, ok = s.MutateQueue(Pause, other, nil)
		// Assert the second tab cannot take over.
		require.False(t, ok)
		if stop {
			s.Hold(nil)
		}
		s.Status = Ready
		// Act by canceling after settlement.
		result, ok := s.MutateQueue(CancelEdit, req, nil)
		// Assert Stop fences the old owner; otherwise only A starts.
		require.Equal(t, !stop, ok)
		if stop {
			require.True(t, s.CanResume())
			continue
		}
		require.Equal(t, []Message{a}, result.Claimed)
		for _, want := range []Message{skill, b} {
			group, claimed := s.Claim(false)
			require.True(t, claimed)
			require.Equal(t, []Message{want}, group)
		}
	}
}

// TestReleasedEdit covers idle expiry between queue pause and Save.
func TestReleasedEdit(t *testing.T) {
	t.Parallel()
	// Arrange an editor whose live handle expired after settlement.
	var s State
	s.Status = Released
	item := s.NewMessage("old", nil)
	s.Queue = []Message{item}
	var req Request
	req.EditOwner, req.ItemID, req.Revision = "tab", item.ID, item.Revision
	_, ok := s.MutateQueue(Pause, req, nil)
	require.True(t, ok)
	// Act after the handle was released.
	req.Text = "new"
	result, ok := s.MutateQueue(Edit, req, nil)
	// Assert eligibility matches explicit idle recovery.
	require.True(t, ok)
	require.Len(t, result.Claimed, 1)
	require.Equal(t, "new", result.Claimed[0].Text)
	require.Empty(t, s.Queue)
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
		{Starting, false, false, false, true, false},
		{Starting, true, false, false, false, false},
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
		require.Equal(t, tc.send && tc.status != Starting, resume, tc)
		require.Equal(t, tc.status == Working && !tc.stopping, s.CanQueue(), tc)
		require.Equal(t, tc.send || tc.status == Working && !tc.stopping, selected, tc)
		require.Equal(t, tc.send && tc.status != Starting, claimed, tc)
	}
}

// TestStartingQueue verifies that startup defers claims and never permits steering.
func TestStartingQueue(t *testing.T) {
	t.Parallel()
	// Arrange an idle starting chat with an existing unheld queue.
	var s State
	s.Status = Starting
	s.Controls.Capabilities.Steer = true
	s.Delivery = execution.Acknowledged
	item := s.NewMessage("waiting", nil)
	s.Queue = []Message{item}

	// Act by attempting an automatic claim before readiness.
	_, claimed := s.Claim(false)
	// Assert startup does not consume any queue entries or allow steering.
	require.False(t, claimed)
	require.False(t, s.CanSteer())
	require.Equal(t, []Message{item}, s.Queue)

	// Act with a direct turn waiting for startup.
	s.Delivery = execution.Preparing
	// Assert follow-ups can queue but cannot replace or steer the pending turn.
	require.True(t, s.CanQueue())
	require.False(t, s.CanSend())
	require.False(t, s.CanSteer())
	require.False(t, s.CanResume())
}
