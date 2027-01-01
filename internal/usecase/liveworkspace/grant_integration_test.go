//go:build integration && (linux || darwin)

package liveworkspace_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/infra/fswatch"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestGrantMonitorRevocation observes a real file and invalidates the interest after its grant is revoked.
func TestGrantMonitorRevocation(t *testing.T) {
	t.Parallel()
	// Arrange real grant authorization, native observation, and committed notifications.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "notes.txt")
	require.NoError(t, os.WriteFile(path, []byte("before"), 0o600))
	publisher := live.New()
	files := hostfile.New()
	grants := webfile.New(files, files, nil, time.Now, "", mo.None[string](), nil, publisher, nil, nil, nil)
	svc := liveworkspace.New(fswatch.New(fswatch.Config{}), liveworkspace.WallClock(), nil, grants,
		nil, nil, nil, publisher, publisher, publisher)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	feed, err := svc.OpenFeed(ctx)
	require.NoError(t, err)
	t.Cleanup(feed.Close)
	id := awaitMonitorEvent(
		t,
		ctx,
		feed,
		func(e web.StreamEvent) bool { return e.Kind == web.StreamEventMonitorReady },
	).
		Monitor.OrEmpty().ConnectionID
	token := grants.IssueGrant(web.FileOrigin{
		Kind: web.FileOriginSession,
		ID:   "session",
	}, path)
	require.NotEmpty(t, token)

	// Act by observing the grant and assert readiness is a reconciliation barrier.
	require.NoError(t, svc.ReplaceMonitorDemand(ctx, web.MonitorDemand{
		ConnectionID: id,
		Revision:     1,
		Visible:      true,
		Interests: []web.MonitorInterest{{
			WorktreePath: "",
			Key:          "file", Kind: web.MonitorFile, ProjectKey: "", WorktreeID: "", TaskID: "", SessionID: "",
			Scope: "", Path: "", Token: token,
		}},
	}))
	awaitMonitorEvent(t, ctx, feed, func(e web.StreamEvent) bool {
		return hasMonitorItem(e, web.MonitorReady, "")
	})

	// Act by revoking the session's grant without touching the file.
	grants.RevokeOrigins(nil, []string{"session"})

	// Assert the monitor reports access loss rather than ordinary filesystem disappearance.
	awaitMonitorEvent(t, ctx, feed, func(e web.StreamEvent) bool {
		return hasMonitorItem(e, web.MonitorUnavailable, "grant_invalid")
	})
	require.FileExists(t, path)
}

// TestHiddenGrantEviction exercises real LRU eviction after grace and on an initially hidden connection.
func TestHiddenGrantEviction(t *testing.T) {
	t.Parallel()
	// Arrange the real grant cache and a controllable grace deadline.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "notes.txt")
	require.NoError(t, os.WriteFile(path, []byte("before"), 0o600))
	grace := make(chan func(), 1)
	clock := liveworkspace.Clock{
		Now: time.Now,
		AfterFunc: func(delay time.Duration, f func()) liveworkspace.Timer {
			if delay == time.Minute {
				grace <- f
				return time.NewTimer(time.Hour)
			}
			return time.AfterFunc(delay, f)
		},
	}
	publisher := live.New()
	files := hostfile.New()
	grants := webfile.New(files, files, nil, time.Now, "", mo.None[string](), nil, publisher, nil, nil, nil)
	svc := liveworkspace.New(
		fswatch.New(fswatch.Config{}),
		clock,
		nil,
		grants,
		nil,
		nil,
		nil,
		publisher,
		publisher,
		publisher,
	)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	origin := web.FileOrigin{
		Kind: web.FileOriginSession,
		ID:   "session",
	}
	token := grants.IssueGrant(origin, path)
	interest := web.MonitorInterest{
		WorktreePath: "",
		Key:          "file",
		Kind:         web.MonitorFile,
		ProjectKey:   "",
		WorktreeID:   "",
		TaskID:       "",
		SessionID:    "",
		Scope:        "",
		Path:         "",
		Token:        token,
	}
	open := func(visible bool) (webmonitor.MonitorFeed, web.MonitorDemand) {
		feed, err := svc.OpenFeed(ctx)
		require.NoError(t, err)
		t.Cleanup(feed.Close)
		ready, ok := feed.TryNext()
		require.True(t, ok)
		demand := web.MonitorDemand{
			ConnectionID: ready.Monitor.OrEmpty().ConnectionID,
			Revision:     1,
			Visible:      visible,
			Interests:    []web.MonitorInterest{interest},
		}
		require.NoError(t, svc.ReplaceMonitorDemand(ctx, demand))
		return feed, demand
	}
	visible, demand := open(true)
	awaitMonitorEvent(t, ctx, visible, func(e web.StreamEvent) bool { return hasMonitorItem(e, web.MonitorReady, "") })

	// Act by expiring the grace period, opening a hidden feed, and exceeding the grant store's capacity.
	demand.Visible, demand.Revision = false, 2
	require.NoError(t, svc.ReplaceMonitorDemand(ctx, demand))
	(<-grace)()
	hidden, _ := open(false)
	const grantCapacity = 10_000
	for i := range grantCapacity {
		grants.IssueGrant(origin, path+strconv.Itoa(i))
	}

	// Assert both hidden keys invalidate without a further demand replacement or workspace read.
	for _, feed := range []webmonitor.MonitorFeed{visible, hidden} {
		awaitMonitorEvent(t, ctx, feed, func(e web.StreamEvent) bool {
			return hasMonitorItem(e, web.MonitorUnavailable, "grant_invalid")
		})
	}
	require.FileExists(t, path)
}

// awaitMonitorEvent drains frames via their wake signal rather than sleeping on filesystem timing.
func awaitMonitorEvent(t *testing.T, ctx context.Context, feed webmonitor.MonitorFeed,
	predicate func(web.StreamEvent) bool,
) web.StreamEvent {
	t.Helper()
	for {
		if event, ok := feed.TryNext(); ok {
			if predicate(event) {
				return event
			}
			continue
		}
		select {
		case <-ctx.Done():
			require.NoError(t, ctx.Err())
		case _, open := <-feed.Wake():
			require.True(t, open, "monitor feed closed before the expected event")
		}
	}
}

// hasMonitorItem identifies the observable state of the granted file.
func hasMonitorItem(event web.StreamEvent, state web.MonitorState, reason string) bool {
	items := event.Monitor.OrEmpty().Items
	return len(items) == 1 && items[0].Key == "file" && items[0].State == state && items[0].Dirty &&
		items[0].Reason == reason
}
