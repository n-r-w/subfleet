package antigravity

import (
	"context"

	agquota "github.com/n-r-w/subfleet/internal/infra/antigravity/quota"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// ResolveQuota derives Antigravity's subscription descriptor from effective ACP CLI selectors.
func (*profile) ResolveQuota(selectors acp.QuotaSelectors) (quotauc.SubscriptionDescriptor, bool) {
	return agquota.Resolve(agquota.Selectors(selectors)), true
}

// ProbeQuota reads Antigravity subscription quota for effective ACP CLI selectors.
func (*profile) ProbeQuota(ctx context.Context, selectors acp.QuotaSelectors) (quotauc.ProbeResult, error) {
	return agquota.Probe(ctx, agquota.Selectors(selectors))
}
