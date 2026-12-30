package codex

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"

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
