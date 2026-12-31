//go:build !integration

package codex

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestCatalogRefreshCapabilitiesSupport verifies Codex advertises both stateless probe and live refresh support.
func TestCatalogRefreshCapabilitiesSupport(t *testing.T) {
	t.Parallel()

	// Arrange a Codex driver service and minimal backend settings.
	svc := New("dev-test")
	settings := executionuc.ManagedSettings{
		Choice: config.ManagedOrchestrator{
			Backend:        "codex",
			Model:          "",
			Thinking:       "",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend: config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       "codex",
			ExtraArgs: nil,
			Env:       nil,
			Settings:  nil,
		},
		ServerSettings: nil,
		IdleTTLSeconds: 0,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}

	// Act and assert both capability flags are enabled.
	require.True(t, svc.SupportsCatalogProbe(settings))
	require.True(t, svc.SupportsLiveRefresh(settings.Backend))
}

// TestProbeModelCatalogRejectsInvalidExtraArgs verifies conflicting extra_args fail before spawning a binary.
func TestProbeModelCatalogRejectsInvalidExtraArgs(t *testing.T) {
	t.Parallel()

	// Arrange settings with a forbidden --stdio extra_arg and a nonexistent binary path.
	svc := New("dev-test")
	settings := executionuc.ManagedSettings{
		Choice: config.ManagedOrchestrator{
			Backend:        "codex",
			Model:          "",
			Thinking:       "",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend: config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       "/nonexistent/codex-bin",
			ExtraArgs: []string{"--stdio"},
			Env:       nil,
			Settings:  []byte(`{}`),
		},
		ServerSettings: nil,
		IdleTTLSeconds: 0,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}

	// Act by probing the catalog.
	_, err := svc.ProbeModelCatalog(t.Context(), settings)

	// Assert extra_args validation fails before executable lookup.
	require.Error(t, err)
	require.Contains(t, err.Error(), "extra_args")
}
