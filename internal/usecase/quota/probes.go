package quota

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// refreshReason determines whether an admission bypasses freshness and coalesces with active work.
type refreshReason uint8

// Refresh sources differ in whether an already-running probe can satisfy them.
const (
	refreshFreshness refreshReason = iota
	refreshPeriodic
	refreshTurn
	refreshManual
)

// missingSnapshotError describes a collector result with neither measurement, classification, nor error.
const missingSnapshotError = "quota probe returned no snapshot"

// probeSlot retains ownership until the probe has returned, including cancellation cleanup.
type probeSlot struct {
	// generation is the entry generation at admission.
	generation uint64
	// cancel ends the provider request and releases the timeout timer.
	cancel context.CancelFunc
	// pushedWindows accumulates pushed window deltas per group ID after admission.
	pushedWindows map[string][]domainquota.Window
	// pushedPlan protects newer plan data from this pull result.
	pushedPlan bool
	// pushedCredits protects newer credits data from this pull result.
	pushedCredits bool
	// completePush reports a verified newer observation that can satisfy this request.
	completePush bool
	// offlineSettlement prevents an older pull from making the cache fresh after an offline turn.
	offlineSettlement bool
}

// recordPush protects only the windows and metadata that a session updated during a pull.
func (slot *probeSlot) recordPush(group mo.Option[string], obs PushObservation, complete bool) {
	if id, ok := group.Get(); ok {
		var windows []domainquota.Window
		if pushedGroup, hasGroup := obs.Group.Get(); hasGroup {
			windows = pushedGroup.Windows
		}
		slot.pushedWindows[id] = mergeWindows(slot.pushedWindows[id], windows)
	}
	slot.pushedPlan = slot.pushedPlan || obs.Plan.IsSome()
	slot.pushedCredits = slot.pushedCredits || obs.Credits.IsSome()
	slot.completePush = slot.completePush || complete
}

// RefreshQuota requests a forced asynchronous refresh, coalescing over active probes.
func (s *Service) RefreshQuota(ctx context.Context) error {
	prefErr := s.lockWithPreferences(ctx)
	defer s.mu.Unlock()
	if s.closing {
		return context.Canceled
	}
	if prefErr != nil {
		return prefErr
	}
	s.refreshAllLocked(refreshManual)
	return nil
}

// refreshAllLocked admits refreshes for every eligible configured candidate.
func (s *Service) refreshAllLocked(reason refreshReason) {
	for _, entry := range s.entries {
		s.admitLocked(entry, reason)
	}
}

// canRefreshLocked reports whether a candidate may accept quota work.
func (s *Service) canRefreshLocked(entry *subscriptionEntry) bool {
	return !s.closing && entry != nil && len(entry.backends) != 0 &&
		s.prefs.enabled(entry.descriptor.SubscriptionID) && entry.state != candidateUnavailable
}

// admitLocked starts one worker or remembers work that the active slot cannot satisfy.
func (s *Service) admitLocked(entry *subscriptionEntry, reason refreshReason) {
	if !s.canRefreshLocked(entry) || (reason != refreshManual && s.connectedClients == 0) {
		return
	}
	if reason == refreshFreshness && entry.fresh(time.Now()) {
		return
	}
	if slot := entry.activeProbe; slot != nil {
		if slot.generation != entry.generation || slot.offlineSettlement || reason == refreshTurn {
			entry.pendingRefresh = true
			entry.pendingForce = entry.pendingForce || reason != refreshFreshness
			entry.pendingManual = entry.pendingManual || reason == refreshManual
		}
		return
	}
	backend := entry.probeBackend
	collector := s.collectors[backend.Driver]
	ctx, cancel := context.WithTimeout(s.lifetime, defaultProbeTimeout)
	slot := &probeSlot{
		generation:        entry.generation,
		cancel:            cancel,
		pushedWindows:     make(map[string][]domainquota.Window),
		pushedPlan:        false,
		pushedCredits:     false,
		completePush:      false,
		offlineSettlement: false,
	}
	entry.activeProbe = slot
	s.workers.Go(func() { s.runProbe(ctx, entry, slot, collector, backend) })
	s.notifier.NotifyQuotaChanged()
}

// retireLocked cancels the current generation without clearing its occupied slot.
func (s *Service) retireLocked(entry *subscriptionEntry) {
	entry.generation++
	if entry.activeProbe != nil {
		entry.activeProbe.cancel()
	}
	s.stopDebounceLocked(entry)
}

// runProbe executes outside the coordinator lock and publishes through the slot owner.
func (s *Service) runProbe(ctx context.Context, entry *subscriptionEntry, slot *probeSlot, collector Collector,
	backend config.Backend,
) {
	var result ProbeResult
	err := ctx.Err()
	if err == nil {
		result, err = collector.ProbeQuota(ctx, backend)
	}
	slot.cancel()
	s.finishProbe(entry, slot, result, err)
}

// finishProbe drains even retired work and starts queued demand only after the old provider has exited.
func (s *Service) finishProbe(entry *subscriptionEntry, slot *probeSlot, result ProbeResult, err error) {
	prefErr := s.lockWithPreferences(s.lifetime)
	defer s.mu.Unlock()
	if entry.activeProbe != slot {
		return
	}
	entry.activeProbe = nil
	if len(entry.backends) == 0 {
		delete(s.entries, entry.descriptor.SubscriptionID)
		return
	}
	if s.closing {
		return
	}
	if slot.generation == entry.generation {
		entry.applyProbeResult(slot, result, err)
	}
	if prefErr == nil {
		s.admitPendingLocked(entry)
	} else {
		entry.clearPending()
	}
	if s.prefs.enabled(entry.descriptor.SubscriptionID) {
		s.notifier.NotifyQuotaChanged()
	}
}

// admitPendingLocked consumes queued demand with its original freshness and client policies.
func (s *Service) admitPendingLocked(entry *subscriptionEntry) {
	if !entry.pendingRefresh {
		return
	}
	reason := refreshFreshness
	switch {
	case entry.pendingManual:
		reason = refreshManual
	case entry.pendingForce:
		reason = refreshTurn
	}
	entry.clearPending()
	s.admitLocked(entry, reason)
}
