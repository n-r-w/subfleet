//go:build !integration

package compat

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestCompatibilityConstruction validates route-table invariants, normalization, and default selection.
func TestCompatibilityConstruction(t *testing.T) {
	t.Parallel()
	// Arrange invalid table definitions covering minimum, boundary, handler ID, and duplicates.
	invalidCases := []struct {
		name    string
		minimum string
		routes  []Route[string]
	}{
		{
			name:    "invalid minimum",
			minimum: "1.0",
			routes:  []Route[string]{{Since: "1.0.0", HandlerID: "h1", Verified: nil, Operations: "op1"}},
		},
		{
			name:    "invalid route boundary",
			minimum: "",
			routes:  []Route[string]{{Since: "v1.0.0", HandlerID: "h1", Verified: nil, Operations: "op1"}},
		},
		{
			name:    "empty handler id",
			minimum: "",
			routes:  []Route[string]{{Since: "1.0.0", HandlerID: "   ", Verified: nil, Operations: "op1"}},
		},
		{
			name:    "duplicate handler id",
			minimum: "",
			routes: []Route[string]{
				{Since: "1.0.0", HandlerID: "h1", Verified: nil, Operations: "op1"},
				{Since: "2.0.0", HandlerID: "h1", Verified: nil, Operations: "op2"},
			},
		},
		{
			name:    "duplicate boundary",
			minimum: "",
			routes: []Route[string]{
				{Since: "1.0.0", HandlerID: "h1", Verified: nil, Operations: "op1"},
				{Since: "1.0.0", HandlerID: "h2", Verified: nil, Operations: "op2"},
			},
		},
		{
			name:    "duplicate boundary differing only in build metadata",
			minimum: "",
			routes: []Route[string]{
				{Since: "1.0.0+build1", HandlerID: "h1", Verified: nil, Operations: "op1"},
				{Since: "1.0.0+build2", HandlerID: "h2", Verified: nil, Operations: "op2"},
			},
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act and Assert that invalid compatibility tables are rejected at construction.
			_, err := NewCompatibility(tc.minimum, nil, tc.routes)
			require.Error(t, err)
		})
	}

	// Arrange an unsorted multi-route table and mutate caller slices after construction.
	prefixes := []string{"cli"}
	verified := []string{"1.0.0"}
	routes := []Route[string]{
		{Since: "2.0.0", HandlerID: "h2", Verified: []string{"2.0.0"}, Operations: "op2"},
		{Since: "1.0.0", HandlerID: "h1", Verified: verified, Operations: "op1"},
	}
	table, err := NewCompatibility("0.9.0", prefixes, routes)
	require.NoError(t, err)
	prefixes[0] = "mutated"
	verified[0] = "9.9.9"
	routes[0].Operations = "mutated"

	// Act and Assert that Default returns the highest-boundary route and ignores caller mutations.
	def, ok := table.Default()
	require.True(t, ok)
	require.Equal(t, "op2", def)
	avail, ops := table.Select(t.Context(), "cli v1.0.0")
	require.NoError(t, avail.Failure)
	require.Empty(t, avail.Warning)
	require.Equal(t, "h1", avail.HandlerID)
	require.Equal(t, "op1", ops)
}

