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
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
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
	point := SessionPoint{
		Cursor:    9,
		ID:        "",
		Seq:       0,
		CreatedAt: time.Time{},
		Kind:      "",
	}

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

// TestSessionDensity bounds a single run, repeated runs and a two-sided seek.
func TestSessionDensity(t *testing.T) {
	t.Parallel()
	// Arrange a long sequence of successful tools and thoughts separated by occasional answers.
	tool := fileEntry(transcript.Tool, "", nil)
	tool.ToolState = transcript.ToolSucceeded
	var rows []sessionWindowRow
	var positions historyPositions
	for cursor := int64(1); cursor <= 600; cursor++ {
		entry := tool
		if cursor%40 == 0 && cursor <= 520 {
			entry = fileEntry(transcript.Answer, "answer", nil)
		} else if cursor%2 == 0 {
			entry = fileEntry(transcript.Thinking, "thought", nil)
		}
		rows = append(rows, cutEntry(cursor, 0, entry))
		positions = append(positions, cursor)
	}
	reader := sessionPageReader{
		read:      nil,
		id:        "",
		projected: map[int][]sessionWindowRow{0: rows},
		intervals: []replayInterval{{cursor: CursorSpan{
			First: 1,
			Last:  600,
		}, first: 0, last: 0, prompts: nil, points: nil}},
	}

	// Act and assert a single display row includes its whole folded run but not the answer.
	run, more, err := reader.selectRows(t.Context(), 0, 1, Forward)
	require.NoError(t, err)
	require.True(t, more)
	require.Len(t, run, 39)

	// Act and assert a long uninterrupted run cannot claim unlimited credit.
	run, more, err = reader.selectRows(t.Context(), 601, 1, Backward)
	require.NoError(t, err)
	require.True(t, more)
	require.Len(t, run, maxFoldedRunCredit)

	// Act and assert repeated runs stop at the page cap even with display budget left.
	tail, more, err := reader.selectRows(t.Context(), 601, 50, Backward)
	require.NoError(t, err)
	require.True(t, more)
	require.Len(t, tail, maxSummaryRawRows)

	// Act and assert the join stops at the last selected slot, not the next folded run.
	page, err := reader.seek(t.Context(), positions, 60, 1, 1)
	require.NoError(t, err)
	require.True(t, page.hasBefore)
	require.True(t, page.hasAfter)
	require.Equal(t, rows[40:79], page.rows)

	// Act and assert the seed halves share a single raw page budget.
	page, err = reader.seek(t.Context(), positions, 300, 25, 25)
	require.NoError(t, err)
	require.Len(t, page.rows, maxSummaryRawRows)
	require.EqualValues(t, 300, page.rows[maxSummaryRawRows/2].activity.Cursor)
}

// TestSessionCutKeepsEqualCursorSlots preserves both slots when the visible limit falls within a cursor group.
func TestSessionCutKeepsEqualCursorSlots(t *testing.T) {
	t.Parallel()
	// Arrange two visible entries at one cursor and one at its neighboring cursor.
	entry := fileEntry(transcript.Answer, "text", nil)
	first := cutEntry(10, 0, entry)
	second := cutEntry(10, 1, entry)

	// Act by taking one visible item before or after the group.
	for _, forward := range []bool{true, false} {
		cut := sessionCut{
			rows:     nil,
			cursor:   0,
			count:    0,
			keep:     0,
			limit:    1,
			rawLimit: 1,
			display:  pageDensity{},
		}
		neighborCursor := int64(11)
		if forward {
			require.False(t, cut.add(&first))
			require.False(t, cut.add(&second))
		} else {
			neighborCursor = 9
			require.False(t, cut.add(&second))
			require.False(t, cut.add(&first))
		}
		neighbor := cutEntry(neighborCursor, 0, entry)
		require.True(t, cut.add(&neighbor))

		// Assert the lookahead is not returned and the selected slots stay chronological.
		require.Equal(t, []sessionWindowRow{first, second}, finishSessionCut(cut.rows[:cut.keep], forward))
	}
}

