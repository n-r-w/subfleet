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
			err:    errProbe,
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
			err:    errProbe,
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
			err:    errProbe,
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
