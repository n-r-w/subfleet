//go:build !integration

package webmonitor

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/transcript"
)

// TestReplayIntervalsMergeTransitively keeps late corrections with all prompts they overlap.
func TestReplayIntervalsMergeTransitively(t *testing.T) {
	t.Parallel()
	// Arrange three overlapping prompt spans and a later independent prompt.
	prompts := []PromptSpan{
		{Prompt: 0, First: 1, Last: 3, Cursor: CursorSpan{
			First: 1,
			Last:  4,
		}},
		{Prompt: 1, First: 2, Last: 6, Cursor: CursorSpan{
			First: 2,
			Last:  8,
		}},
		{Prompt: 2, First: 5, Last: 8, Cursor: CursorSpan{
			First: 7,
			Last:  10,
		}},
		{Prompt: 3, First: 9, Last: 9, Cursor: CursorSpan{
			First: 12,
			Last:  12,
		}},
	}
	var point SessionPoint
	point.Cursor = 9

	// Act by building replay units and merging a direct point within the overlap.
	intervals := buildReplayIntervals(prompts, []SessionPoint{point})

	// Assert the first three prompts are replayed once, in the same interval.
	require.Len(t, intervals, 2)
	require.Equal(t, []int64{0, 1, 2}, intervals[0].prompts)
	require.EqualValues(t, 1, intervals[0].first)
	require.EqualValues(t, 8, intervals[0].last)
	require.Equal(t, CursorSpan{
		First: 1,
		Last:  10,
	}, intervals[0].cursor)
	require.Equal(t, []SessionPoint{point}, intervals[0].points)
	require.Equal(t, []int64{3}, intervals[1].prompts)
}

// TestSessionCutKeepsEqualCursorSlots preserves both slots when the visible limit falls within a cursor group.
func TestSessionCutKeepsEqualCursorSlots(t *testing.T) {
	t.Parallel()
	// Arrange two visible entries at one cursor and one at its neighboring cursor.
	entry := fileEntry(transcript.Answer, "text", nil)
	first := sessionWindowRow{
		activity: web.SessionActivity{},
		entry:    mo.Some(entry),
		point:    mo.None[SessionPoint](),
	}
	first.activity.Cursor = 10
	second := first
	second.activity.Slot = 1
	neighbor := first
	neighbor.activity.Cursor = 11

	// Act by taking one visible item before or after the group.
	for _, forward := range []bool{true, false} {
		cut := sessionCut{
			rows:   nil,
			cursor: 0,
			count:  0,
			keep:   0,
			limit:  1,
		}
		if forward {
			require.False(t, cut.add(&first))
			require.False(t, cut.add(&second))
		} else {
			neighbor.activity.Cursor = 9
			require.False(t, cut.add(&second))
			require.False(t, cut.add(&first))
		}
		require.True(t, cut.add(&neighbor))

		// Assert the lookahead is not returned and the selected slots stay chronological.
		require.Equal(t, []sessionWindowRow{first, second}, finishSessionCut(cut.rows[:cut.keep], forward))
	}
}
