//go:build !integration

package quota

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

func observation(id string, group domainquota.Group) PushObservation {
	return PushObservation{
		SubscriptionID: id,
		ObservedAt:     time.Now(),
		Group:          mo.Some(group),
		Plan:           mo.None[string](),
		Credits:        mo.None[domainquota.Credits](),
	}
}

// TestPushPreservesNewerData checks the active-pull overlay and sparse updates against multiple groups.
func TestPushPreservesNewerData(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange two groups, one with sibling windows, and an in-flight pull.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		daily := quotaWindow("daily", time.Hour, 80)
		weekly := quotaWindow("weekly", 7*24*time.Hour, 70)
		primary := quotaGroup("primary", weekly, daily)
		secondary := quotaGroup("secondary", daily)
		require.NoError(t, svc.RefreshQuota(t.Context()))
		nextProbe(t, f).reply <- successfulProbe(primary, secondary)
		noProbe(t, f)
		require.NoError(t, svc.RefreshQuota(t.Context()))
		active := nextProbe(t, f)
		require.NotNil(t, f.push)
		// Act: update one window and metadata before the old pull returns.
		updated := quotaWindow("daily", time.Hour, 30)
		push := observation("one", quotaGroup("primary", updated))
		push.Plan = mo.Some("New plan")
		push.Credits = mo.Some(domainquota.Credits{
			Unlimited: true,
			Balance:   mo.None[string](),
		})
		f.push(push)
		active.reply <- successfulProbe(primary, secondary)
		noProbe(t, f)
		// Assert the newer window and metadata survive with the sibling windows and groups.
		view := viewQuota(t, svc, true).Subscriptions[0]
		require.Equal(t, push.Plan, view.Plan)
		require.Equal(t, push.Credits, view.Credits)
		require.Equal(t, []domainquota.Window{updated, weekly}, view.Groups[0].Windows)
		require.Equal(t, secondary, view.Groups[1])
		// Act and assert: a partial push cannot recover a failed multi-group pull or move its timestamp.
		require.NoError(t, svc.RefreshQuota(t.Context()))
		nextProbe(t, f).reply <- probeReply{
			result: ProbeResult{},
			err:    PermanentProbeError(errProbe),
		}
		noProbe(t, f)
		time.Sleep(time.Second)
		f.push(observation("one", quotaGroup("primary", daily)))
		after := viewQuota(t, svc, true).Subscriptions[0]
		require.True(t, after.HasError)
		require.Equal(t, view.UpdatedAt, after.UpdatedAt)
		require.Equal(t, daily, after.Groups[0].Windows[0])
	})
}

// TestColdPushMerge checks cold discovery, sole-group matching, and protection from a failed pull.
func TestColdPushMerge(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a cold candidate with a discovery pull in flight.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		require.NoError(t, svc.RefreshQuota(t.Context()))
		active := nextProbe(t, f)
		require.NotNil(t, f.push)
		// Act: deliver a named first group, an unnamed update to its sole window, and a distinct group.
		f.push(observation("one", quotaGroup("primary", quotaWindow("daily", time.Hour, 80))))
		f.push(observation("one", quotaGroup("", quotaWindow("daily-v2", time.Hour, 60))))
		f.push(observation("one", quotaGroup("bonus", quotaWindow("weekly", 7*24*time.Hour, 50))))
		f.push(observation("one", quotaGroup("", quotaWindow("unknown", time.Hour, 10))))
		active.reply <- probeReply{
			result: ProbeResult{},
			err:    PermanentProbeError(errProbe),
		}
		noProbe(t, f)
		// Assert the cold partial cache is visible but neither the failed pull nor an ambiguous push rewrites it.
		view := viewQuota(t, svc, true).Subscriptions[0]
		require.True(t, view.UpdatedAt.IsNone())
		require.Equal(t, mo.Some(errProbe.Error()), view.Error)
		require.Len(t, view.Groups, 2)
		require.Equal(t, "primary", view.Groups[0].Name)
		require.Equal(t, []domainquota.Window{quotaWindow("daily-v2", time.Hour, 60)}, view.Groups[0].Windows)
		require.Equal(t, "bonus", view.Groups[1].ID)
	})
}

// TestCompletePushRecovers checks that a verified single-group update refreshes data without a pull.
func TestCompletePushRecovers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a complete baseline followed by a failed probe and a pending post-turn timer.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		release := svc.AttachClient()
		defer release()
		original := quotaGroup("primary", quotaWindow("daily", time.Hour, 80))
		nextProbe(t, f).reply <- successfulProbe(original)
		noProbe(t, f)
		require.NoError(t, svc.RefreshQuota(t.Context()))
		nextProbe(t, f).reply <- probeReply{
			result: ProbeResult{},
			err:    PermanentProbeError(errProbe),
		}
		noProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		require.NotNil(t, f.push)
		// Act: push new windows for the single established group.
		push := observation("one", quotaGroup("primary", quotaWindow("daily", time.Hour, 20)))
		f.push(push)
		time.Sleep(6 * time.Second)
		// Assert the refresh timer was canceled and the stale data recovered.
		noProbe(t, f)
		view := viewQuota(t, svc, true).Subscriptions[0]
		require.False(t, view.HasError)
		require.Equal(t, mo.Some(push.ObservedAt), view.UpdatedAt)
		require.Equal(t, 20, view.SummaryWindows[0].RemainingPercent)
	})
}

