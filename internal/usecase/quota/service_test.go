//go:build !integration

package quota

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
	"github.com/n-r-w/subfleet/internal/domain/settings"
)

const testDriver driver.Kind = "quota-test"

var errProbe = errors.New("provider failed: full diagnostic")

type probeRequest struct {
	ctx     context.Context
	backend config.Backend
	reply   chan probeReply
}

type probeReply struct {
	result ProbeResult
	err    error
}

type mockPushDriver struct {
	*MockCollector
	*MockPushCollector
}

type quotaFixture struct {
	ports     mockPushDriver
	reader    *MockSettingsReader
	registry  *MockPreferenceWakeSource
	notifier  *MockChangeNotifier
	requests  chan probeRequest
	push      func(PushObservation)
	revision  int64
	wake      chan struct{}
	prefs     settings.ResolvedNamespace
	readErr   error
	afterRead func()
	changed   chan struct{}
}

func newFixture(t *testing.T, disabled ...string) *quotaFixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	f := &quotaFixture{
		ports: mockPushDriver{
			MockCollector:     NewMockCollector(ctrl),
			MockPushCollector: NewMockPushCollector(ctrl),
		},
		reader:    NewMockSettingsReader(ctrl),
		registry:  NewMockPreferenceWakeSource(ctrl),
		notifier:  NewMockChangeNotifier(ctrl),
		requests:  make(chan probeRequest, 16),
		push:      nil,
		revision:  0,
		wake:      make(chan struct{}),
		prefs:     quotaPreferences(domainquota.DisplayModeRemaining, disabled),
		readErr:   nil,
		afterRead: nil,
		changed:   make(chan struct{}, 1),
	}
	f.registry.EXPECT().RegistryState().DoAndReturn(func() (int64, <-chan struct{}) {
		return f.revision, f.wake
	}).AnyTimes()
	f.reader.EXPECT().Resolve(gomock.Any(), domainquota.SettingsNamespaceSpec().Namespace, mo.None[string]()).
		DoAndReturn(func(context.Context, settings.Namespace, mo.Option[string]) (settings.ResolvedNamespace, error) {
			prefs, err := f.prefs, f.readErr
			if f.afterRead != nil {
				f.afterRead()
			}
			return prefs, err
		}).AnyTimes()
	f.ports.MockPushCollector.EXPECT().SubscribeQuotaPush(gomock.Any()).Do(func(push func(PushObservation)) {
		f.push = push
	}).AnyTimes()
	f.ports.MockCollector.EXPECT().ResolveSubscription(gomock.Any()).DoAndReturn(func(b config.Backend) (
		SubscriptionDescriptor, bool,
	) {
		return descriptor(string(b.Settings)), len(b.Settings) != 0
	}).AnyTimes()
	f.ports.MockCollector.EXPECT().ResolvePreparedSubscription(gomock.Any()).DoAndReturn(func(data []byte) (
		SubscriptionDescriptor, bool,
	) {
		return descriptor(string(data)), len(data) != 0
	}).AnyTimes()
	f.ports.MockCollector.EXPECT().ProbeQuota(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context,
		b config.Backend,
	) (ProbeResult, error) {
		reply := make(chan probeReply, 1)
		request := probeRequest{
			ctx:     ctx,
			backend: b,
			reply:   reply,
		}
		select {
		case f.requests <- request:
		case <-t.Context().Done():
			return ProbeResult{}, t.Context().Err()
		}
		// Simulate provider teardown continuing after the probe context is canceled.
		select {
		case r := <-reply:
			return r.result, r.err
		case <-t.Context().Done():
			return ProbeResult{}, t.Context().Err()
		}
	}).AnyTimes()
	f.notifier.EXPECT().NotifyQuotaChanged().Do(func() {
		select {
		case f.changed <- struct{}{}:
		default:
		}
	}).AnyTimes()
	return f
}

