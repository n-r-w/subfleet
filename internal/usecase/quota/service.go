package quota

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"time"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// Quota work, retry, and freshness intervals are independent of request deadlines.
const (
	defaultProbeTimeout      = 20 * time.Second
	defaultProbeMaxAttempts  = 3
	defaultProbeRetryInitial = 2 * time.Second
	defaultProbeRetryMax     = 5 * time.Second
	defaultProbeRetryMult    = 2.5
	defaultTurnDebounce      = 5 * time.Second
	defaultFreshnessWindow   = 60 * time.Second
	defaultAutoProbeCooldown = 60 * time.Second
	defaultPollInterval      = 5 * time.Minute
)

// Service coordinates subscription quota for the daemon.
type Service struct {
	collectors     map[driver.Kind]Collector
	settingsReader SettingsReader
	prefWake       PreferenceWakeSource
	notifier       ChangeNotifier
	// lifetime is canceled when the daemon stops admitting quota work.
	lifetime context.Context
	// cancel ends the lifetime and all active probe contexts.
	cancel context.CancelFunc
	// drained closes after shutdown has joined all background workers.
	drained chan struct{}
	// workers tracks the preference watcher, ticker, debounce callbacks, and probes.
	workers sync.WaitGroup
	// mu serializes candidate state, client counts, and admission.
	mu sync.Mutex
	// entries includes removed candidates only while their probes drain.
	entries map[string]*subscriptionEntry
	// prefs holds the last successfully read quota preferences.
	prefs preferences
	// appliedPrefRev is the registry revision before the last applied read.
	appliedPrefRev int64
	// connectedClients counts clients requesting automatic quota updates.
	connectedClients int
	// stopPolling identifies the current polling loop and signals it to exit when closed.
	stopPolling chan struct{}
	// started records whether the preference watcher has been launched.
	started bool
	// closing fences all further work and cache mutations.
	closing bool
}

// Verify that the coordinator satisfies its web, stream, execution, and reload consumer ports.
var (
	_ webcontroller.QuotaUsecase    = (*Service)(nil)
	_ webmonitor.QuotaClientTracker = (*Service)(nil)
	_ execution.QuotaTurnNotifier   = (*Service)(nil)
	_ daemon.QuotaConfigSync        = (*Service)(nil)
)

// New discovers configured subscriptions and resolves their saved preferences without probing providers.
func New(ctx context.Context, cfg config.Config, collectors map[driver.Kind]Collector, settingsReader SettingsReader,
	prefWake PreferenceWakeSource, notifier ChangeNotifier,
) (*Service, error) {
	revision, _ := prefWake.RegistryState()
	prefs, err := readPreferences(ctx, settingsReader)
	if err != nil {
		return nil, fmt.Errorf("load quota preferences: %w", err)
	}
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &Service{
		collectors:       maps.Clone(collectors),
		settingsReader:   settingsReader,
		prefWake:         prefWake,
		notifier:         notifier,
		lifetime:         lifetime,
		cancel:           cancel,
		drained:          make(chan struct{}),
		workers:          sync.WaitGroup{},
		mu:               sync.Mutex{},
		entries:          discover(cfg, collectors),
		prefs:            prefs,
		appliedPrefRev:   revision,
		connectedClients: 0,
		stopPolling:      nil,
		started:          false,
		closing:          false,
	}
	for _, collector := range s.collectors {
		if push, ok := collector.(PushCollector); ok {
			push.SubscribeQuotaPush(s.observePush)
		}
	}
	return s, nil
}

// Start watches for preference changes for the daemon lifetime.
func (s *Service) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started || s.closing {
		return
	}
	s.started = true
	s.workers.Go(s.watchPreferences)
}

// BeginShutdown stops quota work admission and cancels active probes.
func (s *Service) BeginShutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	s.closing = true
	s.cancel()
	s.stopPollingLocked()
	for _, entry := range s.entries {
		s.stopDebounceLocked(entry)
		s.stopCooldownLocked(entry)
	}
	go func() {
		s.workers.Wait()
		close(s.drained)
	}()
}

// Close drains quota workers or returns when the supplied context expires.
func (s *Service) Close(ctx context.Context) error {
	s.BeginShutdown()
	select {
	case <-s.drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
