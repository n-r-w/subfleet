//go:build !integration

package chat

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestStopWork distinguishes launch, stoppable input and idle resource cleanup.
func TestStopWork(t *testing.T) {
	t.Parallel()
	// Arrange an empty launch.
	var s State
	s.Status = Starting
	// Act and assert lifecycle release includes work that interactive Stop cannot interrupt.
	require.True(t, s.StopPreparing())
	require.True(t, s.NeedsRelease())
	require.False(t, s.HasStoppableWork())
	s.Delivery = execution.Preparing
	require.True(t, s.HasStoppableWork())
	s.Delivery = ""
	s.Compaction = mo.Some("compact")
	require.True(t, s.HasStoppableWork())
	// Act and assert idle residency differs from verified release.
	s.Compaction = mo.None[string]()
	s.Status = Ready
	require.True(t, s.NeedsRelease())
	require.False(t, s.HasStoppableWork())
	require.False(t, s.RetainedCleared())
	s.Status = Released
	require.False(t, s.NeedsRelease())
	require.True(t, s.RetainedCleared())
	s.Status = Failed
	require.True(t, s.RetainedCleared())
}

// TestFaultOverlay preserves independently committed controls and terminal attribution.
func TestFaultOverlay(t *testing.T) {
	t.Parallel()
	// Arrange
	var state State
	state.ID, state.Version, state.Status = "task", execution.Version{
		AttemptID: 2,
		Revision:  3,
	}, Released
	state.Stopping, state.Controls.SteeringRevision, state.Queue = true, 8, []Message{{}}
	state.Outcome, state.StoppedBy = mo.Some(execution.Stopped), mo.Some("user")
	fault := Fault{
		ID:         state.ID,
		Version:    state.Version,
		Diagnostic: "storage",
	}
	// Act
	got, ok := fault.Overlay(state)
	// Assert
	require.True(t, ok)
	want := state
	want.Status, want.Blocked, want.Diagnostic = Failed, true, fault.Diagnostic
	require.Equal(t, want, got)
	stale := state
	stale.Version.AttemptID++
	revised := state
	revised.Version.Revision++
	different := state
	different.ID = "other"
	for _, other := range []State{{}, stale, revised, different} {
		unchanged, matched := fault.Overlay(other)
		require.False(t, matched)
		require.Equal(t, other, unchanged)
	}
	_, matched := (Fault{}).Overlay(State{})
	require.False(t, matched)
}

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

		// Act by acquiring the hold and refreshing it using the committed member revision.
		req.Revision = item.Revision
		first, ok := s.MutateQueue(Pause, req, nil)
		require.True(t, ok)
		req.Revision = first.Item.Revision
		refreshed, ok := s.MutateQueue(Pause, req, nil)

		// Assert only acquisition fences the member; both requests invalidate prior resume decisions.
		require.True(t, ok)
		require.Equal(t, item.Revision+1, first.Item.Revision)
		require.Equal(t, first.Item, refreshed.Item)
		require.Equal(t, item.ID, s.Controls.EditItemID)
		require.EqualValues(t, 2, s.Controls.QueueRevision)
		require.Equal(t, []Message{first.Item}, s.Queue)
	}
}