// TestSparsePushOverlayPreservesPulledSiblingsAndMetadata checks per-window overlay during an overlapping pull.
func TestSparsePushOverlayPreservesPulledSiblingsAndMetadata(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a seeded unnamed group with 5h and weekly windows and start an overlapping pull.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		fiveHour := quotaWindow("5h", 5*time.Hour, 80)
		weekly := quotaWindow("wk", 7*24*time.Hour, 80)
		seeded := domainquota.Group{
			ID:          "codex",
			Name:        "",
			Description: mo.None[string](),
			Windows:     []domainquota.Window{fiveHour, weekly},
		}
		require.NoError(t, svc.RefreshQuota(t.Context()))
		nextProbe(t, f).reply <- successfulProbe(seeded)
		noProbe(t, f)

		require.NoError(t, svc.RefreshQuota(t.Context()))
		active := nextProbe(t, f)
		require.NotNil(t, f.push)

		// Act: send two successive sparse 5h pushes and an extra group while the pull reports an exhausted weekly window.
		f.push(observation("one", domainquota.Group{
			ID:          "codex",
			Name:        "",
			Description: mo.None[string](),
			Windows:     []domainquota.Window{quotaWindow("5h", 5*time.Hour, 70)},
		}))
		pushed5h := quotaWindow("5h", 5*time.Hour, 60)
		f.push(observation("one", domainquota.Group{
			ID:          "codex",
			Name:        "",
			Description: mo.None[string](),
			Windows:     []domainquota.Window{pushed5h},
		}))
		pushedBonus := quotaGroup("bonus", quotaWindow("wk", 7*24*time.Hour, 50))
		f.push(observation("one", pushedBonus))

		pulledWeekly := quotaWindow("wk", 7*24*time.Hour, 0)
		pulledNamed := domainquota.Group{
			ID:          "codex",
			Name:        "Codex",
			Description: mo.Some("GPT-5"),
			Windows:     []domainquota.Window{quotaWindow("5h", 5*time.Hour, 90), pulledWeekly},
		}
		active.reply <- successfulProbe(pulledNamed)
		noProbe(t, f)

		// Assert detail and summary retain the latest pushed 5h window, pulled 0% weekly sibling,
		// pulled group metadata, and the pushed group omitted by the pull.
		detail := viewQuota(t, svc, true).Subscriptions[0]
		require.Len(t, detail.Groups, 2)
		require.Equal(t, "Codex", detail.Groups[0].Name)
		require.Equal(t, mo.Some("GPT-5"), detail.Groups[0].Description)
		require.Equal(t, []domainquota.Window{pushed5h, pulledWeekly}, detail.Groups[0].Windows)
		require.Equal(t, pushedBonus, detail.Groups[1])

		summary := viewQuota(t, svc, false).Subscriptions[0]
		require.Equal(t, []domainquota.Window{pushed5h, pulledWeekly}, summary.SummaryWindows)
	})
}

// TestPartialSoleGroupPushDoesNotRecover checks that omitting a known sibling window preserves staleness and recovery.
func TestPartialSoleGroupPushDoesNotRecover(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a complete two-window sole-group baseline followed by a failed pull and a pending post-turn timer.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		release := svc.AttachClient()
		defer release()
		fiveHour := quotaWindow("5h", 5*time.Hour, 80)
		weekly := quotaWindow("wk", 7*24*time.Hour, 70)
		baseline := quotaGroup("codex", fiveHour, weekly)
		first := successfulProbe(baseline)
		nextProbe(t, f).reply <- first
		noProbe(t, f)
		baselineAt := first.result.Snapshot.MustGet().UpdatedAt

		require.NoError(t, svc.RefreshQuota(t.Context()))
		nextProbe(t, f).reply <- probeReply{
			result: ProbeResult{},
			err:    PermanentProbeError(errProbe),
		}
		noProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		require.NotNil(t, f.push)

		// Act: push only the 5h window (including a duplicate 5h window) while the weekly sibling is omitted.
		time.Sleep(time.Second)
		freshFiveHour := quotaWindow("5h", 5*time.Hour, 40)
		f.push(observation("one", quotaGroup("codex", freshFiveHour, freshFiveHour)))

		// Assert the fresh 5h window merges immediately while the sibling, error, and lastSuccessAt stay intact.
		afterPartial := viewQuota(t, svc, true).Subscriptions[0]
		require.True(t, afterPartial.HasError)
		require.Equal(t, mo.Some(errProbe.Error()), afterPartial.Error)
		require.Equal(t, mo.Some(baselineAt), afterPartial.UpdatedAt)
		require.Equal(t, []domainquota.Window{freshFiveHour, weekly}, afterPartial.Groups[0].Windows)

		// Act: advance past the turn debounce and 60s automatic probe cooldown so the scheduled recovery pull executes.
		time.Sleep(5 * time.Second)
		noProbe(t, f)
		time.Sleep(54 * time.Second)
		recovery := nextProbe(t, f)
		recoveredFiveHour := quotaWindow("5h", 5*time.Hour, 35)
		recoveredWeekly := quotaWindow("wk", 7*24*time.Hour, 65)
		recovery.reply <- successfulProbe(quotaGroup("codex", recoveredFiveHour, recoveredWeekly))
		noProbe(t, f)

		// Assert the scheduled refresh ran once and cleared the error with fresh windows.
		recovered := viewQuota(t, svc, true).Subscriptions[0]
		require.False(t, recovered.HasError)
		require.Equal(t, []domainquota.Window{recoveredFiveHour, recoveredWeekly}, recovered.Groups[0].Windows)
	})
}

