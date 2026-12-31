//go:build !integration

package quota

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// TestClientRefreshLifecycle checks client-only polling, trailing debounce, and offline invalidation.
func TestClientRefreshLifecycle(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a freshly discovered subscription and two connected clients.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		a := svc.AttachClient()
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
		b := svc.AttachClient()
		noProbe(t, f)
		a()
		a()
		// Act: advance past the initial cooldown, then settle two turns within the trailing debounce window.
		time.Sleep(time.Minute)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(4 * time.Second)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(4 * time.Second)
		// Assert the timer reset and fires only after the full trailing window, followed by periodic polling.
		noProbe(t, f)
		time.Sleep(time.Second)
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
		time.Sleep(5*time.Minute - time.Minute - 9*time.Second)
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
		// Act: settle a turn, detach the last client, then settle an offline turn before reconnecting.
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		b()
		time.Sleep(6 * time.Second)
		// Assert the last detach canceled debounce and polling, and the offline turn triggers one probe after cooldown.
		noProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		c := svc.AttachClient()
		noProbe(t, f)
		time.Sleep(54 * time.Second)
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
		c()
		time.Sleep(10 * time.Minute)
		noProbe(t, f)
	})
}

// TestAttachFreshness checks both sides of the freshness window on additional client connections.
func TestAttachFreshness(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a successful cached measurement with a client already connected.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		first := svc.AttachClient()
		defer first()
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
		// Act: attach a second client just inside the freshness window.
		time.Sleep(59 * time.Second)
		second := svc.AttachClient()
		defer second()
		// Assert the second client reuses the healthy cached measurement without probing.
		noProbe(t, f)
		// Act: attach a third client at the freshness boundary.
		time.Sleep(time.Second)
		third := svc.AttachClient()
		defer third()
		// Assert the cache is now stale and triggers one refresh probe.
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
	})
}

// TestTurnDuringActiveProbe checks that queued turn work still honors a new turn's trailing debounce.
func TestTurnDuringActiveProbe(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a pull that outlives the debounce for a settled turn.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		release := svc.AttachClient()
		defer release()
		active := nextProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(6 * time.Second)
		noProbe(t, f)
		// Act: settle another turn before the active probe can drain.
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		active.reply <- successfulProbe()
		// Assert the override waits for both the trailing debounce and the 60s automatic probe cooldown.
		noProbe(t, f)
		time.Sleep(5 * time.Second)
		noProbe(t, f)
		time.Sleep(55 * time.Second)
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
	})
}

// TestProbeAfterTurnSatisfiesDebounce verifies that an active pull started after settlement covers the turn.
func TestProbeAfterTurnSatisfiesDebounce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a settled turn with a pending trailing timer.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		release := svc.AttachClient()
		defer release()
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		// Act: manually refresh after the turn and hold the pull through the timer fire.
		require.NoError(t, svc.RefreshQuota(t.Context()))
		newer := nextProbe(t, f)
		time.Sleep(6 * time.Second)
		noProbe(t, f)
		newer.reply <- successfulProbe()
		// Assert the trailing timer has no remaining demand for an older turn.
		noProbe(t, f)
	})
}

