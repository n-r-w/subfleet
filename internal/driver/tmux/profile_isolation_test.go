//go:build !integration

package tmux

import (
	"encoding/json/v2"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/config"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/common"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// TestConfigDecoderUsesInjectedProfile verifies defaults, default-route validation, and missing profile errors.
func TestConfigDecoderUsesInjectedProfile(t *testing.T) {
	t.Parallel()
	// Arrange a custom profile registration with two routes where the newest route rejects --bad-v2.
	const kind driver.ProfileKind = "custom-term"
	ctrl := gomock.NewController(t)
	v1 := NewMockProfile(ctrl)
	v2 := NewMockProfile(ctrl)
	v2.EXPECT().ValidateExtraArgs(gomock.Any(), gomock.Any()).DoAndReturn(
		func(args []string, agentSelected bool) error {
			if slices.Contains(args, "--bad-v2") {
				return errors.New("rejected by v2")
			}
			if agentSelected && slices.Contains(args, "--agent-override") {
				return errors.New("agent override rejected")
			}
			return nil
		},
	).AnyTimes()

	table, err := common.NewCompatibility("", nil, []common.Route[Profile]{
		{Since: "1.0.0", HandlerID: "h1", Verified: []string{"1.0.0"}, Operations: v1},
		{Since: "2.0.0", HandlerID: "h2", Verified: []string{"2.0.0"}, Operations: v2},
	})
	require.NoError(t, err)

	var emptyTable common.Compatibility[Profile]
	decoder := NewConfigDecoder(map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:            "CustomTerm",
			DefaultBin:       "custom-bin",
			DefaultDataDir:   "/tmp/custom-data",
			DefaultAgentsDir: "/tmp/custom-agents",
			DefaultEnv:       nil,
			Compatibility:    table,
		},
		"empty-routes": {
			Label:            "Empty",
			DefaultBin:       "empty-bin",
			DefaultDataDir:   "/tmp/empty-data",
			DefaultAgentsDir: "/tmp/empty-agents",
			DefaultEnv:       nil,
			Compatibility:    emptyTable,
		},
	})

	// Act and Assert DecodeBackend applies injected defaults and newest-route validation.
	decoded, err := decoder.DecodeBackend(config.Fields{}, policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   kind,
		Bin:       "",
		ExtraArgs: []string{"--ok"},
		Env:       nil,
		Settings:  nil,
	})
	require.NoError(t, err)
	require.Equal(t, "custom-bin", decoded.Bin)
	var settings backendSettings
	require.NoError(t, json.Unmarshal(decoded.Settings, &settings))
	require.Equal(t, "/tmp/custom-data", settings.DataDir)
	require.Equal(t, "/tmp/custom-agents", settings.AgentsDir)

	_, err = decoder.DecodeBackend(config.Fields{}, policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   kind,
		Bin:       "",
		ExtraArgs: []string{"--bad-v2"},
		Env:       nil,
		Settings:  nil,
	})
	require.ErrorContains(t, err, "rejected by v2")

	// Act and Assert DecodeAgent passes agentSelected to the default route's validator.
	_, err = decoder.DecodeAgent(config.Fields{}, policy.Agent{
		Backend:          "",
		Description:      "",
		Model:            "",
		Thinking:         "",
		Instructions:     "hello",
		InstructionsFile: "",
		Tools:            nil,
		ExcludeTools:     nil,
		Tags:             nil,
		IdleTTLSeconds:   0,
		Settings:         nil,
	}, policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   kind,
		Bin:       "",
		ExtraArgs: []string{"--agent-override"},
		Env:       nil,
		Settings:  nil,
	})
	require.ErrorContains(t, err, "agent override rejected")

	// Act and Assert unregistered and empty-route profile kinds are rejected.
	_, err = decoder.DecodeBackend(config.Fields{}, policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   "missing",
		Bin:       "",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.ErrorContains(t, err, `unknown terminal profile "missing"`)

	_, err = decoder.DecodeBackend(config.Fields{}, policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   "empty-routes",
		Bin:       "",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.ErrorContains(t, err, `terminal profile "empty-routes" has no compatibility routes`)
}

// TestProfileLabelsAndSelections verifies registered labels, dead-pane fallbacks, and SavedSelections errors.
func TestProfileLabelsAndSelections(t *testing.T) {
	t.Parallel()
	// Arrange a registered profile and an empty-route profile without filesystem I/O.
	const kind driver.ProfileKind = "custom-term"
	ctrl := gomock.NewController(t)
	prof := NewMockProfile(ctrl)
	table, err := common.NewCompatibility("", nil, []common.Route[Profile]{
		{
			Since:      "1.0.0",
			HandlerID:  "h1",
			Verified:   []string{"1.0.0"},
			Operations: prof,
		},
	})
	require.NoError(t, err)
	var emptyTable common.Compatibility[Profile]
	svc := New("/tmp/tmux-logs", map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:            "CustomTerm",
			DefaultBin:       "",
			DefaultDataDir:   "",
			DefaultAgentsDir: "",
			DefaultEnv:       nil,
			Compatibility:    table,
		},
		"empty-routes": {
			Label:            "Empty",
			DefaultBin:       "",
			DefaultDataDir:   "",
			DefaultAgentsDir: "",
			DefaultEnv:       nil,
			Compatibility:    emptyTable,
		},
	})

	// Act by resolving labels and formatting dead-pane errors.
	registeredLabel := svc.profileLabel(kind)
	unregisteredLabel := svc.profileLabel("legacy-term")
	emptyKindLabel := svc.profileLabel("")
	exitErr := paneExitError{
		label: unregisteredLabel,
		pane: pane{
			pid:    0,
			dead:   true,
			status: "1",
			signal: "TERM",
		},
	}

	// Assert label fallbacks for registered, unregistered, and empty profile kinds.
	require.Equal(t, "CustomTerm", registeredLabel)
	require.Equal(t, "legacy-term", unregisteredLabel)
	require.Equal(t, "terminal", emptyKindLabel)
	require.EqualError(t, exitErr, "legacy-term pane exited (status 1, signal TERM)")
	require.EqualError(t, paneExitError{
		label: "",
		pane: pane{
			pid:    0,
			dead:   true,
			status: "0",
			signal: "",
		},
	}, "terminal pane exited (status 0, signal )")

	// Arrange saved snapshots for missing and empty-route profiles.
	makeSnap := func(profile driver.ProfileKind) []byte {
		snap, marshalErr := json.Marshal(launchSnapshot{
			Profile:    profile,
			Terminal:   "",
			Socket:     "",
			Executable: "",
			Backend: backendSettings{
				Columns:               0,
				Rows:                  0,
				AcknowledgmentTimeout: 0,
				PromptJitter:          0,
				DataDir:               "",
				AgentsDir:             "",
			},
			Env:       nil,
			ExtraArgs: nil,
			Model:     "m",
			Effort:    "",
			Mode:      "",
			Agent:     "a",
			CWD:       "",
		})
		require.NoError(t, marshalErr)
		return snap
	}

	// Act and Assert SavedSelections returns explicit errors for unregistered and empty-route profiles.
	_, err = svc.SavedSelections(operator.SavedLaunch{
		Snapshot:        makeSnap("missing"),
		HasManagedAgent: false,
	})
	require.ErrorContains(t, err, `unknown terminal profile "missing"`)

	_, err = svc.SavedSelections(operator.SavedLaunch{
		Snapshot:        makeSnap("empty-routes"),
		HasManagedAgent: false,
	})
	require.ErrorContains(t, err, `terminal profile "empty-routes" has no compatibility routes`)
}

