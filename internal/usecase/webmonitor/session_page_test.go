//go:build !integration

package webmonitor

import (
	"context"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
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

// TestSessionPagePreservesNonRoutineSuspensionDiagnostic keeps faulted suspensions visible while hiding routine stops.
func TestSessionPagePreservesNonRoutineSuspensionDiagnostic(t *testing.T) {
	t.Parallel()
	// Arrange one prior visible answer, one routine stop suspension, and one fault-bearing suspension at the tail.
	const faultDetail = "stop: independent interrupt fault!"
	now := time.Unix(1_700_000_000, 0).UTC()
	var promptEvent, routineStop, faultStop execution.HistoryEvent
	promptEvent.SessionID = "sess"
	promptEvent.Seq = 1
	promptEvent.PromptNumber = 1
	promptEvent.Kind = execution.TurnAccepted
	promptEvent.Facts.Prompt = mo.Some("prompt")
	promptEvent.CreatedAt = now
	routineStop.SessionID = "sess"
	routineStop.Seq = 2
	routineStop.PromptNumber = 1
	routineStop.Kind = execution.SessionSuspended
	routineStop.Facts.Detail = mo.Some("stop")
	routineStop.CreatedAt = now.Add(time.Second)
	faultStop.SessionID = "sess"
	faultStop.Seq = 3
	faultStop.PromptNumber = 1
	faultStop.Kind = execution.SessionSuspended
	faultStop.Facts.Detail = mo.Some(faultDetail)
	faultStop.CreatedAt = now.Add(2 * time.Second)
	events := []execution.HistoryEvent{promptEvent, routineStop, faultStop}
	positions := map[int64]SessionPosition{
		1: {Cursor: 10, Settlement: mo.None[execution.Outcome]()},
		2: {Cursor: 11, Settlement: mo.None[execution.Outcome]()},
		3: {Cursor: 12, Settlement: mo.None[execution.Outcome]()},
	}
	var window SessionWindow
	window.Prompts = []PromptSpan{
		{
			Prompt: 1,
			First:  1,
			Last:   3,
			Cursor: CursorSpan{
				First: 10,
				Last:  12,
			},
		},
	}
	cases := []struct {
		name       string
		page       web.TimelinePage
		wantCursor []int64
		wantDetail string
		wantBefore bool
		wantAfter  bool
	}{
		{
			name: "tail read returns faulted suspension with preserved detail",
			page: web.TimelinePage{
				Before: mo.None[int64](),
				After:  mo.None[int64](),
				Limit:  1,
			},
			wantCursor: []int64{12},
			wantDetail: faultDetail,
			wantBefore: true,
			wantAfter:  false,
		},
		{
			name: "head forward read sees answer with more ahead",
			page: web.TimelinePage{
				Before: mo.None[int64](),
				After:  mo.Some(int64(0)),
				Limit:  1,
			},
			wantCursor: []int64{10},
			wantDetail: "",
			wantBefore: false,
			wantAfter:  true,
		},
		{
			name: "forward after answer skips routine stop and returns faulted suspension",
			page: web.TimelinePage{
				Before: mo.None[int64](),
				After:  mo.Some(int64(10)),
				Limit:  1,
			},
			wantCursor: []int64{12},
			wantDetail: faultDetail,
			wantBefore: true,
			wantAfter:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			read := NewMockSessionReadSnapshot(ctrl)
			read.EXPECT().ReadPositions(gomock.Any(), "sess", int64(0), int64(3)).Return(positions, nil)
			read.EXPECT().ReadCorrelationActions(gomock.Any(), "sess", []int64{1}).Return(nil, nil)
			read.EXPECT().ReadWebEventPage(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, _ WebEventQuery) ([]execution.HistoryEvent, error) {
					return events, nil
				},
			)

			// Act by reading the requested session page through the projector.
			got, err := readSessionPage(t.Context(), read, web.SessionQuery{
				ID:   "sess",
				Page: tc.page,
			}, &window)

			// Assert only the faulted suspension counts alongside the answer and keeps its original detail.
			require.NoError(t, err)
			require.Equal(t, tc.wantBefore, got.hasBefore)
			require.Equal(t, tc.wantAfter, got.hasAfter)
			var gotCursors []int64
			for _, row := range got.rows {
				gotCursors = append(gotCursors, row.activity.Cursor)
			}
			require.Equal(t, tc.wantCursor, gotCursors)
			if tc.wantDetail != "" {
				require.Equal(t, transcript.SessionSuspended, got.rows[0].entry.MustGet().Kind)
				require.Equal(t, tc.wantDetail, got.rows[0].entry.MustGet().Detail)
			}
		})
	}
}