func newTestService(t *testing.T, f *quotaFixture, cfg config.Config) *Service {
	t.Helper()
	svc, err := New(t.Context(), cfg, map[driver.Kind]Collector{testDriver: f.ports}, f.reader, f.registry, f.notifier)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Second)
		defer cancel()
		require.NoError(t, svc.Close(ctx))
	})
	return svc
}

func quotaPreferences(mode domainquota.DisplayMode, disabled []string) settings.ResolvedNamespace {
	return settings.ResolveNamespace(domainquota.SettingsNamespaceSpec(), settings.ScopeGlobal, mo.None[string](),
		map[string]settings.Value{
			"display_mode": settings.StringValue(
				string(mode),
			),
			"disabled_subscriptions": settings.StringListValue(disabled),
		}, nil)
}

func setPreferences(f *quotaFixture, mode domainquota.DisplayMode, disabled ...string) {
	f.prefs = quotaPreferences(mode, disabled)
	f.revision++
	previous := f.wake
	f.wake = make(chan struct{})
	close(previous)
}

func descriptor(id string) SubscriptionDescriptor {
	return SubscriptionDescriptor{
		SubscriptionID:     id,
		ProviderLabel:      "Provider",
		ShortProviderLabel: "P",
	}
}

func backend(bin, id string) config.Backend {
	return config.Backend{
		Driver:    testDriver,
		Profile:   "",
		Bin:       bin,
		ExtraArgs: nil,
		Env:       nil,
		Settings:  []byte(id),
	}
}

func configuration(backends map[string]config.Backend) config.Config {
	var cfg config.Config
	cfg.Backends = backends
	return cfg
}

func oneBackend() config.Config {
	return configuration(map[string]config.Backend{"alpha": backend("alpha-bin", "one")})
}

func nextProbe(t *testing.T, f *quotaFixture) probeRequest {
	t.Helper()
	synctest.Wait()
	select {
	case req := <-f.requests:
		return req
	default:
		require.FailNow(t, "expected a quota probe")
		return probeRequest{}
	}
}

func noProbe(t *testing.T, f *quotaFixture) {
	t.Helper()
	synctest.Wait()
	select {
	case req := <-f.requests:
		req.reply <- probeReply{}
		require.FailNow(t, "unexpected quota probe", req.backend.Bin)
	default:
	}
}

func quotaWindow(key string, duration time.Duration, left int) domainquota.Window {
	return domainquota.Window{
		Key:              key,
		Label:            key,
		Duration:         duration,
		RemainingPercent: left,
		ResetAt:          mo.None[time.Time](),
	}
}

func quotaGroup(id string, windows ...domainquota.Window) domainquota.Group {
	return domainquota.Group{
		ID:          id,
		Name:        id,
		Description: mo.Some("Models"),
		Windows:     windows,
	}
}

func successfulProbe(groups ...domainquota.Group) probeReply {
	return probeReply{
		result: ProbeResult{
			Unavailable: false,
			Snapshot: mo.Some(domainquota.Snapshot{
				UpdatedAt: time.Now(),
				Groups:    groups,
				Plan:      mo.Some("Standard"),
				Credits: mo.Some(domainquota.Credits{
					Unlimited: false,
					Balance:   mo.Some("10"),
				}),
			}),
		},
		err: nil,
	}
}

func viewQuota(t *testing.T, svc *Service, detail bool) webcontroller.QuotaView {
	t.Helper()
	view, err := svc.GetQuota(t.Context(), detail)
	require.NoError(t, err)
	return view
}

