//go:build !integration

package antigravity

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
)

// TestTmuxServiceAntigravityQuotaResolution verifies tmux Antigravity ignores data_dir and matches snapshots.
func TestTmuxServiceAntigravityQuotaResolution(t *testing.T) {
	// Arrange a clean daemon env and a tmux service with the real Antigravity registration.
	t.Setenv("GEMINI_CLI_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	svc := tmux.New(map[driver.ProfileKind]tmux.ProfileRegistration{
		driver.Antigravity: Registration(""),
	})

	// Act by resolving two backends differing only by observation-only data_dir.
	profileSettingsA, err := json.Marshal(backendSettings{
		DataDir:   "/tmp/data-a",
		AgentsDir: "/tmp/agents-a",
	})
	require.NoError(t, err)
	settingsA, err := json.Marshal(map[string]any{
		"profile_settings": profileSettingsA,
	})
	require.NoError(t, err)
	profileSettingsB, err := json.Marshal(backendSettings{
		DataDir:   "/tmp/data-b",
		AgentsDir: "/tmp/agents-b",
	})
	require.NoError(t, err)
	settingsB, err := json.Marshal(map[string]any{
		"profile_settings": profileSettingsB,
	})
	require.NoError(t, err)

	descA, ok := svc.ResolveSubscription(policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   driver.Antigravity,
		Bin:       "agy",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  settingsA,
	})
	require.True(t, ok)
	descB, ok := svc.ResolveSubscription(policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   driver.Antigravity,
		Bin:       "agy",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  settingsB,
	})
	require.True(t, ok)

	// Act by resolving a custom backend and its matching frozen tmux launch snapshot JSON.
	customDesc, ok := svc.ResolveSubscription(policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   driver.Antigravity,
		Bin:       "agy",
		ExtraArgs: []string{"--gemini-dir", "/tmp/alt-agy"},
		Env:       map[string]string{"GEMINI_CLI_HOME": "/tmp/home-a"},
		Settings:  settingsA,
	})
	require.True(t, ok)

	otherProfileSettings, err := json.Marshal(backendSettings{
		DataDir:   "/tmp/completely-different-data-dir",
		AgentsDir: "/tmp/agents-other",
	})
	require.NoError(t, err)
	snapBytes, err := json.Marshal(map[string]any{
		"profile":    driver.Antigravity,
		"executable": "/usr/local/bin/agy",
		"backend": map[string]any{
			"profile_settings": otherProfileSettings,
		},
		"env":        map[string]string{"GEMINI_CLI_HOME": "/tmp/home-a"},
		"extra_args": []string{"--gemini-dir=/tmp/alt-agy/"},
	})
	require.NoError(t, err)
	preparedDesc, ok := svc.ResolvePreparedSubscription(snapBytes)
	require.True(t, ok)

	// Assert observation-only data_dir never alters subscription identity and prepared snapshots match.
	require.Equal(t, "antigravity:default", descA.SubscriptionID)
	require.Equal(t, "Antigravity", descA.ProviderLabel)
	require.Equal(t, "AGY", descA.ShortProviderLabel)
	require.Equal(t, descA, descB)
	require.NotEqual(t, descA.SubscriptionID, customDesc.SubscriptionID)
	require.Equal(t, customDesc, preparedDesc)
}
