//go:build !integration

package webmonitor

import (
	"context"
	"encoding/json/jsontext"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

// TestManagedToolDisplayArgs checks that all task exits preserve canonical values and raw grant keys.
func TestManagedToolDisplayArgs(t *testing.T) {
	t.Parallel()
	const (
		taskID  = "task"
		pathKey = "File_Path"
		granted = "grant"
	)
	for _, surface := range []string{"inline", "detail", "live"} {
		t.Run(surface, func(t *testing.T) {
			t.Parallel()
			// Arrange numeric lexemes, non-numeric scalars and distinct absent and empty argument maps.
			raw := map[string]any{
				"ratio": jsontext.Value("1.0"), "exponent": jsontext.Value("1e-3"),
				"id":     jsontext.Value("9007199254740993"),
				"nested": map[string]any{"ratio": jsontext.Value("1.0"), "id": jsontext.Value("9007199254740993")},
				"array":  []any{jsontext.Value("1.0")}, "enabled": true, "null": nil, "empty": "",
				pathKey: "notes.txt",
			}
			inputs := []map[string]any{raw, {}, nil, {"ratio": raw["ratio"]}}
			rows := make([]ActivityRow, len(inputs))
			for i, args := range inputs {
				rows[i] = fileActivity(int64(i)+10, "result")
				rows[i].Kind = execution.EventKind(execution.ToolResult)
				fact := rows[i].Chat.MustGet()
				fact.Tool, fact.ToolArgs = "shell", args
				rows[i].Chat = mo.Some(fact)
			}
			rows[3].ManagedCWD = ""
			ctrl := gomock.NewController(t)
			repo := NewMockSessionQueryRepository(ctrl)
			read := NewMockSessionReadSnapshot(ctrl)
			source := NewMockSessionSource(ctrl)
			grants := NewMockFileGrantIssuer(ctrl)
			grants.EXPECT().IssueGrant(web.FileOrigin{
				Kind: web.FileOriginTask,
				ID:   taskID,
			}, "/app/notes.txt").Return(granted)
			service := New(repo, source, nil, grants, "", mo.None[string](), nil, nil, nil, nil, nil)
			if surface != "live" {
				repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).DoAndReturn(
					func(_ context.Context, call func(SessionReadSnapshot) error) error { return call(read) },
				).Times(map[string]int{"inline": 1, "detail": len(rows)}[surface])
			}

			// Act by reading each exit surface; live replay starts after the original invocation.
			var observed []web.TaskActivity
			switch surface {
			case "inline":
				stubContinuityCuts(source)
				source.EXPECT().InspectLiveFaults().Return(nil)
				source.EXPECT().ChatFaults().Return(nil)
				read.EXPECT().ReadTask(gomock.Any(), gomock.Any()).Return(TaskRecord{}, true, nil)
				read.EXPECT().ReadTaskCursors(gomock.Any(), taskID).Return([]int64{10, 11, 12, 13}, nil)
				read.EXPECT().ReadTaskItemSpans(gomock.Any(), taskID).Return(nil, nil)
				read.EXPECT().ReadCheckoutRegistry(gomock.Any(), gomock.Any()).Return(CheckoutRegistry{}, nil)
				read.EXPECT().ReadTaskBatch(gomock.Any(), gomock.Any()).Return(
					ActivityPage{
						Rows:     rows,
						Attempts: nil,
						More:     false,
					}, nil)
				snapshot, err := service.GetTask(t.Context(), web.TaskQuery{
					ID: taskID,
					Page: web.TimelinePage{
						Before:       mo.None[int64](),
						After:        mo.Some(int64(0)),
						AroundCursor: mo.None[int64](),
						Seek:         mo.None[int64](),
						Limit:        len(rows),
					},
				})
				require.NoError(t, err)
				observed = snapshot.Timeline
			case "detail":
				for i := range rows {
					read.EXPECT().ReadTaskActivityDetail(gomock.Any(), taskID, rows[i].Cursor).Return(
						ActivityPage{
							Rows:     rows[i : i+1],
							Attempts: nil,
							More:     false,
						}, true, nil)
					detail, err := service.GetTaskActivityDetail(t.Context(), taskID, rows[i].Cursor)
					require.NoError(t, err)
					row := taskActivity(&rows[i])
					fact := row.Chat.MustGet()
					fact.ToolArgs = detail.ToolArgs
					row.Chat, row.ToolArgLinks = mo.Some(fact), detail.ToolArgLinks
					observed = append(observed, row)
				}
			case "live":
				const after = int64(9)
				rows[0].ToolFirstCursor = 3
				background := rows[0].Chat.MustGet()
				background.ToolBackground = true
				rows[0].Chat = mo.Some(background)
				repo.EXPECT().ReadTaskActivity(gomock.Any(), taskID, after, historyPageSize, maxLiveCatchUpRows).Return(
					ActivityPage{
						Rows:     rows,
						Attempts: nil,
						More:     false,
					}, TaskActivityOK, nil)
				var stream transcriptStream
				stream.service, stream.task, stream.cursor = service, taskID, after
				require.NoError(t, stream.readTask(t.Context()))
				for _, event := range stream.pending {
					require.Equal(t, web.StreamEventTaskActivity, event.Kind)
					observed = append(observed, event.Activity.MustGet())
				}
				// Assert the isolated result addresses the invocation without moving the observation cursor.
				require.NotEmpty(t, observed)
				require.EqualValues(t, 10, observed[0].Cursor)
				require.True(t, observed[0].Chat.MustGet().ToolBackground)
				require.Equal(t, mo.Some(int64(3)), observed[0].ToolAnchorCursor)
			}

			// Assert canonical display strings, the original argument key and the absent/empty distinction.
			require.Len(t, observed, len(inputs))
			for i := range inputs {
				got := observed[i].Chat.MustGet().ToolArgs
				switch i {
				case 1:
					require.Equal(t, map[string]any{}, got)
				case 2:
					require.Nil(t, got)
				default:
					require.Len(t, got, len(inputs[i]))
					for _, arg := range transcript.FormatToolArguments(inputs[i]) {
						if arg.Key == "empty" {
							require.Empty(t, got[arg.Key])
							continue
						}
						require.Equal(t, arg.Value, got[arg.Key], "argument %s", arg.Key)
					}
				}
			}
			require.Len(t, observed[0].ToolArgLinks[pathKey], 1)
			require.Equal(t, granted, observed[0].ToolArgLinks[pathKey][0].Token)
		})
	}
}