// TestPartialSoleGroupPushWithOverlappingFailedPull checks that a partial push keeps an overlapping pull error.
func TestPartialSoleGroupPushWithOverlappingFailedPull(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a complete two-window sole-group baseline and an overlapping manual pull in flight.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		fiveHour := quotaWindow("5h", 5*time.Hour, 80)
		weekly := quotaWindow("wk", 7*24*time.Hour, 70)
		first := successfulProbe(quotaGroup("codex", fiveHour, weekly))
		require.NoError(t, svc.RefreshQuota(t.Context()))
		nextProbe(t, f).reply <- first
		noProbe(t, f)
		baselineAt := first.result.Snapshot.MustGet().UpdatedAt

		require.NoError(t, svc.RefreshQuota(t.Context()))
		active := nextProbe(t, f)
		require.NotNil(t, f.push)

		// Act: push only the 5h window while the pull is in flight, then fail the pull.
		time.Sleep(time.Second)
		freshFiveHour := quotaWindow("5h", 5*time.Hour, 50)
		f.push(observation("one", quotaGroup("codex", freshFiveHour)))
		active.reply <- probeReply{
			result: ProbeResult{},
			err:    PermanentProbeError(errProbe),
		}
		noProbe(t, f)

		// Assert the pull error is preserved alongside the merged 5h window, stale sibling, and baseline timestamp.
		view := viewQuota(t, svc, true).Subscriptions[0]
		require.True(t, view.HasError)
		require.Equal(t, mo.Some(errProbe.Error()), view.Error)
		require.Equal(t, mo.Some(baselineAt), view.UpdatedAt)
		require.Equal(t, []domainquota.Window{freshFiveHour, weekly}, view.Groups[0].Windows)
	})
}

// TestFullTwoWindowSoleGroupPushRecovers verifies a push covering all known windows recovers and cancels debounce.
func TestFullTwoWindowSoleGroupPushRecovers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a complete two-window sole-group baseline followed by a failed pull and a pending post-turn timer.
		f := newFixture(t)
		svc := newTestService(t, f, oneBackend())
		release := svc.AttachClient()
		defer release()
		fiveHour := quotaWindow("5h", 5*time.Hour, 80)
		weekly := quotaWindow("wk", 7*24*time.Hour, 70)
		nextProbe(t, f).reply <- successfulProbe(quotaGroup("codex", fiveHour, weekly))
		noProbe(t, f)

		require.NoError(t, svc.RefreshQuota(t.Context()))
		nextProbe(t, f).reply <- probeReply{
			result: ProbeResult{},
			err:    PermanentProbeError(errProbe),
		}
		noProbe(t, f)
		svc.NotifyTurnSettled(testDriver, []byte("one"))
		require.NotNil(t, f.push)

		// Act: push updated measurements covering both known windows (matching one by key and one by duration).
		time.Sleep(time.Second)
		freshFiveHour := quotaWindow("5h", 5*time.Hour, 45)
		freshWeekly := quotaWindow("weekly-alt", 7*24*time.Hour, 55)
		push := observation("one", quotaGroup("codex", freshFiveHour, freshWeekly))
		f.push(push)
		time.Sleep(6 * time.Second)

		// Assert the error cleared, timestamp advanced, both windows updated, and the pending pull was canceled.
		noProbe(t, f)
		view := viewQuota(t, svc, true).Subscriptions[0]
		require.False(t, view.HasError)
		require.Equal(t, mo.Some(push.ObservedAt), view.UpdatedAt)
		require.Equal(t, []domainquota.Window{freshFiveHour, freshWeekly}, view.Groups[0].Windows)
	})
}
