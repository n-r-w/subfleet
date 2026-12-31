//go:build !integration

package quota

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// TestStartupPreferenceRace checks that a write overlapping the initial read cannot be lost.
func TestStartupPreferenceRace(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a registry change after startup reads the old preferences but before it returns.
		f := newFixture(t)
		f.afterRead = sync.OnceFunc(func() { setPreferences(f, domainquota.DisplayModeUsed, "one") })
		svc := newTestService(t, f, oneBackend())
		// Act: start the watcher and attach without any further preference writes.
		svc.Start()
		release := svc.AttachClient()
		defer release()
		// Assert the intervening disable is enforced and no provider process starts.
		noProbe(t, f)
		view := viewQuota(t, svc, false)
		require.Equal(t, domainquota.DisplayModeUsed, view.DisplayMode)
		require.Len(t, view.Subscriptions, 1)
		require.False(t, view.Subscriptions[0].Enabled)
	})
}

// TestPreferenceWatcherRetries checks retention on read failure and recovery without another write.
func TestPreferenceWatcherRetries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a disabled subscription, a client, and a running preference watcher.
		f := newFixture(t, "one")
		svc := newTestService(t, f, oneBackend())
		svc.Start()
		release := svc.AttachClient()
		defer release()
		noProbe(t, f)
		// Act: enable the subscription while the settings read is failing.
		f.readErr = errProbe
		setPreferences(f, domainquota.DisplayModeUsed)
		noProbe(t, f)
		// Assert last known preferences survive; a subsequent read retries the failed revision.
		stale := viewQuota(t, svc, false)
		require.Equal(t, domainquota.DisplayModeRemaining, stale.DisplayMode)
		require.False(t, stale.Subscriptions[0].Enabled)
		f.readErr = nil
		require.Equal(t, domainquota.DisplayModeUsed, viewQuota(t, svc, false).DisplayMode)
		nextProbe(t, f).reply <- successfulProbe()
		noProbe(t, f)
		// Act and assert: a later wake disables and invalidates quota without an admission request.
		select {
		case <-f.changed:
		default:
			require.FailNow(t, "expected quota invalidation")
		}
		setPreferences(f, domainquota.DisplayModeUsed, "one")
		synctest.Wait()
		select {
		case <-f.changed:
		default:
			require.FailNow(t, "expected quota invalidation after disabling")
		}
		disabled := viewQuota(t, svc, false)
		require.True(t, disabled.UpdatedAt.IsNone())
		require.Empty(t, disabled.Subscriptions[0].SummaryWindows)
		time.Sleep(5 * time.Minute)
		noProbe(t, f)
	})
}

// TestReloadReclassifiesAndRelabels checks that hidden auth modes can become eligible on a later config reload.
func TestReloadReclassifiesAndRelabels(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a live candidate and a second backend with a non-subscription auth mode.
		f := newFixture(t)
		cfg := configuration(map[string]config.Backend{
			"alpha": backend("alpha-bin", "one"), "beta": backend("beta-bin", "two"),
			"unregistered": {Driver: "other", Profile: "", Bin: "unused", ExtraArgs: nil, Env: nil, Settings: nil},
		})
		svc := newTestService(t, f, cfg)
		release := svc.AttachClient()
		defer release()
		first, second := nextProbe(t, f), nextProbe(t, f)
		for _, req := range []probeRequest{first, second} {
			if req.backend.Bin == "alpha-bin" {
				req.reply <- successfulProbe()
			} else {
				req.reply <- probeReply{
					result: ProbeResult{
						Unavailable: true,
						Snapshot:    mo.None[domainquota.Snapshot](),
					},
					err: nil,
				}
			}
		}
		noProbe(t, f)
		// Act: reload even though the representative configuration is unchanged.
		svc.ApplyConfig(cfg)
		candidate := nextProbe(t, f)
		require.Equal(t, "beta-bin", candidate.backend.Bin)
		candidate.reply <- probeReply{
			result: ProbeResult{},
			err:    PermanentProbeError(errProbe),
		}
		noProbe(t, f)
		// Assert both entries now classify as visible, including an uncached error with no invented bars.
		view := viewQuota(t, svc, true)
		require.Len(t, view.Subscriptions, 2)
		require.Equal(t, "alpha", view.Subscriptions[0].Name)
		require.Equal(t, "beta", view.Subscriptions[1].Name)
		require.Equal(t, "beta", view.Subscriptions[1].ShortName)
		require.Empty(t, view.Subscriptions[1].SummaryWindows)
		require.Equal(t, errProbe.Error(), view.Subscriptions[1].Error.MustGet())
	})
}

// TestPreferenceReadFailureFailsClosed checks that an unreadable newer preference revision blocks new admissions.
func TestPreferenceReadFailureFailsClosed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange an active probe with a queued turn refresh and a running preference watcher.
		f := newFixture(t)
		cfg := oneBackend()
		svc := newTestService(t, f, cfg)
		svc.Start()
		release := svc.AttachClient()
		defer release()
		active := nextProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(6 * time.Second)
		noProbe(t, f)

		// Act: disable the subscription while settings reads fail, then exercise manual and queued admissions.
		f.readErr = errProbe
		setPreferences(f, domainquota.DisplayModeRemaining, "one")
		synctest.Wait()

		require.ErrorIs(t, svc.RefreshQuota(t.Context()), errProbe)
		noProbe(t, f)

		// Drain the active probe while preferences remain unreadable; the slot must release without launching queued work.
		active.reply <- successfulProbe()
		noProbe(t, f)
		require.False(t, viewQuota(t, svc, false).Refreshing)

		// Attach, config reload, debounce, and periodic ticks must also fail closed while the read fails.
		second := svc.AttachClient()
		defer second()
		svc.ApplyConfig(cfg)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		time.Sleep(6 * time.Second)
		time.Sleep(5 * time.Minute)
		noProbe(t, f)

		// Act: restore settings reads and verify the pending disable applies cleanly without probing.
		f.readErr = nil
		require.NoError(t, svc.RefreshQuota(t.Context()))
		noProbe(t, f)

		// Assert the disabled preference is now enforced in the view.
		view := viewQuota(t, svc, false)
		require.Len(t, view.Subscriptions, 1)
		require.False(t, view.Subscriptions[0].Enabled)
	})
}