// TestTerminalEnvPrecedence verifies profile defaults, operator overrides including empty values, and PATH fallback.
func TestTerminalEnvPrecedence(t *testing.T) {
	t.Parallel()
	// Arrange profile defaults and operator-authored overrides including an explicit empty override.
	defaults := map[string]string{
		"PROFILE_ONLY": "default-a",
		"OVERRIDDEN":   "default-b",
		"CLEARED":      "default-c",
		"PATH":         "/profile/bin",
	}
	authored := map[string]string{
		"OVERRIDDEN":    "operator-b",
		"CLEARED":       "",
		"OPERATOR_ONLY": "operator-d",
	}

	// Act by merging profile defaults beneath operator-authored entries.
	merged := terminalEnv(defaults, authored)

	// Assert strict precedence and immutability of inputs.
	require.Equal(t, map[string]string{
		"PROFILE_ONLY":  "default-a",
		"OVERRIDDEN":    "operator-b",
		"CLEARED":       "",
		"OPERATOR_ONLY": "operator-d",
		"PATH":          "/profile/bin",
	}, merged)
	require.Equal(t, "default-b", defaults["OVERRIDDEN"])
	require.NotContains(t, authored, "PROFILE_ONLY")

	// Act by merging when neither defaults nor authored defines PATH.
	fallback := terminalEnv(map[string]string{"K": "v"}, nil)

	// Assert host PATH fallback is populated alongside profile defaults.
	require.Equal(t, "v", fallback["K"])
	_, hasPath := fallback[pathEnv]
	require.True(t, hasPath)
}
