//go:build !integration

package tmux

import (
	"encoding/json/v2"
	"errors"
	"slices"
	"testing"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
)

// TestConfigDecoderUsesInjectedProfile verifies defaults, default-route delegation, and missing profile errors.
func TestConfigDecoderUsesInjectedProfile(t *testing.T) {
	t.Parallel()
	// Arrange a custom profile registration with two routes where the newest route decodes and validates.
	const kind driver.ProfileKind = "custom-term"
	ctrl := gomock.NewController(t)
	v1 := NewMockProfile(ctrl)
	v2 := NewMockProfile(ctrl)
	v2.EXPECT().DecodeBackend(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ fields.Fields, b policy.Backend) (BackendConfig, error) {
			if slices.Contains(b.ExtraArgs, "--bad-v2") {
				return BackendConfig{}, errors.New("rejected by v2")
			}
			bin := b.Bin
			if bin == "" {
				bin = "custom-bin"
			}
			return BackendConfig{
				Bin:      bin,
				Settings: []byte(`{"custom":"v2"}`),
			}, nil
		},
	).AnyTimes()
	v2.EXPECT().DecodeAgent(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ fields.Fields, a policy.Agent, b policy.Backend) ([]byte, error) {
			if a.Instructions != "" && slices.Contains(b.ExtraArgs, "--agent-override") {
				return nil, errors.New("agent override rejected")
			}
			return []byte(`{"role":"ok"}`), nil
		},
	).AnyTimes()

	table, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "1.0.0", HandlerID: "h1", Verified: []string{"1.0.0"}, Operations: v1},
		{Since: "2.0.0", HandlerID: "h2", Verified: []string{"2.0.0"}, Operations: v2},
	})
	require.NoError(t, err)

	var emptyTable compat.Compatibility[Profile]
	decoder := NewConfigDecoder(map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:         "CustomTerm",
			DefaultEnv:    nil,
			Compatibility: table,
		},
		"empty-routes": {
			Label:         "Empty",
			DefaultEnv:    nil,
			Compatibility: emptyTable,
		},
	})

	// Act and Assert DecodeBackend applies profile defaults and newest-route validation.
	decoded, err := decoder.DecodeBackend(fields.Fields{}, policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   "",
		Bin:       "",
		ExtraArgs: []string{"--ok"},
		Env:       nil,
		Settings:  nil,
	}, mo.Some(kind))
	require.NoError(t, err)
	require.Equal(t, "custom-bin", decoded.Bin)
	var settings backendSettings
	require.NoError(t, json.Unmarshal(decoded.Settings, &settings))
	require.JSONEq(t, `{"custom":"v2"}`, string(settings.ProfileSettings))

	_, err = decoder.DecodeBackend(fields.Fields{}, policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   "",
		Bin:       "",
		ExtraArgs: []string{"--bad-v2"},
		Env:       nil,
		Settings:  nil,
	}, mo.Some(kind))
	require.ErrorContains(t, err, "rejected by v2")

	// Act and Assert DecodeAgent delegates to the default route's validator.
	_, err = decoder.DecodeAgent(fields.Fields{}, policy.Agent{
		MemoryScope:      memory.ScopeNone,
		MaxWaitSeconds:   mo.None[int](),
		Permissions:      policy.Permissions{},
		InitialWorkflow:  mo.None[string](),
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
	_, err = decoder.DecodeBackend(fields.Fields{}, policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   "",
		Bin:       "",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}, mo.Some(driver.ProfileKind("missing")))
	require.ErrorContains(t, err, `unknown terminal profile "missing"`)

	_, err = decoder.DecodeBackend(fields.Fields{}, policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   "",
		Bin:       "",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}, mo.Some(driver.ProfileKind("empty-routes")))
	require.ErrorContains(t, err, `terminal profile "empty-routes" has no compatibility routes`)
}

// TestProfileLabelsAndSelections verifies registered labels, dead-pane fallbacks, and SavedSelections errors.
func TestProfileLabelsAndSelections(t *testing.T) {
	t.Parallel()
	// Arrange a registered profile and an empty-route profile without filesystem I/O.
	const kind driver.ProfileKind = "custom-term"
	ctrl := gomock.NewController(t)
	prof := NewMockProfile(ctrl)
	table, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{
			Since:      "1.0.0",
			HandlerID:  "h1",
			Verified:   []string{"1.0.0"},
			Operations: prof,
		},
	})
	require.NoError(t, err)
	var emptyTable compat.Compatibility[Profile]
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:         "CustomTerm",
			DefaultEnv:    nil,
			Compatibility: table,
		},
		"empty-routes": {
			Label:         "Empty",
			DefaultEnv:    nil,
			Compatibility: emptyTable,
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
				ProfileSettings:       nil,
			},
			Env:          nil,
			ExtraArgs:    nil,
			Model:        "m",
			Effort:       "",
			ManagedAgent: "",
			RoleSettings: nil,
			CWD:          "",
		})
		require.NoError(t, marshalErr)
		return snap
	}

	// Act and Assert SavedSelections returns explicit errors for unregistered and empty-route profiles.
	_, err = svc.SavedSelections(driver.SavedLaunch{
		Snapshot:        makeSnap("missing"),
		HasManagedAgent: false,
	})
	require.ErrorContains(t, err, `unknown terminal profile "missing"`)

	_, err = svc.SavedSelections(driver.SavedLaunch{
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
	}
	authored := map[string]string{
		"OVERRIDDEN":             "operator-b",
		"CLEARED":                "",
		"EXTRA":                  "operator-d",
		"SUBFLEET_MANAGED_PROOF": "conflict",
	}

	// Act by merging defaults beneath operator settings.
	env := terminalEnv(defaults, authored)

	// Assert operator values override defaults (including empty string), defaults remain, and PATH is populated.
	require.Equal(t, "default-a", env["PROFILE_ONLY"])
	require.Equal(t, "operator-b", env["OVERRIDDEN"])
	require.Empty(t, env["CLEARED"])
	_, hasCleared := env["CLEARED"]
	require.True(t, hasCleared)
	require.Equal(t, "operator-d", env["EXTRA"])
	require.NotContains(t, env, "SUBFLEET_MANAGED_PROOF")
	_, hasPath := env[pathEnv]
	require.True(t, hasPath)
}