// TestManualTimeoutAndStaleness checks coalescing, timeout, warm-error projection, and retry on attach.
func TestManualTimeoutAndStaleness(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange one last-known-good complete snapshot.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		require.NoError(t, svc.RefreshQuota(t.Context()))
		first := successfulProbe(quotaGroup("primary", quotaWindow("daily", time.Hour, 80)))
		nextProbe(t, f).reply <- first
		noProbe(t, f)
		// Act: overlapping manual refreshes share the active timeout-bounded request and retry twice (2s, 5s).
		require.NoError(t, svc.RefreshQuota(t.Context()))
		running := nextProbe(t, f)
		require.NoError(t, svc.RefreshQuota(t.Context()))
		time.Sleep(20 * time.Second)
		noProbe(t, f)
		require.ErrorIs(t, running.ctx.Err(), context.DeadlineExceeded)
		running.reply <- probeReply{
			result: ProbeResult{},
			err:    errProbe,
		}
		time.Sleep(2 * time.Second)
		nextProbe(t, f).reply <- probeReply{
			result: ProbeResult{},
			err:    errProbe,
		}
		time.Sleep(5 * time.Second)
		nextProbe(t, f).reply <- probeReply{
			result: ProbeResult{},
			err:    errProbe,
		}
		noProbe(t, f)
		// Assert the summary is bounded and details retain the original diagnostic and successful data.
		summary := viewQuota(t, svc, false).Subscriptions[0]
		require.True(t, summary.HasError)
		require.True(t, summary.Error.IsNone())
		require.Len(t, summary.SummaryWindows, 1)
		detail := viewQuota(t, svc, true).Subscriptions[0]
		require.Equal(t, mo.Some(errProbe.Error()), detail.Error)
		require.Equal(t, mo.Some(first.result.Snapshot.MustGet().UpdatedAt), detail.UpdatedAt)
		require.Len(t, detail.Groups, 1)
		// Act: attach a new client while the subscription holds an error; retry is deferred by the 60s cooldown.
		release := svc.AttachClient()
		defer release()
		noProbe(t, f)
		time.Sleep(59 * time.Second)
		noProbe(t, f)
		time.Sleep(time.Second)
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
		// Assert the newly attached client retried after cooldown and cleared the error.
		require.False(t, viewQuota(t, svc, true).Subscriptions[0].HasError)
	})
}

// TestReloadDrainsRemovedProbe checks repeated discovery, replacement, and publication of structure.
func TestReloadDrainsRemovedProbe(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange an active probe for a configured subscription.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		release := svc.AttachClient()
		defer release()
		old := nextProbe(t, f)
		// Act: remove then re-add the same ID while the canceled process drains.
		svc.ApplyConfig(config.Config{})
		require.ErrorIs(t, old.ctx.Err(), context.Canceled)
		svc.ApplyConfig(configuration(map[string]config.Backend{"renamed": backend("replacement", "one")}))
		noProbe(t, f)
		old.reply <- probeReply{
			result: ProbeResult{},
			err:    errProbe,
		}
		// Assert only the new representative runs and the old error is discarded.
		fresh := nextProbe(t, f)
		require.Equal(t, "replacement", fresh.backend.Bin)
		fresh.reply <- successfulProbe()
		noProbe(t, f)
		require.False(t, viewQuota(t, svc, true).Subscriptions[0].HasError)
		svc.ApplyConfig(configuration(map[string]config.Backend{"renamed": backend("replacement", "one")}))
		noProbe(t, f)
		svc.ApplyConfig(configuration(map[string]config.Backend{"renamed": backend("new-bin", "one")}))
		req := nextProbe(t, f)
		require.Equal(t, "new-bin", req.backend.Bin)
		require.True(t, viewQuota(t, svc, true).UpdatedAt.IsNone())
		req.reply <- successfulProbe()
	})
}

// TestShutdownFencesWork checks immediate cancellation, bounded drain, and late producer calls.
func TestShutdownFencesWork(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a watcher, ticker, and active probe.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		svc.Start()
		release := svc.AttachClient()
		old := nextProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		// Act: stop admission but hold the provider exit beyond the close caller's deadline.
		svc.BeginShutdown()
		require.ErrorIs(t, old.ctx.Err(), context.Canceled)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		require.ErrorIs(t, svc.Close(ctx), context.DeadlineExceeded)
		cancel()
		// Assert late producers cannot launch work or mutate the result after shutdown.
		svc.Start()
		svc.ApplyConfig(config.Config{})
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		svc.AttachClient()()
		release()
		require.NotNil(t, f.push)
		f.push(observation("one", quotaGroup("primary", quotaWindow("daily", time.Hour, 5))))
		old.reply <- successfulProbe()
		require.NoError(t, svc.Close(t.Context()))
		require.ErrorIs(t, svc.RefreshQuota(t.Context()), context.Canceled)
		noProbe(t, f)
		require.Empty(t, viewQuota(t, svc, true).Subscriptions)
	})
}