// TestDiscoveryAndLabels checks representative selection and labels after auth classification.
func TestDiscoveryAndLabels(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange candidates sharing one subscription, a second subscription, and an unsupported backend.
		f := newFixture(t)
		cfg := configuration(map[string]config.Backend{
			"zeta": backend("duplicate", "one"), "alpha": backend("representative", "one"),
			"beta": backend("other", "two"), "unsupported": backend("never", ""),
		})
		svc := newTestService(t, f, cfg)
		// Act and assert: startup only discovers candidates; attaching launches discovery probes.
		svc.Start()
		noProbe(t, f)
		require.Empty(t, viewQuota(t, svc, false).Subscriptions)
		release := svc.AttachClient()
		defer release()
		first, second := nextProbe(t, f), nextProbe(t, f)
		require.True(t, viewQuota(t, svc, false).Refreshing)
		require.ElementsMatch(t, []string{"representative", "other"}, []string{first.backend.Bin, second.backend.Bin})
		for _, req := range []probeRequest{first, second} {
			if req.backend.Bin == "other" {
				req.reply <- probeReply{
					result: ProbeResult{
						Unavailable: true,
						Snapshot:    mo.None[domainquota.Snapshot](),
					},
					err: nil,
				}
			} else {
				req.reply <- successfulProbe(quotaGroup("primary", quotaWindow("daily", 24*time.Hour, 70)))
			}
		}
		// Assert the omitted auth mode does not force backend-name labels.
		noProbe(t, f)
		view := viewQuota(t, svc, false)
		require.False(t, view.Refreshing)
		require.Len(t, view.Subscriptions, 1)
		require.Equal(t, "Provider", view.Subscriptions[0].Name)
		require.Equal(t, "P", view.Subscriptions[0].ShortName)
		require.Equal(t, 70, view.Subscriptions[0].SummaryWindows[0].RemainingPercent)
		require.True(t, view.Subscriptions[0].Credits.IsNone())
		require.Empty(t, view.Subscriptions[0].Groups)
		require.Equal(t, view.Subscriptions[0].UpdatedAt, view.UpdatedAt)
	})
}

// TestPreferenceBarrier checks disabled precedence, synchronous writes, and non-overlapping restart.
func TestPreferenceBarrier(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a saved disable and leave the watcher stopped to isolate synchronous admission.
		f := newFixture(t, "one", "absent")
		svc := newTestService(t, f, oneBackend())
		require.NoError(t, svc.RefreshQuota(t.Context()))
		noProbe(t, f)
		initial := viewQuota(t, svc, false)
		require.Len(t, initial.Subscriptions, 1)
		require.False(t, initial.Subscriptions[0].Enabled)
		require.ElementsMatch(t, []string{"one", "absent"}, initial.DisabledSubscriptions)
		setPreferences(f, domainquota.DisplayModeUsed)
		release := svc.AttachClient()
		defer release()
		old := nextProbe(t, f)
		// Act: disable, request a manual refresh, then re-enable before the old probe exits.
		setPreferences(f, domainquota.DisplayModeUsed, "one")
		require.NoError(t, svc.RefreshQuota(t.Context()))
		require.ErrorIs(t, old.ctx.Err(), context.Canceled)
		noProbe(t, f)
		setPreferences(f, domainquota.DisplayModeUsed)
		require.NoError(t, svc.RefreshQuota(t.Context()))
		noProbe(t, f)
		old.reply <- successfulProbe()
		// Assert the retired result cannot publish; queued work waits and starts once.
		fresh := nextProbe(t, f)
		view := viewQuota(t, svc, true)
		require.Equal(t, domainquota.DisplayModeUsed, view.DisplayMode)
		require.Empty(t, view.Subscriptions)
		fresh.reply <- successfulProbe()
		noProbe(t, f)
		require.Len(t, viewQuota(t, svc, true).Subscriptions, 1)
	})
}

// TestStartupReadError ensures probing cannot begin with unreadable preferences.
func TestStartupReadError(t *testing.T) {
	t.Parallel()
	// Arrange an unavailable settings store.
	f := newFixture(t)
	f.readErr = errProbe
	// Act and assert that the original cause survives startup failure.
	svc, err := New(
		t.Context(),
		oneBackend(),
		map[driver.Kind]Collector{testDriver: f.ports},
		f.reader,
		f.registry,
		f.notifier,
	)
	require.ErrorIs(t, err, errProbe)
	require.Nil(t, svc)
}
