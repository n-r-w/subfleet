package quota

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/samber/mo"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
)

// GetQuota reads a cached quota summary or detail view with the current shared preferences.
func (s *Service) GetQuota(ctx context.Context, detail bool) (webcontroller.QuotaView, error) {
	_ = s.lockWithPreferences(ctx)
	defer s.mu.Unlock()

	view := webcontroller.QuotaView{
		DisplayMode:           s.prefs.mode,
		UpdatedAt:             mo.None[time.Time](),
		Refreshing:            false,
		DisabledSubscriptions: s.prefs.disabledIDs(),
		Subscriptions:         []webcontroller.QuotaSubscriptionView{},
	}
	entries, providers := s.visibleEntriesLocked(&view)
	slices.SortFunc(entries, func(a, b *subscriptionEntry) int {
		return cmp.Or(
			cmp.Compare(a.descriptor.ProviderLabel, b.descriptor.ProviderLabel),
			cmp.Compare(a.displayName(providers), b.displayName(providers)),
			cmp.Compare(a.descriptor.SubscriptionID, b.descriptor.SubscriptionID),
		)
	})
	for _, entry := range entries {
		view.Subscriptions = append(view.Subscriptions, entry.project(
			providers, s.prefs.enabled(entry.descriptor.SubscriptionID), detail,
		))
	}
	return view, nil
}

// visibleEntriesLocked collects visible candidates, provider counts, and aggregate refresh status.
func (s *Service) visibleEntriesLocked(
	view *webcontroller.QuotaView,
) (entries []*subscriptionEntry, providers map[string]int) {
	entries = make([]*subscriptionEntry, 0, len(s.entries))
	providers = make(map[string]int)
	for id, entry := range s.entries {
		if len(entry.backends) == 0 {
			continue
		}
		enabled := s.prefs.enabled(id)
		if enabled && entry.state != candidateUnavailable && entry.activeProbe != nil {
			view.Refreshing = true
		}
		if enabled && entry.state != candidateEligible {
			continue
		}
		entries = append(entries, entry)
		providers[entry.descriptor.ProviderLabel]++
		if updated, ok := entry.lastSuccessAt.Get(); enabled && ok &&
			(view.UpdatedAt.IsNone() || updated.After(view.UpdatedAt.OrEmpty())) {
			view.UpdatedAt = entry.lastSuccessAt
		}
	}
	return entries, providers
}