// TestDetachWithPendingTurnInvalidatesFreshness checks that discarding pending turn work forces refresh on reconnect.
func TestDetachWithPendingTurnInvalidatesFreshness(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a warm subscription with one connected client.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		c1 := svc.AttachClient()
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)

		// Act: disconnect and reconnect a warm subscription without any pending turn demand.
		c1()
		time.Sleep(6 * time.Second)
		c2 := svc.AttachClient()
		// Assert no probes ran offline or on warm reconnect.
		noProbe(t, f)

		// Act: settle a turn, detach the last client before debounce fires, and reconnect within 60s with no second turn.
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		c2()
		time.Sleep(6 * time.Second)
		noProbe(t, f)

		// Assert zero offline probes ran and reconnecting within the freshness window defers one probe until cooldown ends.
		c3 := svc.AttachClient()
		noProbe(t, f)
		time.Sleep(54 * time.Second)
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)

		// Act: start a pre-turn pull, let a turn debounce queue a forced refresh behind it, detach, then drain the pull.
		require.NoError(t, svc.RefreshQuota(t.Context()))
		preTurnQueued := nextProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(6 * time.Second)
		noProbe(t, f)
		c3()
		preTurnQueued.reply <- successfulProbe()
		noProbe(t, f)

		// Assert the drained pre-turn pull did not re-warm the cache and reconnect refreshes once after cooldown.
		c4 := svc.AttachClient()
		noProbe(t, f)
		time.Sleep(time.Minute)
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)

		// Act: start a pre-turn pull, settle a turn, detach while debounce is still pending, then drain the pull.
		require.NoError(t, svc.RefreshQuota(t.Context()))
		preTurnDebouncing := nextProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		c4()
		preTurnDebouncing.reply <- successfulProbe()
		time.Sleep(6 * time.Second)
		noProbe(t, f)

		// Assert reconnect within 60s triggers one post-turn probe once the cooldown expires.
		c5 := svc.AttachClient()
		defer c5()
		noProbe(t, f)
		time.Sleep(54 * time.Second)
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
	})
}

// TestAutoProbeCooldown enforces a 60s gap between automatic CLI probes while keeping manual refresh immediate.
func TestAutoProbeCooldown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a connected client whose initial discovery probe finishes at t=0.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		c1 := svc.AttachClient()
		nextProbe(t, f).reply <- successfulProbe(quotaGroup("primary", quotaWindow("5h", 5*time.Hour, 90)))
		noProbe(t, f)

		// Act: settle a turn inside the 60s cooldown window and advance past the 5s debounce.
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(59 * time.Second)
		// Assert no automatic CLI probe starts before 60s have elapsed since the previous probe finished.
		noProbe(t, f)

		// Act: cross the 60s cooldown boundary and fail the deferred probe permanently.
		time.Sleep(time.Second)
		nextProbe(t, f).reply <- probeReply{
			result: ProbeResult{},
			err:    PermanentProbeError(errProbe),
		}
		noProbe(t, f)

		// Act: reconnect multiple times while the subscription is in error during the new 60s cooldown.
		c2 := svc.AttachClient()
		time.Sleep(10 * time.Second)
		c3 := svc.AttachClient()
		time.Sleep(49 * time.Second)
		// Assert repeated stream attaches coalesce and do not hammer the failing CLI before 60s.
		noProbe(t, f)

		// Act: cross the 60s boundary so the single deferred error retry executes.
		time.Sleep(time.Second)
		nextProbe(t, f).reply <- successfulProbe(quotaGroup("primary", quotaWindow("5h", 5*time.Hour, 80)))
		noProbe(t, f)

		// Act: queue an automatic post-turn refresh during cooldown, then invoke manual refresh immediately.
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(6 * time.Second)
		noProbe(t, f)
		require.NoError(t, svc.RefreshQuota(t.Context()))
		// Assert manual refresh bypasses cooldown immediately and satisfies the waiting automatic demand.
		nextProbe(t, f).reply <- successfulProbe(quotaGroup("primary", quotaWindow("5h", 5*time.Hour, 75)))
		noProbe(t, f)

		// Act: queue another post-turn refresh during the new cooldown, then deliver a complete sole-group push.
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(6 * time.Second)
		noProbe(t, f)
		f.push(observation("one", quotaGroup("primary", quotaWindow("5h", 5*time.Hour, 70))))
		time.Sleep(54 * time.Second)
		// Assert the complete push canceled the deferred cooldown probe.
		noProbe(t, f)

		// Act: run a manual probe, arm a cooldown-deferred post-turn probe, and detach all clients before cooldown ends.
		require.NoError(t, svc.RefreshQuota(t.Context()))
		nextProbe(t, f).reply <- successfulProbe(quotaGroup("primary", quotaWindow("5h", 5*time.Hour, 65)))
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(6 * time.Second)
		noProbe(t, f)
		c1()
		c2()
		c3()
		time.Sleep(60 * time.Second)
		// Assert detaching the last client canceled the cooldown timer so zero probes run offline.
		noProbe(t, f)

		// Act: reconnect after the cooldown has elapsed; assert invalidated freshness triggers one immediate probe.
		c4 := svc.AttachClient()
		defer c4()
		nextProbe(t, f).reply <- successfulProbe(quotaGroup("primary", quotaWindow("5h", 5*time.Hour, 60)))
		noProbe(t, f)
	})
}

