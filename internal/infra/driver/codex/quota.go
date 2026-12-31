package codex

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"log/slog"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	codexquota "github.com/n-r-w/subfleet/internal/infra/driver/codex/quota"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// ResolveSubscription derives the effective Codex subscription identity from backend configuration.
func (*Service) ResolveSubscription(backend config.Backend) (quotauc.SubscriptionDescriptor, bool) {
	return codexquota.ResolveBackend(backend)
}

// ResolvePreparedSubscription derives the frozen Codex subscription identity from a prepared launch snapshot.
func (*Service) ResolvePreparedSubscription(launchSnapshot []byte) (quotauc.SubscriptionDescriptor, bool) {
	trimmed := bytes.TrimSpace(launchSnapshot)
	if len(trimmed) == 0 || jsontext.Value(trimmed).Kind() != '{' {
		return quotauc.SubscriptionDescriptor{}, false
	}
	var snapshot launch.Snapshot
	if err := json.Unmarshal(trimmed, &snapshot); err != nil {
		return quotauc.SubscriptionDescriptor{}, false
	}
	return codexquota.ResolveEnv(snapshot.Env), true
}

// ProbeQuota runs an isolated short-lived Codex app-server probe to read current subscription quota.
func (s *Service) ProbeQuota(ctx context.Context, backend config.Backend) (quotauc.ProbeResult, error) {
	return codexquota.Probe(ctx, backend, s.clientVersion)
}

// SubscribeQuotaPush registers the callback receiving passive rate-limit updates from active handles.
func (s *Service) SubscribeQuotaPush(onUpdate func(quotauc.PushObservation)) {
	s.quotaPushMu.Lock()
	s.quotaPush = onUpdate
	s.quotaPushMu.Unlock()
}

// loadQuotaPush returns the currently registered passive quota callback, if any.
func (s *Service) loadQuotaPush() func(quotauc.PushObservation) {
	s.quotaPushMu.RLock()
	fn := s.quotaPush
	s.quotaPushMu.RUnlock()
	return fn
}

// rateLimitsPushHandler builds the passive rate-limit notification callback for a handle's frozen environment.
// It returns nil when passive push is disabled or CODEX_HOME is an indeterminate relative path.
func rateLimitsPushHandler(
	env map[string]string,
	loadQuotaPush func() func(quotauc.PushObservation),
) func(context.Context, jsontext.Value) error {
	if loadQuotaPush == nil {
		return nil
	}
	subscriptionID, ok := codexquota.ResolvePushSubscriptionID(env)
	if !ok {
		return nil
	}
	return func(obsCtx context.Context, raw jsontext.Value) error {
		sink := loadQuotaPush()
		if sink == nil {
			return nil
		}
		obs, err := codexquota.DecodeRateLimitsNotification(subscriptionID, raw, time.Now().UTC())
		if err != nil {
			const (
				warnMsg           = "Ignoring malformed Codex rate limits notification"
				logKeySubID       = "subscription_id"
				logKeyPushFailure = "error"
			)
			slog.WarnContext(obsCtx, warnMsg, logKeySubID, subscriptionID, logKeyPushFailure, err)
			return nil
		}
		sink(obs)
		return nil
	}
}
