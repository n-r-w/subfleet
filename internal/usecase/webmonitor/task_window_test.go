//go:build !integration

package webmonitor

import (
	"context"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestTaskWindowGrantsOnlyEmittedItems restricts file grant issuance to selected arguments and messages.
func TestTaskWindowGrantsOnlyEmittedItems(t *testing.T) {
	t.Parallel()
	// Arrange a complete answer on the page and a file-bearing lookahead row outside it.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionQueryRepository(ctrl)
	read := NewMockSessionReadSnapshot(ctrl)
	source := NewMockSessionSource(ctrl)
	grants := NewMockFileGrantIssuer(ctrl)
	var record TaskRecord
	record.Task.ID = "task"
	repo.EXPECT().WithReadSnapshot(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, call func(SessionReadSnapshot) error) error { return call(read) },
	)
	read.EXPECT().ReadTask(gomock.Any(), gomock.Any()).Return(record, true, nil)
	read.EXPECT().ReadTaskBatch(gomock.Any(), gomock.Any()).Return(ActivityPage{
		Rows:     []ActivityRow{fileActivity(1, "[selected](selected.md)"), fileActivity(2, "[probe](probe.md)")},
		Attempts: nil,
		More:     false,
	}, nil)
	source.EXPECT().InspectLiveFaults().Return(nil)
	source.EXPECT().ChatFaults().Return(nil)
	grants.EXPECT().IssueGrant(web.FileOrigin{
		Kind: web.FileOriginTask,
		ID:   "task",
	}, "/app/selected.md").Return("grant")
	monitor := New(repo, source, nil, grants, "")

	// Act by requesting only the first visible item.
	snapshot, err := monitor.GetTask(t.Context(), web.TaskQuery{
		ID: "task",
		Page: web.TimelinePage{
			Before: mo.None[int64](),
			After:  mo.Some(int64(0)),
			Limit:  1,
		},
	})

	// Assert the lookahead affects the flag without minting a grant or exposing its body.
	require.NoError(t, err)
	require.True(t, snapshot.HasAfter)
	require.Len(t, snapshot.Timeline, 1)
	require.Len(t, snapshot.Timeline[0].FileLinks, 1)
	require.Equal(t, "grant", snapshot.Timeline[0].FileLinks[0].Token)
}

// fileActivity represents one complete standalone answer in the task projection test.
func fileActivity(cursor int64, text string) ActivityRow {
	var row ActivityRow
	var fact chat.Item
	fact.Text = text
	row.Cursor = cursor
	row.Kind = execution.EventKind(execution.Text)
	row.ManagedCWD = "/app"
	row.Chat = mo.Some(fact)
	return row
}
