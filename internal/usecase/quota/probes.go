package quota

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// refreshReason orders admission and queued refresh demand by freshness and client policy.
type refreshReason uint8

// Refresh sources escalate monotonically from none through manual.
const (
	refreshNone refreshReason = iota
	refreshFreshness
	refreshPeriodic
	refreshForced
	refreshManual
)

// Probe diagnostic and warning constants.
const (
	missingSnapshotError  = "quota probe returned no snapshot"
	probeAttemptFailedMsg = "quota probe attempt failed"
)

// probeSlot retains ownership until the probe has returned, including cancellation cleanup.
type probeSlot struct {
	// subscriptionID identifies the probe in diagnostics without reading the mutable descriptor.
	subscriptionID string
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

// admitLocked starts one worker or defers work that an active slot or automatic cooldown cannot yet satisfy.
func (s *Service) admitLocked(entry *subscriptionEntry, reason refreshReason) {
	if !s.canRefreshLocked(entry) || (reason != refreshManual && s.connectedClients == 0) {
		return
	}
	now := time.Now()
	if reason == refreshFreshness && entry.fresh(now) {
		return
	}
	if slot := entry.activeProbe; slot != nil {
		if slot.generation != entry.generation || slot.offlineSettlement || reason == refreshForced {
			entry.pendingReason = max(entry.pendingReason, queuedReason(reason))
		}
		return
	}
	if reason != refreshManual {
		if wait := entry.autoCooldownRemaining(now); wait > 0 {
			entry.pendingReason = max(entry.pendingReason, queuedReason(reason))
			s.scheduleCooldownLocked(entry, wait)
			return
		}
	}
	// Starting a probe now satisfies any scheduled cooldown retry.
	s.stopCooldownLocked(entry)
	if reason == refreshManual && entry.pendingReason != refreshManual {
		entry.pendingReason = refreshNone
	}
	backend := entry.probeBackend
	collector := s.collectors[backend.Driver]
	slotCtx, cancel := context.WithCancel(s.lifetime)
	slot := &probeSlot{
		subscriptionID:    entry.descriptor.SubscriptionID,
		generation:        entry.generation,
		cancel:            cancel,
		pushedWindows:     make(map[string][]domainquota.Window),
		pushedPlan:        false,
		pushedCredits:     false,
		completePush:      false,
		offlineSettlement: false,
	}
	entry.activeProbe = slot
	s.workers.Go(func() { s.runProbe(slotCtx, entry, slot, collector, backend) })
	s.notifier.NotifyQuotaChanged()
}

// queuedReason maps periodic and forced refresh triggers onto the same queued priority class.
func queuedReason(reason refreshReason) refreshReason {
	if reason == refreshPeriodic {
		return refreshForced
	}
	return reason
}

// scheduleCooldownLocked arms one deferred admission timer for the remaining automatic probe cooldown.
func (s *Service) scheduleCooldownLocked(entry *subscriptionEntry, wait time.Duration) {
	if entry.cooldownTimer != nil {
		return
	}
	generation := entry.cooldownGen
	s.workers.Add(1)
	entry.cooldownTimer = time.AfterFunc(wait, func() {
		defer s.workers.Done()
		s.admitAfterCooldown(entry, generation)
	})
}

// stopCooldownLocked invalidates any pending automatic cooldown timer callback.
func (s *Service) stopCooldownLocked(entry *subscriptionEntry) {
	entry.cooldownGen++
	if entry.cooldownTimer != nil {
		if entry.cooldownTimer.Stop() {
			s.workers.Done()
		}
		entry.cooldownTimer = nil
	}
}

// admitAfterCooldown runs deferred automatic demand once the per-subscription CLI cooldown expires.
func (s *Service) admitAfterCooldown(entry *subscriptionEntry, generation uint64) {
	prefErr := s.lockWithPreferences(s.lifetime)
	defer s.mu.Unlock()
	if generation != entry.cooldownGen || s.closing {
		return
	}
	entry.cooldownTimer = nil
	if prefErr != nil {
		entry.pendingReason = refreshNone
		return
	}
	s.admitPendingLocked(entry)
}

// retireLocked cancels the current generation without clearing its occupied slot.
func (s *Service) retireLocked(entry *subscriptionEntry) {
	entry.generation++
	if entry.activeProbe != nil {
		entry.activeProbe.cancel()
	}
	s.stopDebounceLocked(entry)
	s.stopCooldownLocked(entry)
}

// runProbe executes bounded retryable attempts outside the coordinator lock and publishes through the slot owner.
func (s *Service) runProbe(slotCtx context.Context, entry *subscriptionEntry, slot *probeSlot, collector Collector,
	backend config.Backend,
) {
	bo := backoff.NewExponentialBackOff()
	bo.InitialInterval = defaultProbeRetryInitial
	bo.Multiplier = defaultProbeRetryMult
	bo.MaxInterval = defaultProbeRetryMax
	bo.RandomizationFactor = 0

	attempt := 0
	result, err := backoff.Retry(
		slotCtx,
		func() (ProbeResult, error) {
			attempt++
			if ctxErr := slotCtx.Err(); ctxErr != nil {
				return ProbeResult{}, backoff.Permanent(ctxErr)
			}
			attemptCtx, cancelAttempt := context.WithTimeout(slotCtx, defaultProbeTimeout)
			defer cancelAttempt()
			res, probeErr := collector.ProbeQuota(attemptCtx, backend)
			if probeErr == nil {
				return res, nil
			}
			if ctxErr := slotCtx.Err(); ctxErr != nil {
				return ProbeResult{}, backoff.Permanent(ctxErr)
			}
			permanent := isPermanentProbeError(probeErr)
			logProbeFailure(slotCtx, slot.subscriptionID, attempt, permanent, probeErr)
			if permanent {
				return ProbeResult{}, backoff.Permanent(probeErr)
			}
			return ProbeResult{}, probeErr
		},
		backoff.WithBackOff(bo),
		backoff.WithMaxTries(defaultProbeMaxAttempts),
	)
	if retryErr := backoff.AsRetryError(err); retryErr != nil {
		if ctxErr := slotCtx.Err(); ctxErr != nil {
			err = ctxErr
		} else if retryErr.LastErr != nil {
			err = retryErr.LastErr
		}
	}
	slot.cancel()
	s.finishProbe(entry, slot, result, err)
}

// logProbeFailure records complete raw probe diagnostics in structured daemon logs.
func logProbeFailure(ctx context.Context, subscriptionID string, attempt int, permanent bool, err error) {
	const (
		logKeySubscription = "subscription"
		logKeyAttempt      = "attempt"
		logKeyPermanent    = "permanent"
		logKeyError        = "error"
		logKeyCause        = "cause"
	)
	attrs := []any{
		logKeySubscription, subscriptionID,
		logKeyAttempt, attempt,
		logKeyPermanent, permanent,
		logKeyError, err.Error(),
	}
	if cause := unwrapDiagnosticCause(err); cause != nil && cause.Error() != err.Error() {
		attrs = append(attrs, logKeyCause, cause.Error())
	}
	slog.WarnContext(ctx, probeAttemptFailedMsg, attrs...)
}

// unwrapDiagnosticCause exposes the raw underlying cause behind a user-facing probe error for logging.
func unwrapDiagnosticCause(err error) error {
	if perm, ok := errors.AsType[permanentProbeError](err); ok {
		err = perm.err
	}
	return errors.Unwrap(err)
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
		entry.lastProbeFinishedAt = mo.Some(time.Now())
		entry.applyProbeResult(slot, result, err)
	}
	if prefErr == nil {
		s.admitPendingLocked(entry)
	} else {
		entry.pendingReason = refreshNone
	}
	if s.prefs.enabled(entry.descriptor.SubscriptionID) {
		s.notifier.NotifyQuotaChanged()
	}
}

// admitPendingLocked consumes queued demand with its original freshness and client policies.
func (s *Service) admitPendingLocked(entry *subscriptionEntry) {
	reason := entry.pendingReason
	if reason == refreshNone {
		return
	}
	entry.pendingReason = refreshNone
	s.admitLocked(entry, reason)
}