// TestTakeOverQueueEdit fences an abandoned editor without releasing a recovery pause.
func TestTakeOverQueueEdit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		paused bool
		legacy bool
	}{{"unpaused", false, false}, {"recovery paused", true, false}, {"legacy full hold", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange two pending members with a hold on the head, or a legacy full hold.
			var s State
			s.Status = Ready
			a, b := s.NewMessage("saved", nil), s.NewMessage("later", nil)
			s.Queue = []Message{a, b}
			s.Controls.Paused = tc.paused
			var ownerA Request
			ownerA.ItemID, ownerA.Revision, ownerA.EditOwner = a.ID, a.Revision, "owner-a"
			if tc.legacy {
				s.Controls.EditOwner = ownerA.EditOwner
			} else {
				_, ok := s.MutateQueue(Pause, ownerA, nil)
				require.True(t, ok)
			}
			before := s.Controls
			held := s.Queue[0]

			// Act with the current revision of the unrelated member.
			ownerB := ownerA
			ownerB.ItemID, ownerB.Revision, ownerB.EditOwner = b.ID, b.Revision, "owner-b"
			result, ok := s.MutateQueue(Pause, ownerB, nil)
			// Assert this cannot move the hold or release any member.
			require.False(t, ok)
			require.Empty(t, result.Claimed)
			require.Equal(t, before, s.Controls)
			require.Equal(t, []Message{held, b}, s.Queue)

			if !tc.legacy {
				// Act and assert that a request prepared before the hold cannot recover it.
				ownerB.ItemID, ownerB.Revision = a.ID, a.Revision
				_, ok = s.MutateQueue(Pause, ownerB, nil)
				require.False(t, ok)
			}

			// Act by taking over the head with its current member revision.
			ownerB.ItemID, ownerB.Revision = a.ID, held.Revision
			result, ok = s.MutateQueue(Pause, ownerB, nil)
			// Assert the new owner has a fresh fence without releasing any member or recovery pause.
			require.True(t, ok)
			require.Empty(t, result.Claimed)
			require.Equal(t, held.Revision+1, result.Item.Revision)
			require.Equal(t, []Message{result.Item, b}, s.Queue)
			require.Equal(t, ownerB.EditOwner, s.Controls.EditOwner)
			require.Equal(t, a.ID, s.Controls.EditItemID)
			require.Equal(t, before.QueueRevision+1, s.Controls.QueueRevision)
			require.Equal(t, tc.paused, s.Controls.Paused)

			// Act and assert that the former owner cannot save or cancel even with the current revision.
			ownerA.Revision, ownerA.Text = result.Item.Revision, "stale draft"
			_, ok = s.MutateQueue(Edit, ownerA, nil)
			require.False(t, ok)
			_, ok = s.MutateQueue(CancelEdit, ownerA, nil)
			require.False(t, ok)

			// Act by canceling as the new editor using the committed member revision.
			ownerB.Revision = result.Item.Revision
			result, ok = s.MutateQueue(CancelEdit, ownerB, nil)
			// Assert recovery pause still governs whether the saved text can be claimed.
			require.True(t, ok)
			require.Empty(t, s.Controls.EditOwner)
			require.Zero(t, s.Controls.EditItemID)
			require.Equal(t, tc.paused, s.Controls.Paused)
			if tc.paused {
				require.Empty(t, result.Claimed)
				require.Equal(t, a.Text, s.Queue[0].Text)
			} else {
				require.Empty(t, s.Queue)
				require.Equal(t, []Message{result.Item, b}, result.Claimed)
			}
		})
	}
}

