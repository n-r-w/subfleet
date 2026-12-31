//go:build !integration

package acp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os/exec"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/manageddef"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// startupCleanerProfileMock composes the mockgen-generated Profile and StartupCleaner mocks.
type startupCleanerProfileMock struct {
	*MockProfile
	*MockStartupCleaner
}

// catalogProbeProfileMock composes mockgen-generated Profile, CatalogProbeProfile, and ModelThinkingProfile mocks.
type catalogProbeProfileMock struct {
	*MockProfile
	*MockCatalogProbeProfile
	*MockModelThinkingProfile
}

// TestServiceSavedSelectionsAndValidation verifies SavedSelections, ValidateSaved, and unknown profile handling.
func TestServiceSavedSelectionsAndValidation(t *testing.T) {
	t.Parallel()

	// Arrange an ACP service with a mock profile registered only for the generic profile kind.
	ctrl := gomock.NewController(t)
	prof := NewMockProfile(ctrl)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {
			Label:      "mock-acp",
			DefaultEnv: nil,
			Profile:    prof,
		},
	}, "test")

	// Act: CheckAvailability for an unregistered profile returns Unavailable failure.
	avail := svc.CheckAvailability(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "/bin/true",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.Error(t, avail.Failure)
	require.Contains(t, avail.Failure.Error(), "unknown ACP profile")

	// Arrange a valid launch snapshot for the registered profile.
	snap := LaunchSnapshot{
		Profile:         driver.Generic,
		Executable:      "/bin/true",
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "claude-sonnet",
		Thinking:        "medium",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	}
	snapBytes, err := json.Marshal(snap)
	require.NoError(t, err)

	// Act: SavedSelections delegates to the registered profile without I/O.
	wantSel := driver.LaunchSelection{
		BackendAgent: "",
		Model:        "claude-sonnet",
		Thinking:     "medium",
	}
	prof.EXPECT().SavedSelections(snap).Return(wantSel)
	sel, err := svc.SavedSelections(driver.SavedLaunch{
		Snapshot:        snapBytes,
		HasManagedAgent: false,
	})

	// Assert the delegated selection is returned unchanged.
	require.NoError(t, err)
	require.Equal(t, wantSel, sel)

	// Act: ValidateSaved delegates to the registered profile's ValidateBinding and surfaces errors.
	const validHandler = "standard-acp"
	bindingErr := errors.New("unsupported handler")
	prof.EXPECT().ValidateBinding(validHandler, "", nil).Return(nil)
	prof.EXPECT().ValidateBinding("wrong-handler", "", nil).Return(bindingErr)
	require.NoError(t, svc.ValidateSaved(executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        validHandler,
		InstalledVersion: "",
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}))
	require.ErrorIs(t, svc.ValidateSaved(executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        "wrong-handler",
		InstalledVersion: "",
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}), bindingErr)
}

// TestServiceSweepStaleArtifacts verifies SweepStaleArtifacts delegates only to profiles implementing StartupCleaner.
func TestServiceSweepStaleArtifacts(t *testing.T) {
	t.Parallel()

	// Arrange a service with one plain profile and one StartupCleaner profile.
	ctrl := gomock.NewController(t)
	plain := NewMockProfile(ctrl)
	cleaner := &startupCleanerProfileMock{
		MockProfile:        NewMockProfile(ctrl),
		MockStartupCleaner: NewMockStartupCleaner(ctrl),
	}
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {
			Label:      "plain",
			DefaultEnv: nil,
			Profile:    plain,
		},
		driver.Antigravity: {
			Label:      "cleaner",
			DefaultEnv: nil,
			Profile:    cleaner,
		},
	}, "test")

	// Act and Assert: SweepStaleArtifacts calls CleanupStale on the cleaner profile and skips the plain profile.
	cleaner.MockStartupCleaner.EXPECT().CleanupStale(gomock.Any()).Return(nil)
	require.NoError(t, svc.SweepStaleArtifacts(t.Context()))

	// Act and Assert: CleanupStale errors are wrapped and returned.
	cleanErr := errors.New("remove failed")
	cleaner.MockStartupCleaner.EXPECT().CleanupStale(gomock.Any()).Return(cleanErr)
	err := svc.SweepStaleArtifacts(t.Context())
	require.ErrorIs(t, err, cleanErr)
	require.Contains(t, err.Error(), string(driver.Antigravity))
}

