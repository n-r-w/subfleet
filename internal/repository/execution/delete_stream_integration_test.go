//go:build integration

package execution_test

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	controller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/controller/web"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	tasklifecycle "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// TestDeletionInvalidatesOpenStreams exercises committed persistence through both live stream families.
func TestDeletionInvalidatesOpenStreams(t *testing.T) {
	t.Parallel()
	// Arrange an archived graph, a watched task at cursor zero, another tab, and an Operator tail.
	db := withDeleteDB(t, deletedGraph)
	signals := live.New()
	repo, views := store.New(db, nil), inspection.New(db.Reader)
	executor := uc.New(repo, views, nil, nil, nil, signals, nil)
	files := webfile.New(nil, time.Now, "", mo.None[string](), nil, nil)
	service := tasklifecycle.New(lifecycle.New(db, repo), executor, signals, files, &workflow.Service{}, nil, nil)
	browser := newCheckoutMonitor(views, signals, nil, files, "")
	inspect := operator.New(views, signals, nil, nil, nil, nil)
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	watched, err := browser.OpenStream(ctx, web.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.Some("orch-1"),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	defer watched.Close()
	fleet, err := browser.OpenStream(ctx, web.StreamRequest{})
	require.NoError(t, err)
	defer fleet.Close()
	history, err := inspect.OpenHistory(ctx, controller.HistoryRequest{
		Selection: controller.SessionSelection{},
		ID:        "sf-2",
		After:     2,
		Live:      true,
	})
	require.NoError(t, err)
	defer history.Close()

	// Act by waking the history tail without deleting the archived session.
	signals.ExecutionCommitted("sf-2")
	idle, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	_, err = history.Next(idle)

	// Assert direct archived history is still live at its tail.
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// Act by permanently deleting the archived root while all subscriptions remain open.
	deleted, err := service.DeleteTask(ctx, "orch-1", false)
	require.NoError(t, err)

	// Assert both tabs receive the exact IDs and the cursor-zero task resets.
	require.Equal(t, []string{"orch-1"}, deleted)
	for _, stream := range []web.TranscriptStream{watched, fleet} {
		var reset, notified bool
		for !notified || (stream == watched && !reset) {
			event, err := stream.ReadNext(ctx)
			require.NoError(t, err)
			if event.Kind == web.StreamEventTasksDeleted {
				require.Equal(t, deleted, event.DeletedTaskIDs)
				notified = true
			}
			reset = reset || event.Kind == web.StreamEventTaskReset
		}
	}
	_, err = history.Next(ctx)
	require.ErrorIs(t, err, io.EOF)
	verifyDeletedGraph(t, ctx, db.Reader)
}

// TestDeleteRetainedRuntimeFailure verifies a real teardown failure leaves the graph and its recovery evidence intact.
func TestDeleteRetainedRuntimeFailure(t *testing.T) {
	t.Parallel()
	// Arrange an active root with a retained delegated resource whose saved driver is unavailable.
	db := withDeleteDB(t, deletedGraph)
	writeDeleteFixture(t, db, `UPDATE orchestrators SET archived_at_ms=NULL WHERE id='orch-1';
 DELETE FROM stop_exclusions; UPDATE sessions SET runtime_json='retained' WHERE id='sf-2'`)
	signals := live.New()
	repo, views := store.New(db, nil), inspection.New(db.Reader)
	executor := uc.New(repo, views, nil, nil, nil, signals, nil)
	executor.ConfigureManaged(uc.ManagedServices{
		Stops:     repo,
		DaemonURL: "",
		Signals:   signals,
		Bindings:  nil,
		Store:     repo,
		Catalog:   nil,
		Workflows: nil,
	})
	t.Cleanup(func() { _ = executor.Close(context.WithoutCancel(t.Context())) })
	service := tasklifecycle.New(
		lifecycle.New(db, repo),
		executor,
		signals,
		webfile.New(nil, time.Now, "", mo.None[string](), nil, nil),
		&workflow.Service{}, nil, nil,
	)

	// Act by confirming the delete, then attempting to release the persisted runtime.
	changes := signals.SubscribeChanges()
	deletion, _, release := signals.SubscribeDeletedTasks()
	defer release()
	ids, err := service.DeleteTask(t.Context(), "orch-1", true)

	// Assert the failure is surfaced, the resource identity remains durable, and no deletion event is published.
	require.Error(t, err)
	require.Empty(t, ids)
	var runtime string
	require.NoError(
		t,
		db.Reader.QueryRowContext(t.Context(), `SELECT runtime_json FROM sessions WHERE id='sf-2'`).Scan(&runtime),
	)
	require.Equal(t, "retained", runtime)
	var count int
	require.NoError(t, db.Reader.QueryRowContext(t.Context(), `SELECT count(*) FROM orchestrators`).Scan(&count))
	require.Equal(t, 3, count)
	select {
	case <-deletion:
		t.Fatal("failed deletion published task IDs")
	default:
	}
	select {
	case <-changes:
		// The runtime recovery update is still published.
	default:
		t.Fatal("runtime recovery update did not notify observers")
	}
}