// TestCompatibilitySelectionAndBinding verifies version selection, prereleases, fallback, warnings, and saved bindings.
//
//nolint:paralleltest // These cases capture the process-wide default logger.
func TestCompatibilitySelectionAndBinding(t *testing.T) {
	// Arrange a capture of the daemon log and a multi-route table with a minimum floor below the lowest route boundary.
	table, err := NewCompatibility(
		"1.0.0",
		[]string{"mycli version:", "mycli"},
		[]Route[string]{
			{Since: "1.2.0+b1", HandlerID: "v1-2", Verified: []string{"1.2.0", "2.0.0"}, Operations: "op-1.2"},
			{Since: "2.0.0", HandlerID: "v2-0", Verified: []string{"2.1.0"}, Operations: "op-2.0"},
		},
	)
	require.NoError(t, err)

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	// Act and Assert routing and log-only warnings for each selected handler.
	cases := []struct {
		name        string
		output      string
		wantErr     string
		wantVersion string
		wantHandler string
		wantOps     string
		wantWarn    bool
	}{
		{
			name:        "below minimum rejected",
			output:      "0.9.9",
			wantErr:     "below the minimum supported version 1.0.0",
			wantVersion: "0.9.9",
			wantHandler: "",
			wantOps:     "",
			wantWarn:    false,
		},
		{
			name:        "below lowest since routes to oldest",
			output:      "1.1.0",
			wantErr:     "",
			wantVersion: "1.1.0",
			wantHandler: "v1-2",
			wantOps:     "op-1.2",
			wantWarn:    true,
		},
		{
			name:        "prerelease below 2.0.0 selects 1.2.0",
			output:      "mycli version: v2.0.0-rc.1",
			wantErr:     "",
			wantVersion: "2.0.0-rc.1",
			wantHandler: "v1-2",
			wantOps:     "op-1.2",
			wantWarn:    true,
		},
		{
			name:        "different build metadata is unverified on the same route",
			output:      "mycli 1.2.0+other",
			wantErr:     "",
			wantVersion: "1.2.0+other",
			wantHandler: "v1-2",
			wantOps:     "op-1.2",
			wantWarn:    true,
		},
		{
			name:        "exact 1.2.0 verified",
			output:      "mycli 1.2.0",
			wantErr:     "",
			wantVersion: "1.2.0",
			wantHandler: "v1-2",
			wantOps:     "op-1.2",
			wantWarn:    false,
		},
		{
			name:        "between boundaries unverified",
			output:      "1.5.0",
			wantErr:     "",
			wantVersion: "1.5.0",
			wantHandler: "v1-2",
			wantOps:     "op-1.2",
			wantWarn:    true,
		},
		{
			name:        "2.0.0 verified on non-selected route still warns on selected route",
			output:      "2.0.0",
			wantErr:     "",
			wantVersion: "2.0.0",
			wantHandler: "v2-0",
			wantOps:     "op-2.0",
			wantWarn:    true,
		},
		{
			name:        "exact 2.1.0 verified",
			output:      "2.1.0",
			wantErr:     "",
			wantVersion: "2.1.0",
			wantHandler: "v2-0",
			wantOps:     "op-2.0",
			wantWarn:    false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			avail, ops := table.Select(t.Context(), tc.output)
			require.Empty(t, avail.Warning)
			if tc.wantErr != "" {
				require.ErrorContains(t, avail.Failure, tc.wantErr)
				require.Equal(t, tc.wantVersion, avail.Version)
				require.Empty(t, ops)
				return
			}
			require.NoError(t, avail.Failure)
			require.Equal(t, tc.wantVersion, avail.Version)
			require.Equal(t, tc.wantHandler, avail.HandlerID)
			require.Equal(t, tc.wantOps, ops)
			if tc.wantWarn {
				require.Contains(t, logs.String(), "level=WARN")
				require.Contains(t, logs.String(), "version="+tc.wantVersion)
				require.Contains(t, logs.String(), "handler="+tc.wantHandler)
			} else {
				require.NotContains(t, logs.String(), "level=WARN")
			}
		})
	}

	// Act and Assert saved-binding resolution selects by handler ID even when a newer route covers that version.
	ops, err := table.ResolveBinding("v1-2", "2.0.0")
	require.NoError(t, err)
	require.Equal(t, "op-1.2", ops)

	_, err = table.ResolveBinding("unknown", "2.0.0")
	require.EqualError(t, err, `unsupported saved handler "unknown" for CLI version "2.0.0"`)

	_, err = table.ResolveBinding("", "2.0.0")
	require.EqualError(t, err, `unsupported saved handler "" for CLI version "2.0.0"`)

	for _, badVersion := range []string{"", "1.0", "v1.0.0", "not-a-version"} {
		_, err = table.ResolveBinding("v1-2", badVersion)
		require.ErrorContains(t, err, "invalid saved CLI version")
	}

	_, err = table.ResolveBinding("v1-2", "0.9.0")
	require.ErrorContains(t, err, "below the minimum supported version 1.0.0")
}

// TestCompatibilityEmptyTable verifies zero-value and empty tables reject probing and bindings and report no default.
func TestCompatibilityEmptyTable(t *testing.T) {
	t.Parallel()
	// Arrange a zero-value compatibility table.
	var empty Compatibility[string]
	// Act and Assert Select, ProbeVersion, ResolveBinding, and Default behavior.
	avail, ops := empty.Select(t.Context(), "1.0.0")
	require.Error(t, avail.Failure)
	require.Empty(t, ops)

	probeAvail := ProbeVersion(t.Context(), config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       "definitely-missing-cli-binary",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}, empty)
	require.EqualError(t, probeAvail.Failure, "no CLI compatibility routes configured")

	_, err := empty.ResolveBinding("h1", "1.0.0")
	require.Error(t, err)

	def, ok := empty.Default()
	require.False(t, ok)
	require.Empty(t, def)
}