// TestPrepareManagedCapturesManagedAgent checks that PrepareManaged binds a validated managed orchestrator definition
// into both PreparedLaunch and LaunchSnapshot and rejects malformed payloads.
func TestPrepareManagedCapturesManagedAgent(t *testing.T) {
	t.Parallel()

	// Arrange an ACP service with a mock profile and a valid serialized managed orchestrator definition.
	ctrl := gomock.NewController(t)
	prof := NewMockProfile(ctrl)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Antigravity: {
			Label:      "mock-acp",
			DefaultEnv: nil,
			Profile:    prof,
		},
	}, "test")
	defBytes, err := json.Marshal(manageddef.ManagedDefinition{
		Name:      "subfleet-acp-orch-daily-1234abcd",
		Extension: ".md",
		Dir:       "/tmp/agents",
		Content:   "---\nname: subfleet-acp-orch-daily-1234abcd\n---\n",
	})
	require.NoError(t, err)
	settings := executionuc.ManagedSettings{
		Choice: policy.ManagedOrchestrator{
			Backend:        "agy",
			Model:          "m1",
			Thinking:       "high",
			Instructions:   "orch rules",
			Tools:          mo.Some([]string{"read_file"}),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Antigravity,
			Bin:       "/bin/agy",
			ExtraArgs: nil,
			Env:       nil,
			Settings:  nil,
		},
		ServerSettings: nil,
		IdleTTLSeconds: 0,
		ManagedAgent:   string(defBytes),
		LaunchOverride: mo.None[chat.Selection](),
	}
	prof.EXPECT().BindLaunch(gomock.Any(), "/bin/agy", "/repo", gomock.Any(), nil).Return(Binding{
		HandlerID:        "h1",
		InstalledVersion: "1.6.6",
	}, nil)

	// Act by preparing a managed launch with a materialized definition.
	prepared, err := svc.PrepareManaged(t.Context(), settings, "/repo")

	// Assert both PreparedLaunch.ManagedAgent and LaunchSnapshot.ManagedAgent preserve the definition.
	require.NoError(t, err)
	require.Equal(t, string(defBytes), prepared.ManagedAgent)
	var snap LaunchSnapshot
	require.NoError(t, json.Unmarshal(prepared.Snapshot, &snap))
	require.Equal(t, "subfleet-acp-orch-daily-1234abcd", snap.ManagedAgent)
	require.Equal(t, "orch rules", snap.Instructions)

	// Act and Assert: a malformed ManagedAgent payload is rejected before binding the executable.
	settings.ManagedAgent = `{"name":"not-subfleet-prefix","extension":".md","dir":"/tmp/agents"}`
	_, err = svc.PrepareManaged(t.Context(), settings, "/repo")
	require.ErrorContains(t, err, "decode ACP managed agent")
}

