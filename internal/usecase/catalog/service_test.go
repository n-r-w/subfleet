//go:build !integration

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
)

// TestResolveInitialCaller checks initial selection in strict and fallback policies.
func TestResolveInitialCaller(t *testing.T) {
	t.Parallel()

	// Arrange two callers and the requests across both policies.
	names := map[string]config.Caller{"primary": {}, "reviewer": {}}
	cases := []struct {
		name, requested, resolved string
		strict                    bool
	}{
		{"omitted in strict mode", "", "primary", true},
		{"known in strict mode", "reviewer", "reviewer", true},
		{"unknown in strict mode", "unknown", "", true},
		{"unknown with fallback", "unknown", "primary", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc := New(config.Config{
				Port:                 0,
				StateDir:             "",
				Backends:             nil,
				Agents:               nil,
				ManagedAgents:        nil,
				ServerDriverSettings: nil,
				MaxDepth:             0,
				IdleTTLSeconds:       0,
				LogLevel:             "",
				LogMaxSizeMiB:        0,
				LogMaxArchives:       0,
				Callers: config.Callers{
					Default:  "primary",
					Strict:   tc.strict,
					Policies: names,
				},
			}, nil)

			// Act on the requested caller.
			caller, err := svc.ResolveInitialCaller(tc.requested)

			// Assert the selected label or rejection.
			if tc.resolved == "" {
				require.ErrorContains(t, err, tc.requested)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.resolved, caller)
			}
		})
	}
}

// TestBoundCallerDoesNotFallback checks that discovery never borrows the default caller's policy.
func TestBoundCallerDoesNotFallback(t *testing.T) {
	t.Parallel()

	// Arrange a permissive default caller and an absent bound caller.
	defaultCallers := config.Callers{
		Default: "primary",
		Strict:  false,
		Policies: map[string]config.Caller{
			"primary": {AllAgents: true, AllowedAgents: nil, CanViewAllSessions: false},
		},
	}
	svc := New(config.Config{
		Port:                 0,
		StateDir:             "",
		Callers:              defaultCallers,
		Backends:             nil,
		Agents:               nil,
		ManagedAgents:        nil,
		ServerDriverSettings: nil,
		MaxDepth:             0,
		IdleTTLSeconds:       0,
		LogLevel:             "",
		LogMaxSizeMiB:        0,
		LogMaxArchives:       0,
	}, nil)

	// Act on the bound caller rather than resolving a new connection.
	agents, err := svc.ListSubagents(t.Context(), "not-configured")

	// Assert discovery returns no catalog and identifies the unavailable caller.
	require.ErrorContains(t, err, "not-configured")
	require.Nil(t, agents)
}