// TestSwitchQueueEdit moves the same editor's boundary and only claims the newly eligible prefix.
func TestSwitchQueueEdit(t *testing.T) {
	t.Parallel()
	for _, paused := range []bool{false, true} {
		// Arrange an idle chat with the head held by the editor.
		var s State
		s.Status = Ready
		a, b := s.NewMessage("saved", nil), s.NewMessage("later", nil)
		s.Queue = []Message{a, b}
		s.Controls.Paused = paused
		var req Request
		req.ItemID, req.Revision, req.EditOwner = a.ID, a.Revision, "owner"
		first, ok := s.MutateQueue(Pause, req, nil)
		require.True(t, ok)
		before := s.Controls.QueueRevision

		// Act by switching the same editor to a later member.
		req.ItemID, req.Revision = b.ID, b.Revision
		switched, ok := s.MutateQueue(Pause, req, nil)

		// Assert the new member is fenced and the old member can only claim without a recovery pause.
		require.True(t, ok)
		require.Equal(t, req.EditOwner, s.Controls.EditOwner)
		require.Equal(t, b.ID, s.Controls.EditItemID)
		require.Equal(t, b.Revision+1, switched.Item.Revision)
		require.Equal(t, paused, s.Controls.Paused)
		if paused {
			require.Empty(t, switched.Claimed)
			require.Equal(t, []Message{first.Item, switched.Item}, s.Queue)
			require.Equal(t, before+1, s.Controls.QueueRevision)
		} else {
			require.Equal(t, []Message{first.Item}, switched.Claimed)
			require.Equal(t, []Message{switched.Item}, s.Queue)
			require.Equal(t, before+2, s.Controls.QueueRevision)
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
	s.Controls.Capabilities.Images = map[string]ImageLimits{"": {
		Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.Some[int32](1),
	}}
	a.Images, b.Images = []Image{{}}, []Image{{}}
	s.Queue = []Message{a, b}
	// Act and assert neither member leaves.
	_, ok = s.Claim(false)
	require.False(t, ok)
	require.True(t, s.Controls.Paused)
	require.False(t, s.CanResume())
	require.Len(t, s.Queue, 2)
	// Act with a larger published request ceiling.
	s.Controls.Capabilities.Images[""] = ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.None[int32](),
		MaxPerRequest: mo.Some[int32](2),
	}
	// Assert the whole group now fits and can be explicitly resumed.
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
		r.Revision = s.Queue[0].Revision
		held, ok := s.MutateQueue(Pause, r, nil)
		require.True(t, ok)
		r.Text, r.Binding, r.Revision = txt, s.Prompt(txt), held.Item.Revision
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
	for _, paused := range []bool{false, true} {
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
		held, ok := s.MutateQueue(Pause, req, nil)
		require.True(t, ok)
		a, req.Revision = held.Item, held.Item.Revision
		if paused {
			s.Hold(nil)
		}
		s.Status = Ready
		// Act by canceling after settlement.
		result, ok := s.MutateQueue(CancelEdit, req, nil)
		// Assert a recovery pause survives cancel; otherwise only A starts.
		require.True(t, ok)
		if paused {
			require.Empty(t, result.Claimed)
			group, resumed := s.Claim(true)
			require.True(t, resumed)
			require.Equal(t, []Message{a}, group)
		} else {
			require.Equal(t, []Message{a}, result.Claimed)
		}
		for _, want := range []Message{skill, b} {
			group, claimed := s.Claim(false)
			require.True(t, claimed)
			require.Equal(t, []Message{want}, group)
		}
	}
}

// TestClaimBeforeEdit preserves the held boundary through a claim, a stale switch, and safe return.
func TestClaimBeforeEdit(t *testing.T) {
	t.Parallel()
	// Arrange an active chat with an edit on the second Queue item.
	var s State
	s.Status = Working
	a, b := s.NewMessage("first", nil), s.NewMessage("second", nil)
	s.Queue = []Message{a, b}
	var edit Request
	edit.ItemID, edit.Revision, edit.EditOwner = b.ID, b.Revision, "editor"
	held, ok := s.MutateQueue(Pause, edit, nil)
	require.True(t, ok)
	b = held.Item

	// Act by claiming the eligible prefix at settlement and attempting to switch onto the claimed item.
	s.Status = Ready
	group, claimed := s.Claim(false)
	stale := edit
	stale.ItemID, stale.Revision = a.ID, a.Revision
	_, switched := s.MutateQueue(Pause, stale, nil)

	// Assert the stale switch leaves the held item and ownership in place.
	require.True(t, claimed)
	require.Equal(t, []Message{a}, group)
	require.False(t, switched)
	require.Equal(t, b.ID, s.Controls.EditItemID)
	require.Equal(t, edit.EditOwner, s.Controls.EditOwner)

	// Act by returning the undispatched prefix and explicitly resuming.
	returned := s.Hold(group)
	group, resumed := s.Claim(true)

	// Assert resume advances the returned prefix, but not the held item.
	require.True(t, resumed)
	require.Equal(t, returned, group)
	require.Equal(t, a.Revision+1, group[0].Revision)
	require.Equal(t, b.ID, s.Controls.EditItemID)
	require.Equal(t, []Message{b}, s.Queue)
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
	held, ok := s.MutateQueue(Pause, req, nil)
	require.True(t, ok)
	// Act after the handle was released.
	req.Text, req.Revision = "new", held.Item.Revision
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
			ContextUsage: mo.None[execution.ContextUsage](),
			SessionUsage: mo.None[execution.SessionUsage](),

			Status:              tc.status,
			Blocked:             tc.blocked,
			ClosedToCorrections: false,
			Stopping:            tc.stopping,
			Compaction:          mo.None[string](),
			Active:              mo.TupleToOption(Action{}, tc.active),
			ID:                  "chat",
			Epoch:               1,
			Version:             execution.Version{},
			Delivery:            "",
			Outcome:             mo.None[execution.Outcome](),
			StoppedBy:           mo.None[string](),
			Diagnostic:          "",
			Controls:            Controls{},
			Queue:               []Message{{}},
			ConfiguredSelection: mo.None[Selection](),
			LaunchFailed:        false,
		}
		s.Controls.Paused = true
		s.Controls.Capabilities.Models = []Model{{Name: "model", Thinking: nil, ModelOnly: true}}
		var req Request
		req.Epoch = s.Epoch
		req.Choice.Model = "model"

		// Act before changing the queue.
		send, idle, resume, editSettings := s.CanSend(), s.ReadyIdle(), s.CanResume(), s.CanEditSettings()
		selected := s.Select(req)
		_, claimed := s.Claim(true)

		// Assert cold-start Send and settings edits stay separated from workflow/resume idle gates.
		idleOrReleased := tc.send && tc.status != Starting
		require.Equal(t, tc.send, send, tc)
		require.Equal(t, idleOrReleased, s.CanSelectWorkflow(), tc)
		require.Equal(t, tc.idle, idle, tc)
		require.Equal(t, idleOrReleased, resume, tc)
		require.Equal(t, tc.status == Working && !tc.stopping, s.CanQueue(), tc)
		require.Equal(t, tc.send || tc.status == Working && !tc.stopping, editSettings, tc)
		require.Equal(t, tc.send || tc.status == Working && !tc.stopping, selected, tc)
		require.Equal(t, idleOrReleased, claimed, tc)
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

// TestCompactionGuards verifies the admitted operation prevents a queue claim but accepts follow-ups.
func TestCompactionGuards(t *testing.T) {
	t.Parallel()
	// Arrange a capable ready chat.
	var state State
	state.Status = Ready
	state.Controls.Capabilities.Compact = true
	// Assert admission is available before a request is pending.
	require.True(t, state.CanCompact())

	// Act by admitting compaction on the ready handle.
	state.Compaction = mo.Some("operation")
	// Assert dispatch and follow-up availability without ordinary sends or idle work.
	require.True(t, state.ReadyForCompaction())
	require.True(t, state.Compacting())
	require.True(t, state.CanQueue())
	require.True(t, state.HasWork())
	require.False(t, state.CanCompact())
	require.False(t, state.CanSend())
	require.False(t, state.ReadyIdle())
}

// TestReservedCompact rejects a leading command anywhere in a frozen group, but permits prose.
func TestReservedCompact(t *testing.T) {
	t.Parallel()
	// Arrange ordinary prose and a reserved command with whitespace, case and arguments.
	var state State
	var message Message
	message.Text = "Discuss /compact today"
	require.NoError(t, state.CheckPrompts([]Message{message}))
	reserved := message
	reserved.Text = " \t/COMPACT extra"
	// Act and assert that neither the head nor a trailing reserved command can be sent.
	require.ErrorIs(t, state.CheckPrompts([]Message{reserved, message}), ErrReservedCompact)
	require.ErrorIs(t, state.CheckPrompts([]Message{message, reserved}), ErrReservedCompact)
}

// TestMessageTitle verifies auto-generated titles preserve full lines up to 256 runes
// and trim overlong lines at a word boundary when possible.
func TestMessageTitle(t *testing.T) {
	t.Parallel()

	// Arrange representative first-message inputs covering short, >96-rune, and >256-rune lines.
	cyrillicOver96 := "Я предлагаю подумать над новой функцией. " +
		"В чем, собственно, у нас проблема? Сейчас у нас чаты сгруппированы только по проектам"
	exact256 := strings.Repeat("a", 256)
	over256MidWord := strings.Repeat("word ", 50) + "superlongfinalword"
	over256ExactBoundary := strings.Repeat("a", 250) + " bbbbb trailing"
	over256NoSpaces := strings.Repeat("Ж", 300)

	cases := []struct {
		name string
		text string
		want string
	}{
		{
			name: "blank text falls back to image title",
			text: "   \n\t\n  ",
			want: "Image",
		},
		{
			name: "leading blank lines and second line are ignored",
			text: "\n\n  First line title  \nSecond line body",
			want: "First line title",
		},
		{
			name: "cyrillic line longer than 96 runes is preserved in full",
			text: cyrillicOver96,
			want: cyrillicOver96,
		},
		{
			name: "line of exactly 256 runes is preserved in full",
			text: exact256,
			want: exact256,
		},
		{
			name: "line over 256 runes trims at preceding word boundary",
			text: over256MidWord,
			want: strings.TrimSpace(strings.Repeat("word ", 50)),
		},
		{
			name: "line over 256 runes ending right at whitespace keeps complete word",
			text: over256ExactBoundary,
			want: strings.Repeat("a", 250) + " bbbbb",
		},
		{
			name: "unbroken line without spaces falls back to 256 runes",
			text: over256NoSpaces,
			want: strings.Repeat("Ж", 256),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a message carrying only the candidate prompt text.
			var msg Message
			msg.Text = tc.text
			// Act by deriving the initial chat title.
			got := msg.Title()
			// Assert the title matches the bounded word-aware expectation.
			require.Equal(t, tc.want, got)
		})
	}
}

