//go:build integration && (linux || darwin)

package liveworkspace_test

import (
	"context"
	"os"
	"path/filepath"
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
	grants := webfile.New(hostfile.New(), time.Now, "", mo.None[string](), nil, publisher)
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
			Key: "file", Kind: web.MonitorFile, ProjectKey: "", WorktreeID: "", TaskID: "", SessionID: "",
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
