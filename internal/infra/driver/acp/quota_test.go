//go:build !integration

package acp

import (
	"encoding/json/v2"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// quotaProfileMock composes mockgen-generated Profile and QuotaProfile mocks.
type quotaProfileMock struct {
	*MockProfile
	*MockQuotaProfile
}

// TestServiceQuotaCollector verifies ResolveSubscription, ResolvePreparedSubscription, and ProbeQuota delegation.
func TestServiceQuotaCollector(t *testing.T) {
	t.Parallel()

	// Arrange an ACP service with one quota-capable profile (with DefaultEnv) and one plain profile.
	ctrl := gomock.NewController(t)
	quotaProf := &quotaProfileMock{
		MockProfile:      NewMockProfile(ctrl),
		MockQuotaProfile: NewMockQuotaProfile(ctrl),
	}
	plainProf := NewMockProfile(ctrl)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Antigravity: {
			Label: "antigravity",
			DefaultEnv: map[string]string{
				"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
				"SHARED":                      "default",
			},
			Profile: quotaProf,
		},
		driver.Generic: {
			Label:      "generic",
			DefaultEnv: nil,
			Profile:    plainProf,
		},
	}, "test")

	backend := policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "/usr/local/bin/agy",
		ExtraArgs: []string{"--gemini-dir", "/tmp/home"},
		Env: map[string]string{
			"SHARED":          "override",
			"GEMINI_CLI_HOME": "/tmp/env-home",
		},
		Settings: nil,
	}
	wantSelectors := QuotaSelectors{
		Executable: "/usr/local/bin/agy",
		Env: map[string]string{
			"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
			"SHARED":                      "override",
			"GEMINI_CLI_HOME":             "/tmp/env-home",
		},
		ExtraArgs: []string{"--gemini-dir", "/tmp/home"},
	}
	wantDesc := quotauc.SubscriptionDescriptor{
		SubscriptionID:     "antigravity:1234567890ab",
		ProviderLabel:      "Antigravity",
		ShortProviderLabel: "AGY",
	}

	// Act by resolving quota descriptors for quota-capable, generic, and unknown profiles.
	quotaProf.MockQuotaProfile.EXPECT().ResolveQuota(wantSelectors).Return(wantDesc, true)
	desc, ok := svc.ResolveSubscription(backend)
	_, genericOK := svc.ResolveSubscription(policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Generic,
		Bin:       "/bin/generic",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	_, unknownOK := svc.ResolveSubscription(policy.Backend{
		Driver:    driver.ACP,
		Profile:   "unknown",
		Bin:       "/bin/unknown",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})

	// Assert ResolveSubscription merges DefaultEnv beneath Backend.Env and skips non-quota or unknown profiles.
	require.True(t, ok)
	require.Equal(t, wantDesc, desc)
	require.False(t, genericOK)
	require.False(t, unknownOK)

	// Arrange a persisted ACP LaunchSnapshot for the quota-capable profile and one for the generic profile.
	snapBytes, err := json.Marshal(LaunchSnapshot{
		Profile:         driver.Antigravity,
		Executable:      "/usr/local/bin/agy",
		ExtraArgs:       []string{"--gemini-dir", "/tmp/home"},
		Env:             backend.Env,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)
	genericSnapBytes, err := json.Marshal(LaunchSnapshot{
		Profile:         driver.Generic,
		Executable:      "/bin/generic",
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)

	unknownSnapBytes, err := json.Marshal(LaunchSnapshot{
		Profile:         "unknown",
		Executable:      "/bin/unknown",
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)

	// Act by resolving prepared launch snapshots for quota-capable, generic, unknown, and malformed inputs.
	quotaProf.MockQuotaProfile.EXPECT().ResolveQuota(wantSelectors).Return(wantDesc, true)
	preparedDesc, preparedOK := svc.ResolvePreparedSubscription(snapBytes)
	_, genericPreparedOK := svc.ResolvePreparedSubscription(genericSnapBytes)
	_, unknownPreparedOK := svc.ResolvePreparedSubscription(unknownSnapBytes)
	_, malformedPreparedOK := svc.ResolvePreparedSubscription([]byte(`not-json`))

	// Assert ResolvePreparedSubscription matches ResolveSubscription and rejects generic, unknown, or malformed inputs.
	require.True(t, preparedOK)
	require.Equal(t, wantDesc, preparedDesc)
	require.False(t, genericPreparedOK)
	require.False(t, unknownPreparedOK)
	require.False(t, malformedPreparedOK)

	// Act by probing quota for quota-capable, generic, and unknown profiles.
	wantResult := quotauc.ProbeResult{
		Unavailable: false,
		Snapshot:    mo.Some(domainquota.Snapshot{}),
	}
	quotaProf.MockQuotaProfile.EXPECT().ProbeQuota(gomock.Any(), wantSelectors).Return(wantResult, nil)
	gotResult, err := svc.ProbeQuota(t.Context(), backend)
	_, genericProbeErr := svc.ProbeQuota(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Generic,
		Bin:       "/bin/generic",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	_, unknownProbeErr := svc.ProbeQuota(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   "unknown",
		Bin:       "/bin/unknown",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})

	// Assert ProbeQuota delegates to QuotaProfile and fails for non-quota or unknown profiles.
	require.NoError(t, err)
	require.Equal(t, wantResult, gotResult)
	require.Error(t, genericProbeErr)
	require.Error(t, unknownProbeErr)
}