// TestProbeRetryBackoffAndPermanentFailures checks 2s/5s transient retries, permanent stop, and cancel during backoff.
func TestProbeRetryBackoffAndPermanentFailures(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a freshly attached subscription whose first two attempts fail transiently and third succeeds.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		release := svc.AttachClient()
		defer release()

		first := nextProbe(t, f)
		first.reply <- probeReply{
			result: ProbeResult{},
			err:    errProbe,
		}
		noProbe(t, f)

		// Act: advance across the 2s first retry backoff; fail attempt 2 transiently.
		time.Sleep(time.Second)
		noProbe(t, f)
		time.Sleep(time.Second)
		second := nextProbe(t, f)
		second.reply <- probeReply{
			result: ProbeResult{},
			err:    errProbe,
		}
		noProbe(t, f)

		// Act: advance across the 5s second retry backoff; succeed on attempt 3.
		time.Sleep(4 * time.Second)
		noProbe(t, f)
		time.Sleep(time.Second)
		third := nextProbe(t, f)
		third.reply <- successfulProbe(quotaGroup("primary", quotaWindow("5h", 5*time.Hour, 88)))
		noProbe(t, f)

		// Assert no error was surfaced to the view after recovery on the third attempt.
		recovered := viewQuota(t, svc, true).Subscriptions[0]
		require.False(t, recovered.HasError)
		require.Equal(t, 88, recovered.SummaryWindows[0].RemainingPercent)

		// Act: trigger a manual refresh that fails with a permanent error.
		require.NoError(t, svc.RefreshQuota(t.Context()))
		perm := nextProbe(t, f)
		perm.reply <- probeReply{
			result: ProbeResult{},
			err:    PermanentProbeError(errProbe),
		}
		time.Sleep(10 * time.Second)

		// Assert permanent failures stop immediately without retrying and preserve exact error text.
		noProbe(t, f)
		failed := viewQuota(t, svc, true).Subscriptions[0]
		require.True(t, failed.HasError)
		require.Equal(t, mo.Some(errProbe.Error()), failed.Error)

		// Act: start a manual refresh, fail attempt 1 transiently, and disable during the 2s backoff sleep.
		require.NoError(t, svc.RefreshQuota(t.Context()))
		attempt := nextProbe(t, f)
		attempt.reply <- probeReply{
			result: ProbeResult{},
			err:    errProbe,
		}
		time.Sleep(time.Second)
		setPreferences(f, domainquota.DisplayModeRemaining, "one")
		require.NoError(t, svc.RefreshQuota(t.Context()))
		time.Sleep(10 * time.Second)

		// Assert canceling during backoff stops retries immediately without launching attempt 2.
		noProbe(t, f)
	})
}
