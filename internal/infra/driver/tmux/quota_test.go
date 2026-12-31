//go:build !integration

package tmux

import (
	"encoding/json/v2"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// quotaProfileMock composes mockgen-generated Profile and QuotaProfile mocks.
type quotaProfileMock struct {
	*MockProfile
	*MockQuotaProfile
}

// TestServiceQuotaCollector verifies tmux.Service quota resolution, prepared snapshots, and probing without tmux.
func TestServiceQuotaCollector(t *testing.T) {
	t.Parallel()

	// Arrange a tmux service with one quota-capable profile, one plain profile, and one empty-route profile.
	ctrl := gomock.NewController(t)
	quotaProf := &quotaProfileMock{
		MockProfile:      NewMockProfile(ctrl),
		MockQuotaProfile: NewMockQuotaProfile(ctrl),
	}
	plainProf := NewMockProfile(ctrl)

	quotaTable, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "1.6.6", HandlerID: "h1", Verified: []string{"1.6.6"}, Operations: quotaProf},
	})
	require.NoError(t, err)
	plainTable, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "1.0.0", HandlerID: "h2", Verified: []string{"1.0.0"}, Operations: plainProf},
	})
	require.NoError(t, err)
	var emptyTable compat.Compatibility[Profile]

	const plainKind driver.ProfileKind = "plain"
	const emptyKind driver.ProfileKind = "empty"
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Antigravity: {
			Label: "Antigravity",
			DefaultEnv: map[string]string{
				"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
				"SHARED":                      "default",
			},
			Compatibility: quotaTable,
		},
		plainKind: {
			Label:         "Plain",
			DefaultEnv:    nil,
			Compatibility: plainTable,
		},
		emptyKind: {
			Label:         "Empty",
			DefaultEnv:    nil,
			Compatibility: emptyTable,
		},
	})

	backend := policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   driver.Antigravity,
		Bin:       "/usr/local/bin/agy",
		ExtraArgs: []string{"--gemini-dir=/tmp/home"},
		Env: map[string]string{
			"SHARED":          "override",
			"GEMINI_CLI_HOME": "/tmp/env-home",
		},
		Settings: []byte(`{"profile_settings":"eyJkYXRhX2RpciI6Ii9pZ25vcmVkL29ic2VydmF0aW9uLW9ubHkifQ=="}`),
	}
	wantSelectors := QuotaSelectors{
		Executable: "/usr/local/bin/agy",
		Env: map[string]string{
			"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
			"SHARED":                      "override",
			"GEMINI_CLI_HOME":             "/tmp/env-home",
		},
		ExtraArgs: []string{"--gemini-dir=/tmp/home"},
	}
	wantDesc := quotauc.SubscriptionDescriptor{
		SubscriptionID:     "antigravity:abcdef123456",
		ProviderLabel:      "Antigravity",
		ShortProviderLabel: "AGY",
	}

	// Act and assert ResolveSubscription merges DefaultEnv, excludes data_dir, and skips unsupported profiles.
	quotaProf.MockQuotaProfile.EXPECT().ResolveQuota(wantSelectors).Return(wantDesc, true)
	desc, ok := svc.ResolveSubscription(backend)
	require.True(t, ok)
	require.Equal(t, wantDesc, desc)

	for _, kind := range []driver.ProfileKind{plainKind, emptyKind, "missing"} {
		_, resolved := svc.ResolveSubscription(policy.Backend{
			Driver:    driver.TmuxSession,
			Profile:   kind,
			Bin:       "/bin/cli",
			ExtraArgs: nil,
			Env:       nil,
			Settings:  nil,
		})
		require.False(t, resolved)
	}

	// Arrange persisted tmux launchSnapshots for quota-capable and plain profiles.
	snapBytes, err := json.Marshal(launchSnapshot{
		Profile:    driver.Antigravity,
		Terminal:   "/usr/bin/tmux",
		Socket:     "subfleet",
		Executable: "/usr/local/bin/agy",
		Backend: backendSettings{
			Columns:               200,
			Rows:                  50,
			AcknowledgmentTimeout: 15,
			PromptJitter:          5,
			ProfileSettings:       []byte(`{"data_dir":"/ignored/observation-only"}`),
		},
		Env:          backend.Env,
		ExtraArgs:    backend.ExtraArgs,
		Model:        "",
		Effort:       "",
		ManagedAgent: "",
		RoleSettings: nil,
		CWD:          "/tmp/work",
	})
	require.NoError(t, err)
	plainSnapBytes, err := json.Marshal(launchSnapshot{
		Profile:    plainKind,
		Terminal:   "/usr/bin/tmux",
		Socket:     "subfleet",
		Executable: "/bin/cli",
		Backend: backendSettings{
			Columns:               200,
			Rows:                  50,
			AcknowledgmentTimeout: 15,
			PromptJitter:          5,
			ProfileSettings:       nil,
		},
		Env:          nil,
		ExtraArgs:    nil,
		Model:        "",
		Effort:       "",
		ManagedAgent: "",
		RoleSettings: nil,
		CWD:          "/tmp/work",
	})
	require.NoError(t, err)

	// Act by resolving prepared launch snapshots for quota-capable, plain, and malformed inputs.
	quotaProf.MockQuotaProfile.EXPECT().ResolveQuota(wantSelectors).Return(wantDesc, true)
	preparedDesc, preparedOK := svc.ResolvePreparedSubscription(snapBytes)
	_, plainPreparedOK := svc.ResolvePreparedSubscription(plainSnapBytes)
	_, malformedPreparedOK := svc.ResolvePreparedSubscription([]byte(`not-json`))

	// Assert ResolvePreparedSubscription delegates selectors without data_dir and rejects unsupported snapshots.
	require.True(t, preparedOK)
	require.Equal(t, wantDesc, preparedDesc)
	require.False(t, plainPreparedOK)
	require.False(t, malformedPreparedOK)

	// Act by probing quota for quota-capable and unsupported profiles without requiring tmux.
	wantResult := quotauc.ProbeResult{
		Unavailable: false,
		Snapshot:    mo.Some(domainquota.Snapshot{}),
	}
	quotaProf.MockQuotaProfile.EXPECT().ProbeQuota(gomock.Any(), wantSelectors).Return(wantResult, nil)
	gotResult, err := svc.ProbeQuota(t.Context(), backend)

	// Assert ProbeQuota delegates directly without requiring tmux and rejects unsupported profiles.
	require.NoError(t, err)
	require.Equal(t, wantResult, gotResult)

	for _, kind := range []driver.ProfileKind{plainKind, emptyKind, "missing"} {
		_, err = svc.ProbeQuota(t.Context(), policy.Backend{
			Driver:    driver.TmuxSession,
			Profile:   kind,
			Bin:       "/bin/cli",
			ExtraArgs: nil,
			Env:       nil,
			Settings:  nil,
		})
		require.Error(t, err)
	}
}
