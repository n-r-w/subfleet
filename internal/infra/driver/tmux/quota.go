package tmux

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// ResolveSubscription derives a subscription descriptor from a configured terminal backend.
func (s *Service) ResolveSubscription(backend config.Backend) (quotauc.SubscriptionDescriptor, bool) {
	reg, qp, err := s.lookupQuotaProfile(backend.Profile)
	if err != nil {
		return quotauc.SubscriptionDescriptor{}, false
	}
	return qp.ResolveQuota(QuotaSelectors{
		Executable: backend.Bin,
		Env:        mergeProfileEnv(reg.DefaultEnv, backend.Env),
		ExtraArgs:  slices.Clone(backend.ExtraArgs),
	})
}

// ResolvePreparedSubscription derives a subscription descriptor from a frozen terminal launch snapshot.
func (s *Service) ResolvePreparedSubscription(raw []byte) (quotauc.SubscriptionDescriptor, bool) {
	var snapshot launchSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return quotauc.SubscriptionDescriptor{}, false
	}
	reg, qp, err := s.lookupQuotaProfile(snapshot.Profile)
	if err != nil {
		return quotauc.SubscriptionDescriptor{}, false
	}
	return qp.ResolveQuota(QuotaSelectors{
		Executable: snapshot.Executable,
		Env:        mergeProfileEnv(reg.DefaultEnv, snapshot.Env),
		ExtraArgs:  slices.Clone(snapshot.ExtraArgs),
	})
}

// ProbeQuota collects subscription quota for a configured terminal backend without touching tmux.
func (s *Service) ProbeQuota(ctx context.Context, backend config.Backend) (quotauc.ProbeResult, error) {
	reg, qp, err := s.lookupQuotaProfile(backend.Profile)
	if err != nil {
		return quotauc.ProbeResult{}, err
	}
	return qp.ProbeQuota(ctx, QuotaSelectors{
		Executable: backend.Bin,
		Env:        mergeProfileEnv(reg.DefaultEnv, backend.Env),
		ExtraArgs:  slices.Clone(backend.ExtraArgs),
	})
}

// lookupQuotaProfile resolves a registered terminal profile's default route as a QuotaProfile.
func (s *Service) lookupQuotaProfile(kind driver.ProfileKind) (ProfileRegistration, QuotaProfile, error) {
	reg, ok := s.profiles[kind]
	if !ok {
		return ProfileRegistration{}, nil, fmt.Errorf("unknown terminal profile %q", kind)
	}
	prof, ok := reg.Compatibility.Default()
	if !ok {
		return ProfileRegistration{}, nil, fmt.Errorf("terminal profile %q has no compatibility routes", kind)
	}
	qp, ok := prof.(QuotaProfile)
	if !ok {
		return ProfileRegistration{}, nil, fmt.Errorf("terminal profile %q does not support quota probing", kind)
	}
	return reg, qp, nil
}

// mergeProfileEnv layers operator environment overrides over profile defaults.
func mergeProfileEnv(defaults, overrides map[string]string) map[string]string {
	if len(defaults) == 0 && len(overrides) == 0 {
		return nil
	}
	merged := make(map[string]string, len(defaults)+len(overrides))
	maps.Copy(merged, defaults)
	maps.Copy(merged, overrides)
	return merged
}
