//go:build !integration

package execution

import (
	"encoding/json/v2"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestSavedManagedSettingsWithoutWaitCeiling checks settings saved before optional wait and tool fields existed.
func TestSavedManagedSettingsWithoutWaitCeiling(t *testing.T) {
	t.Parallel()
	// Arrange the settings JSON stored for a chat created without configurable wait or tool options.
	const saved = `{"Choice":{"Backend":"root","Model":"fixture","Thinking":"high","Instructions":"Shared"}}`
	var settings uc.ManagedSettings

	// Act using the same JSON decoder as the chat repository.
	require.NoError(t, json.Unmarshal([]byte(saved), &settings))

	// Assert the launch choice is retained with absent optional wait ceiling and tool filters.
	require.Equal(t, "root", settings.Choice.Backend)
	require.True(t, settings.Choice.MaxWaitSeconds.IsNone())
	require.True(t, settings.Choice.Tools.IsNone())
	require.True(t, settings.Choice.ExcludeTools.IsNone())

	// Arrange and Act: round-trip None vs explicit Some(empty) vs populated tool lists through JSON v2.
	for _, tc := range []struct {
		name  string
		tools mo.Option[[]string]
	}{
		{"absent", mo.None[[]string]()},
		{"explicit empty", mo.Some([]string{})},
		{"populated", mo.Some([]string{"read", "bash"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			original := uc.ManagedSettings{
				Choice: config.ManagedOrchestrator{
					Backend:        "pi",
					Model:          "",
					Thinking:       "",
					Instructions:   "",
					Tools:          tc.tools,
					ExcludeTools:   mo.None[[]string](),
					MaxWaitSeconds: mo.None[int](),
				},
				Backend:        config.Backend{},
				ServerSettings: nil,
				IdleTTLSeconds: 0,
				ManagedAgent:   "",
				LaunchOverride: mo.None[chat.Selection](),
			}
			encoded, err := json.Marshal(original)
			require.NoError(t, err)
			var decoded uc.ManagedSettings
			require.NoError(t, json.Unmarshal(encoded, &decoded))

			// Assert None remains None while Some(empty) stays distinguishable after JSON round-trip.
			require.Equal(t, tc.tools, decoded.Choice.Tools)
		})
	}
}