// TestBindPromptIgnoresGuardRotation verifies explicit and queued prompt bindings survive
// capability_revision or epoch rotation when the skill remains advertised, while removal or kind change fails.
func TestBindPromptIgnoresGuardRotation(t *testing.T) {
	t.Parallel()

	// Arrange a chat at epoch 2, capability revision 5 advertising two prompt-bound skills.
	var s State
	s.Epoch = 2
	s.Controls.Capabilities.Revision = 5
	s.Controls.Capabilities.Commands = []Command{
		{
			Kind:        PromptBound,
			Description: "Deliver issue",
			Name:        "/deliver",
			Source:      "acp",
		},
		{
			Kind:        PromptBound,
			Description: "Review changes",
			Name:        "/review",
			Source:      "acp",
		},
	}
	staleBinding := PromptBinding{
		Token:              "/deliver",
		Kind:               PromptBound,
		Epoch:              1,
		CapabilityRevision: 3,
	}
	refreshedBinding := PromptBinding{
		Token:              "/deliver",
		Kind:               PromptBound,
		Epoch:              2,
		CapabilityRevision: 5,
	}
	s.Queue = []Message{
		{
			Binding:  mo.Some(staleBinding),
			Images:   nil,
			ID:       1,
			Revision: 1,
			Text:     "/deliver old",
		},
	}

	// Act and assert Send, Queue, and Steer admit stale guards when token and kind still match, refreshing the binding.
	for _, kind := range []string{Send, Queue, Steer} {
		var req Request
		req.Text = "/deliver HREDF-6412"
		req.Binding = mo.Some(staleBinding)
		require.True(t, s.BindPrompt(kind, &req), kind)
		require.Equal(t, mo.Some(refreshedBinding), req.Binding, kind)
	}

	// Act and assert Edit admits both explicit stale bindings and recovered queued bindings after guard rotation.
	for _, explicit := range []bool{true, false} {
		var req Request
		req.ItemID = 1
		req.Text = "/deliver updated"
		if explicit {
			req.Binding = mo.Some(staleBinding)
		}
		require.True(t, s.BindPrompt(Edit, &req))
		require.Equal(t, mo.Some(refreshedBinding), req.Binding)
	}

	// Act and assert an explicit binding for one advertised skill rejects text targeting another advertised skill.
	var mismatchReq Request
	mismatchReq.Text = "/review HREDF-6412"
	mismatchReq.Binding = mo.Some(refreshedBinding)
	require.False(t, s.BindPrompt(Send, &mismatchReq))

	// Act and assert changing the command kind or removing the skill rejects both Send and Edit.
	for _, commands := range [][]Command{
		{
			{
				Kind:        Standalone,
				Description: "Deliver issue",
				Name:        "/deliver",
				Source:      "acp",
			},
		},
		nil,
	} {
		s.Controls.Capabilities.Commands = commands
		var sendReq Request
		sendReq.Text = "/deliver HREDF-6412"
		sendReq.Binding = mo.Some(refreshedBinding)
		require.False(t, s.BindPrompt(Send, &sendReq))

		var editReq Request
		editReq.ItemID = 1
		editReq.Text = "/deliver updated"
		require.False(t, s.BindPrompt(Edit, &editReq))
	}
}