// cutEntry makes a visible transcript row at a specified cursor and slot.
func cutEntry(cursor int64, slot int, entry transcript.Entry) sessionWindowRow {
	return sessionWindowRow{
		activity: web.SessionActivity{
			Cursor:          cursor,
			Slot:            slot,
			Seq:             0,
			PromptNumber:    0,
			CreatedAt:       time.Time{},
			Kind:            "",
			Entry:           mo.None[web.TranscriptEntry](),
			ChildSettlement: mo.None[web.ChildSettlement](),
			Action:          mo.None[web.SessionAction](),
			Outcome:         mo.None[execution.Outcome](),
			StoppedBy:       mo.None[string](),
		},
		entry: mo.Some(entry),
		point: mo.None[SessionPoint](),
	}
}

// sessionPageEvent constructs one event for the first prompt of the fixture session.
func sessionPageEvent(
	seq int64, kind execution.EventKind, createdAt time.Time, prompt, detail mo.Option[string],
) execution.HistoryEvent {
	return execution.HistoryEvent{
		SessionID:    "sess",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         kind,
		CreatedAt:    createdAt,
		Facts: execution.HistoryFacts{
			NestedTools:      nil,
			ToolBackground:   mo.None[bool](),
			StoppedBy:        mo.None[string](),
			BackendID:        mo.None[string](),
			Prompt:           prompt,
			OutputKind:       mo.None[execution.OutputKind](),
			Text:             mo.None[string](),
			ToolName:         mo.None[string](),
			ToolServer:       mo.None[string](),
			ToolOutput:       mo.None[string](),
			ToolCallID:       mo.None[string](),
			ToolSubject:      mo.None[string](),
			ToolArgs:         nil,
			Failed:           mo.None[bool](),
			Outcome:          mo.None[execution.Outcome](),
			Response:         mo.None[string](),
			Failure:          mo.None[execution.HistoryFailure](),
			Detail:           detail,
			PaneScreen:       mo.None[string](),
			HandlerID:        mo.None[string](),
			InstalledVersion: mo.None[string](),
			Workflow:         mo.None[workflow.Event](),
		},
	}
}

// TestSessionPagePreservesNonRoutineSuspensionDiagnostic keeps faulted suspensions visible while hiding routine stops.
func TestSessionPagePreservesNonRoutineSuspensionDiagnostic(t *testing.T) {
	t.Parallel()
	// Arrange one prior visible answer, one routine stop suspension, and one fault-bearing suspension at the tail.
	const faultDetail = "stop: independent interrupt fault!"
	now := time.Unix(1_700_000_000, 0).UTC()
	noText := mo.None[string]()
	events := []execution.HistoryEvent{
		sessionPageEvent(1, execution.TurnAccepted, now, mo.Some("prompt"), noText),
		sessionPageEvent(2, execution.SessionSuspended, now.Add(time.Second), noText, mo.Some("stop")),
		sessionPageEvent(3, execution.SessionSuspended, now.Add(2*time.Second), noText, mo.Some(faultDetail)),
	}
	positions := map[int64]SessionPosition{
		1: {Cursor: 10, Settlement: mo.None[execution.Outcome]()},
		2: {Cursor: 11, Settlement: mo.None[execution.Outcome]()},
		3: {Cursor: 12, Settlement: mo.None[execution.Outcome]()},
	}
	window := SessionWindow{
		Record:     SessionRecord{},
		Cursor:     0,
		ActiveTurn: mo.None[int64](),
		Roles:      nil,
		Prompts: []PromptSpan{{
			Prompt: 1,
			First:  1,
			Last:   3,
			Cursor: CursorSpan{
				First: 10,
				Last:  12,
			},
		}},
		Points:  nil,
		Cursors: []int64{10, 11, 12},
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
				Before:       mo.None[int64](),
				After:        mo.None[int64](),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        1,
			},
			wantCursor: []int64{12},
			wantDetail: faultDetail,
			wantBefore: true,
			wantAfter:  false,
		},
		{
			name: "head forward read sees answer with more ahead",
			page: web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.Some(int64(0)),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        1,
			},
			wantCursor: []int64{10},
			wantDetail: "",
			wantBefore: false,
			wantAfter:  true,
		},
		{
			name: "forward after answer skips routine stop and returns faulted suspension",
			page: web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.Some(int64(10)),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        1,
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
