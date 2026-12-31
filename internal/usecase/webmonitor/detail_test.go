//go:build !integration

package webmonitor

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestToolDetailPreviewMatchesHistory compares the detail and compact history label on both surfaces.
func TestToolDetailPreviewMatchesHistory(t *testing.T) {
	t.Parallel()
	const id = "owner"
	const cursor = int64(1)
	long := strings.Repeat("界", 220)
	for _, tc := range []struct {
		name, subject, output, prefix string
		args                          map[string]any
	}{
		{name: "command", subject: "run " + long, args: map[string]any{"command": "other"}, output: "done", prefix: "run 界"},
		{
			name: "nested args", subject: "", args: map[string]any{"input": map[string]any{"key": long}},
			output: "done", prefix: `input: { "key": "界`,
		},
		{name: "only output", subject: "", args: nil, output: long, prefix: "界"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the same generic tool in managed storage and in a native replay interval.
			ctrl := gomock.NewController(t)
			repo := NewMockSessionQueryRepository(ctrl)
			read := NewMockSessionReadSnapshot(ctrl)
			repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, call func(SessionReadSnapshot) error) error { return call(read) },
			).Times(2)
			service := New(repo, nil, nil, nil, "", mo.None[string](), nil, nil, nil, nil, nil)
			span := CursorSpan{
				First: cursor,
				Last:  cursor,
			}
			row := fileActivity(cursor, tc.output)
			row.Kind = execution.EventKind(execution.ToolResult)
			item := row.Chat.MustGet()
			item.Tool, item.ToolSubject, item.ToolArgs = "shell", tc.subject, tc.args
			row.Chat = mo.Some(item)
			page := ActivityPage{
				Rows:     []ActivityRow{row},
				Attempts: nil,
				More:     false,
			}
			read.EXPECT().ReadTaskActivityDetail(gomock.Any(), id, cursor).Return(page, true, nil)
			window := SessionWindow{
				Cursor:     cursor,
				ActiveTurn: mo.None[int64](),
				Roles:      nil,
				Points:     nil,
				Cursors:    nil,
				Record:     SessionRecord{},
				Prompts:    []PromptSpan{{Prompt: 1, First: 1, Last: 1, Cursor: span}},
			}
			read.EXPECT().ReadSessionWindow(gomock.Any(), id).Return(window, true, nil)
			facts := makeHistoryFacts(mo.None[string](), mo.Some(execution.ToolResult), mo.Some(tc.output),
				mo.Some("shell"), mo.None[string](), tc.args)
			facts.ToolSubject = mo.EmptyableToOption(tc.subject)
			read.EXPECT().ReadPositions(gomock.Any(), id, int64(0), int64(1)).Return(map[int64]SessionPosition{
				1: {Cursor: cursor, Settlement: mo.None[execution.Outcome]()},
			}, nil).Times(2)
			read.EXPECT().ReadCorrelationActions(gomock.Any(), id, []int64{1}).Return(nil, nil).Times(2)
			read.EXPECT().ReadWebEventPage(gomock.Any(), WebEventQuery{
				ID:    id,
				After: 0,
				Upper: 1,
				Limit: historyPageSize,
			}).Return(
				[]execution.HistoryEvent{
					{
						SessionID:    id,
						Seq:          1,
						PromptNumber: 1,
						Kind:         execution.Output,
						CreatedAt:    time.Time{},
						Facts:        facts,
					},
				}, nil,
			).
				Times(2)

			// Act by projecting both history labels and fetching the full details.
			projected, _ := projectTaskPage(page)
			rows := []taskWindowRow{{activity: projected[0], cwd: row.ManagedCWD, toolFirst: 0, toolLast: 0}}
			summarizeTaskRows(rows, span)
			intervals := buildReplayIntervals(window.Prompts, window.Points)
			sessionRows, replayErr := replaySessionInterval(t.Context(), read, id, &intervals[0])
			require.NoError(t, replayErr)
			entry := sessionRows[0].entry.MustGet()
			sessionPreview, _ := summarizeTranscriptEntry(&entry)
			taskDetail, taskErr := service.GetTaskActivityDetail(t.Context(), id, cursor)
			sessionDetail, sessionErr := service.GetSessionEntryDetail(t.Context(), id, cursor, 0)

			// Assert the same bounded label on each surface without truncating full output.
			require.NoError(t, taskErr)
			require.NoError(t, sessionErr)
			require.Equal(t, rows[0].activity.ToolPreview, taskDetail.ToolPreview)
			require.Equal(t, sessionPreview, sessionDetail.ToolPreview)
			for _, preview := range []string{taskDetail.ToolPreview, sessionDetail.ToolPreview} {
				require.True(t, strings.HasPrefix(preview, tc.prefix), "%q", preview)
				require.Equal(t, 200, utf8.RuneCountInString(preview))
			}
			require.Equal(t, tc.output, taskDetail.Text)
			require.Equal(t, tc.output, sessionDetail.Result)
		})
	}
}
