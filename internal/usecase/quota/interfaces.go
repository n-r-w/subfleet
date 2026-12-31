// Package quota coordinates subscription discovery, refresh, and cached quota views.
package quota

import (
	"context"
	"errors"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
	"github.com/n-r-w/subfleet/internal/domain/settings"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=quota -build_constraint=!integration

// permanentProbeError marks a probe failure that will not succeed on immediate automatic retry.
type permanentProbeError struct {
	// err is the underlying user-facing error whose message and cause remain unchanged.
	err error
}

// Error returns the wrapped error text without adding internal wrapper prefixes.
func (e permanentProbeError) Error() string { return e.err.Error() }

// Unwrap exposes the underlying error for standard inspection and logging.
func (e permanentProbeError) Unwrap() error { return e.err }

// PermanentProbeError marks err so the coordinator surfaces it immediately without automatic retries.
func PermanentProbeError(err error) error {
	if err == nil {
		return nil
	}
	return permanentProbeError{err: err}
}

// isPermanentProbeError reports whether err was marked non-retryable by a collector.
func isPermanentProbeError(err error) bool {
	_, ok := errors.AsType[permanentProbeError](err)
	return ok
}

// SubscriptionDescriptor identifies a candidate and its provider display labels.
type SubscriptionDescriptor struct {
	// SubscriptionID identifies the effective subscription across configured backends.
	SubscriptionID string
	// ProviderLabel is the full provider name.
	ProviderLabel string
	// ShortProviderLabel is the compact provider name.
	ShortProviderLabel string
}

// ProbeResult reports either a measured snapshot or explicit non-subscription authentication.
type ProbeResult struct {
	// Unavailable indicates authentication that does not use a subscription.
	Unavailable bool
	// Snapshot contains a complete successful measurement.
	Snapshot mo.Option[domainquota.Snapshot]
}

// PushObservation contains fields reported by an active backend session.
type PushObservation struct {
	// SubscriptionID identifies the subscription frozen into the session launch.
	SubscriptionID string
	// ObservedAt is the time the update was received.
	ObservedAt time.Time
	// Group contains the updated bucket and its reported windows.
	Group mo.Option[domainquota.Group]
	// Plan contains a reported plan; absence leaves the cached plan unchanged.
	Plan mo.Option[string]
	// Credits contains reported credits; absence leaves the cached credits unchanged.
	Credits mo.Option[domainquota.Credits]
}

// Collector resolves subscriptions and reads quota through a driver.
type Collector interface {
	// ResolveSubscription discovers a candidate without invoking the provider.
	ResolveSubscription(backend config.Backend) (SubscriptionDescriptor, bool)
	// ResolvePreparedSubscription identifies the subscription used by a prepared launch.
	ResolvePreparedSubscription(launchSnapshot []byte) (SubscriptionDescriptor, bool)
	// ProbeQuota reads subscription quota with the provided lifetime bound.
	ProbeQuota(ctx context.Context, backend config.Backend) (ProbeResult, error)
}

// PushCollector is the optional capability to deliver observations from active sessions.
type PushCollector interface {
	// SubscribeQuotaPush registers the daemon's observation callback.
	SubscribeQuotaPush(onUpdate func(PushObservation))
}

// SettingsReader supplies effective shared settings.
type SettingsReader interface {
	// Resolve reads one settings namespace at the requested scope.
	Resolve(
		ctx context.Context,
		ns settings.Namespace,
		projectKey mo.Option[string],
	) (settings.ResolvedNamespace, error)
}

// PreferenceWakeSource exposes shared settings invalidation.
type PreferenceWakeSource interface {
	// RegistryState returns the latest revision and a channel closed on the next change.
	RegistryState() (revision int64, wake <-chan struct{})
}

// ChangeNotifier publishes changes to cached quota or preferences.
type ChangeNotifier interface {
	// NotifyQuotaChanged invalidates readers of the quota view.
	NotifyQuotaChanged()
}
