//go:build !integration

package transcript

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestSessionReplayFinalization checks finalized bodies, stable cursor slots and bodyless settlements.
func TestSessionReplayFinalization(t *testing.T) {
	t.Parallel()
	// Arrange native events with a result patch, invisible thinking, and independent points.
	now := time.Unix(1, 0).UTC()
	thinking, call, result, settlement := emptyFacts(), emptyFacts(), emptyFacts(), emptyFacts()
	thinking.OutputKind, thinking.Text = mo.Some(execution.Thinking), mo.Some(" \t")
	call.OutputKind, call.ToolCallID, call.ToolName = mo.Some(execution.ToolCall), mo.Some("call"), mo.Some("shell")
	result.OutputKind, result.ToolCallID = mo.Some(execution.ToolResult), call.ToolCallID
	result.Text = mo.Some("result body")
	settlement.Outcome = mo.Some(execution.Completed)
	points := []SessionPoint{
		{Cursor: 20, ID: "first", Seq: 0, CreatedAt: now, Kind: execution.Output},
		{Cursor: 10, ID: "earlier", Seq: 0, CreatedAt: now, Kind: execution.Output},
		{Cursor: 20, ID: "second", Seq: 0, CreatedAt: now, Kind: execution.Output},
	}

	// Act by collecting complete updates before materializing rows.
	r := NewSessionReplay(nil, nil)
	r.Apply(makeEvent(1, 1, execution.Output, now, thinking), SessionPosition{
		Cursor:     20,
		Settlement: mo.None[execution.Outcome](),
	})
	r.Apply(makeEvent(2, 1, execution.Output, now, call), SessionPosition{
		Cursor:     20,
		Settlement: mo.None[execution.Outcome](),
	})
	r.Apply(makeEvent(3, 1, execution.Output, now, result), SessionPosition{
		Cursor:     30,
		Settlement: mo.None[execution.Outcome](),
	})
	r.Apply(makeEvent(4, 1, execution.TurnFinished, now, settlement), SessionPosition{
		Cursor:     40,
		Settlement: settlement.Outcome,
	})
	rows := r.Rows(points)

	// Assert the native order at a shared cursor is stable and hidden rows still occupy slots.
	require.Len(t, rows, 6)
	require.Equal(t, "earlier", rows[0].Point.OrEmpty().ID)
	require.Equal(t, 0, rows[1].Slot)
	require.False(t, VisibleSessionRow(rows[1].Entry, rows[1].Point.IsSome(), rows[1].Outcome))
	require.EqualValues(t, 20, rows[2].Cursor)
	require.Equal(t, 1, rows[2].Slot)
	require.Equal(t, "result body", rows[2].Entry.OrEmpty().Detail)
	require.Equal(t, 2, rows[3].Slot)
	require.Equal(t, "first", rows[3].Point.OrEmpty().ID)
	require.Equal(t, 3, rows[4].Slot)
	require.Equal(t, "second", rows[4].Point.OrEmpty().ID)
	require.EqualValues(t, 40, rows[5].Cursor)
	require.Equal(t, 0, rows[5].Slot)
	require.True(t, rows[5].Entry.IsNone())
	require.Equal(t, settlement.Outcome, rows[5].Outcome)
}

// TestSessionReplayEchoTargets checks that reverse-ordered echoes preserve distinct verified journal identities.
func TestSessionReplayEchoTargets(t *testing.T) {
	t.Parallel()
	// Arrange two same-prompt sends that differ only by their target.
	var first, second delegation.Action
	first.Tool, first.CallerPrompt = delegation.Send, mo.Some(int64(1))
	second = first
	first.ID, first.TargetLocalID = "first", mo.Some("sf-1")
	second.ID, second.TargetLocalID = "second", mo.Some("sf-2")
	r := NewSessionReplay([]delegation.Action{first, second}, nil)

	// Act by replaying the native echoes in the opposite order from the journal.
	for i, target := range []string{"sf-2", "sf-1"} {
		seq := int64(i + 1)
		r.Apply(makeToolEvent(seq, 1, execution.ToolResult, delegation.Send, target, "", "{}",
			map[string]any{"session_id": target}, mo.Some(false)),
			SessionPosition{
				Cursor:     seq,
				Settlement: mo.None[execution.Outcome](),
			})
	}
	rows := r.Rows(nil)

	// Assert each hidden echo points to its own counterpart, not the next journal entry.
	require.Len(t, rows, 2)
	require.True(t, rows[0].Entry.OrEmpty().Hidden)
	require.True(t, rows[1].Entry.OrEmpty().Hidden)
	require.Equal(t, mo.Some("second"), rows[0].EchoOf.OrEmpty().ActionID)
	require.Equal(t, mo.Some("first"), rows[1].EchoOf.OrEmpty().ActionID)
}

// TestSessionVisibility checks the distinctions shared by Workbench and memory retrieval.
func TestSessionVisibility(t *testing.T) {
	t.Parallel()
	// Arrange native, hidden, and routine/fault rows.
	now := time.Unix(1, 0).UTC()
	suspension := newEntry(SessionSuspended, 0, now, execution.SessionSuspended, "", "  ", StatusNeutral)
	fault := suspension
	fault.Detail = "release failed"
	answer := newEntry(Answer, 1, now, execution.Output, "visible", "", StatusAssistant)
	hidden := answer
	hidden.Hidden = true
	noEntry, noOutcome := mo.None[Entry](), mo.None[execution.Outcome]()

	// Act and assert the visibility of each real row category.
	require.True(t, VisibleSessionRow(noEntry, true, noOutcome))
	require.False(t, VisibleSessionRow(mo.Some(hidden), false, noOutcome))
	require.False(t, VisibleSessionRow(mo.Some(suspension), false, noOutcome))
	require.True(t, VisibleSessionRow(mo.Some(fault), false, noOutcome))
	require.True(t, VisibleSessionRow(mo.Some(answer), false, noOutcome))
	require.False(t, VisibleSessionRow(noEntry, false, noOutcome))
	require.False(t, VisibleSessionRow(noEntry, false, mo.Some(execution.Completed)))
	require.True(t, VisibleSessionRow(noEntry, false, mo.Some(execution.Stopped)))
}
