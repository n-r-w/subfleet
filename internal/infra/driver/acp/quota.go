package acp

import (
	"context"
	"fmt"
	"slices"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// ResolveSubscription derives a subscription descriptor from a configured ACP backend.
func (s *Service) ResolveSubscription(backend policy.Backend) (quotauc.SubscriptionDescriptor, bool) {
	reg, err := s.lookupProfile(backend.Profile)
	if err != nil {
		return quotauc.SubscriptionDescriptor{}, false
	}
	qp, ok := reg.Profile.(QuotaProfile)
	if !ok {
		return quotauc.SubscriptionDescriptor{}, false
	}
	return qp.ResolveQuota(QuotaSelectors{
		Executable: backend.Bin,
		Env:        mergeProfileEnv(reg.DefaultEnv, backend.Env),
		ExtraArgs:  slices.Clone(backend.ExtraArgs),
	})
}

// ResolvePreparedSubscription derives a subscription descriptor from a frozen ACP launch snapshot.
func (s *Service) ResolvePreparedSubscription(launchSnapshot []byte) (quotauc.SubscriptionDescriptor, bool) {
	snapshot, err := decodeLaunchSnapshot(launchSnapshot)
	if err != nil {
		return quotauc.SubscriptionDescriptor{}, false
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return quotauc.SubscriptionDescriptor{}, false
	}
	qp, ok := reg.Profile.(QuotaProfile)
	if !ok {
		return quotauc.SubscriptionDescriptor{}, false
	}
	return qp.ResolveQuota(QuotaSelectors{
		Executable: snapshot.Executable,
		Env:        mergeProfileEnv(reg.DefaultEnv, snapshot.Env),
		ExtraArgs:  slices.Clone(snapshot.ExtraArgs),
	})
}

// ProbeQuota collects subscription quota for a configured ACP backend through its registered profile.
func (s *Service) ProbeQuota(ctx context.Context, backend policy.Backend) (quotauc.ProbeResult, error) {
	reg, err := s.lookupProfile(backend.Profile)
	if err != nil {
		return quotauc.ProbeResult{}, err
	}
	qp, ok := reg.Profile.(QuotaProfile)
	if !ok {
		return quotauc.ProbeResult{}, fmt.Errorf("ACP profile %q does not support quota probing", backend.Profile)
	}
	return qp.ProbeQuota(ctx, QuotaSelectors{
		Executable: backend.Bin,
		Env:        mergeProfileEnv(reg.DefaultEnv, backend.Env),
		ExtraArgs:  slices.Clone(backend.ExtraArgs),
	})
}
