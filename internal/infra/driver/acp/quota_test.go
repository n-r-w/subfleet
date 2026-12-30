//go:build !integration

package acp

import (
	"encoding/json/v2"
	"errors"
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

	// Act and assert ResolveSubscription merges DefaultEnv beneath Backend.Env and skips non-quota/unknown profiles.
	quotaProf.MockQuotaProfile.EXPECT().ResolveQuota(wantSelectors).Return(wantDesc, true)
	desc, ok := svc.ResolveSubscription(backend)
	require.True(t, ok)
	require.Equal(t, wantDesc, desc)

	_, ok = svc.ResolveSubscription(policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Generic,
		Bin:       "/bin/generic",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.False(t, ok)

	_, ok = svc.ResolveSubscription(policy.Backend{
		Driver:    driver.ACP,
		Profile:   "unknown",
		Bin:       "/bin/unknown",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.False(t, ok)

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

	// Act and assert ResolvePreparedSubscription matches ResolveSubscription and rejects generic or malformed snapshots.
	quotaProf.MockQuotaProfile.EXPECT().ResolveQuota(wantSelectors).Return(wantDesc, true)
	preparedDesc, ok := svc.ResolvePreparedSubscription(snapBytes)
	require.True(t, ok)
	require.Equal(t, wantDesc, preparedDesc)

	_, ok = svc.ResolvePreparedSubscription(genericSnapBytes)
	require.False(t, ok)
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
	_, ok = svc.ResolvePreparedSubscription(unknownSnapBytes)
	require.False(t, ok)
	_, ok = svc.ResolvePreparedSubscription([]byte(`not-json`))
	require.False(t, ok)

	// Act and assert ProbeQuota delegates to QuotaProfile and fails for non-quota or unknown profiles.
	wantResult := quotauc.ProbeResult{
		Unavailable: false,
		Snapshot:    mo.Some(domainquota.Snapshot{}),
	}
	quotaProf.MockQuotaProfile.EXPECT().ProbeQuota(gomock.Any(), wantSelectors).Return(wantResult, nil)
	gotResult, err := svc.ProbeQuota(t.Context(), backend)
	require.NoError(t, err)
	require.Equal(t, wantResult, gotResult)

	probeErr := errors.New("probe failed")
	quotaProf.MockQuotaProfile.EXPECT().ProbeQuota(gomock.Any(), wantSelectors).Return(quotauc.ProbeResult{}, probeErr)
	_, err = svc.ProbeQuota(t.Context(), backend)
	require.ErrorIs(t, err, probeErr)

	_, err = svc.ProbeQuota(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Generic,
		Bin:       "/bin/generic",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.Error(t, err)

	_, err = svc.ProbeQuota(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   "unknown",
		Bin:       "/bin/unknown",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.Error(t, err)
}