// TestServiceCatalogProbeDelegationAndRedaction verifies SupportsCatalogProbe, env layering, executable resolution,
// thinking-cache invalidation across configured and resolved executable keys, and secret redaction.
func TestServiceCatalogProbeDelegationAndRedaction(t *testing.T) {
	t.Parallel()

	// Arrange an ACP service with one probe-capable profile and one plain profile.
	ctrl := gomock.NewController(t)
	probeProf := &catalogProbeProfileMock{
		MockProfile:              NewMockProfile(ctrl),
		MockCatalogProbeProfile:  NewMockCatalogProbeProfile(ctrl),
		MockModelThinkingProfile: NewMockModelThinkingProfile(ctrl),
	}
	plainProf := NewMockProfile(ctrl)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Antigravity: {
			Label: "antigravity",
			DefaultEnv: map[string]string{
				"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
				"SHARED":                      "default",
			},
			Profile: probeProf,
		},
		driver.Generic: {
			Label:      "generic",
			DefaultEnv: nil,
			Profile:    plainProf,
		},
	}, "test")

	resolvedSh, err := exec.LookPath("sh")
	require.NoError(t, err)

	baseSettings := executionuc.ManagedSettings{
		Choice: policy.ManagedOrchestrator{
			Backend:        "agy",
			Model:          "",
			Thinking:       "",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Antigravity,
			Bin:       "sh",
			ExtraArgs: nil,
			Env: map[string]string{
				"SHARED":      "override",
				"MY_API_KEY":  "super-secret-api-key",
				"AUTH_TOKEN":  "secret-token-value",
				"CLIENT_PASS": "not-redacted-unless-secret",
			},
			Settings: nil,
		},
		ServerSettings: nil,
		IdleTTLSeconds: 0,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}
	mergedEnv := map[string]string{
		"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
		"SHARED":                      "override",
		"MY_API_KEY":                  "super-secret-api-key",
		"AUTH_TOKEN":                  "secret-token-value",
		"CLIENT_PASS":                 "not-redacted-unless-secret",
	}

	// Assert SupportsCatalogProbe distinguishes probe-capable, plain, and unknown profiles.
	require.True(t, svc.SupportsCatalogProbe(baseSettings))
	genericSettings := baseSettings
	genericSettings.Backend.Profile = driver.Generic
	require.False(t, svc.SupportsCatalogProbe(genericSettings))
	unknownSettings := baseSettings
	unknownSettings.Backend.Profile = "unknown"
	require.False(t, svc.SupportsCatalogProbe(unknownSettings))

	// Arrange cached observed and probed thinking entries under both configured ("sh") and resolved executable keys.
	configuredSnap := LaunchSnapshot{
		Profile:         driver.Antigravity,
		Executable:      "sh",
		ExtraArgs:       nil,
		Env:             mergedEnv,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	}
	resolvedSnap := configuredSnap
	resolvedSnap.Executable = resolvedSh
	svc.thinking.recordObserved(configuredSnap, "m1", []string{"low"})
	svc.thinking.recordObserved(resolvedSnap, "m1", []string{"medium"})
	probeProf.MockModelThinkingProfile.EXPECT().
		ModelThinkingLevels(gomock.Any(), "sh", mergedEnv, []string{"m1"}).
		Return(map[string][]string{"m1": {"low"}}).
		Times(1)
	probeProf.MockModelThinkingProfile.EXPECT().
		ModelThinkingLevels(gomock.Any(), resolvedSh, mergedEnv, []string{"m1"}).
		Return(map[string][]string{"m1": {"medium"}}).
		Times(1)
	require.NotEmpty(t, svc.thinking.probe(t.Context(), configuredSnap, []string{"m1"}, probeProf))
	require.NotEmpty(t, svc.thinking.probe(t.Context(), resolvedSnap, []string{"m1"}, probeProf))

	// Act: successful ProbeModelCatalog checks availability, probes models, and invalidates both cache keys.
	wantSnap := chat.CatalogSnapshot{
		Models: []chat.Model{
			{Name: "m1", Thinking: []string{"low", "high"}, ModelOnly: true},
		},
		Images:     nil,
		ImageKnown: false,
	}
	probeProf.MockProfile.EXPECT().
		CheckAvailability(gomock.Any(), resolvedSh, mergedEnv).
		Return(catalog.Availability{
			Version:   "1.6.6",
			HandlerID: "antigravity-acp",
			Failure:   nil,
			Warning:   "",
		})
	probeProf.MockCatalogProbeProfile.EXPECT().
		ProbeModelCatalog(gomock.Any(), resolvedSh, mergedEnv).
		Return(wantSnap, nil)

	got, err := svc.ProbeModelCatalog(t.Context(), baseSettings)

	// Assert snapshot returned and both configured and resolved observed/probed cache entries were invalidated.
	require.NoError(t, err)
	require.Equal(t, wantSnap, got)
	require.Nil(t, svc.thinking.observedFor(configuredSnap))
	require.Nil(t, svc.thinking.observedFor(resolvedSnap))
	probeProf.MockModelThinkingProfile.EXPECT().
		ModelThinkingLevels(gomock.Any(), "sh", mergedEnv, []string{"m1"}).
		Return(map[string][]string{"m1": {"high"}}).
		Times(1)
	probeProf.MockModelThinkingProfile.EXPECT().
		ModelThinkingLevels(gomock.Any(), resolvedSh, mergedEnv, []string{"m1"}).
		Return(map[string][]string{"m1": {"high"}}).
		Times(1)
	require.Equal(
		t,
		map[string][]string{"m1": {"high"}},
		svc.thinking.probe(t.Context(), configuredSnap, []string{"m1"}, probeProf),
	)
	require.Equal(
		t,
		map[string][]string{"m1": {"high"}},
		svc.thinking.probe(t.Context(), resolvedSnap, []string{"m1"}, probeProf),
	)

	// Act: probe error with secret env values, Bearer token, and DeadlineExceeded is redacted without losing sentinel.
	probeProf.MockProfile.EXPECT().
		CheckAvailability(gomock.Any(), resolvedSh, mergedEnv).
		Return(catalog.Availability{
			Version:   "1.6.6",
			HandlerID: "antigravity-acp",
			Failure:   nil,
			Warning:   "",
		})
	probeProf.MockCatalogProbeProfile.EXPECT().
		ProbeModelCatalog(gomock.Any(), resolvedSh, mergedEnv).
		Return(chat.CatalogSnapshot{}, fmt.Errorf(
			"probe failed (%w): Authorization: Bearer eyJ-bearer-secret key=super-secret-api-key tok=secret-token-value",
			context.DeadlineExceeded,
		))

	_, err = svc.ProbeModelCatalog(t.Context(), baseSettings)

	// Assert all secrets are scrubbed and context.DeadlineExceeded remains detectable via errors.Is.
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotContains(t, err.Error(), "eyJ-bearer-secret")
	require.NotContains(t, err.Error(), "super-secret-api-key")
	require.NotContains(t, err.Error(), "secret-token-value")
	require.Contains(t, err.Error(), redactedProof)
}
