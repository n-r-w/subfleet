//go:build !integration

package antigravity

import (
	"encoding/json/v2"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// TestCheckTextGenEligibility validates Antigravity launch eligibility rules for one-shot text generation.
func TestCheckTextGenEligibility(t *testing.T) {
	t.Parallel()

	// Arrange a valid backend settings payload pointing at a temporary agents directory.
	validSettings, err := json.Marshal(backendSettings{
		AgentsDir:         filepath.Join(t.TempDir(), "agents"),
		StartupRetry:      defaultStartupRetry(),
		VerificationRetry: defaultVerificationRetry(),
	})
	require.NoError(t, err)

	cases := []struct {
		name      string
		extraArgs []string
		settings  []byte
		wantErr   string
	}{
		{
			name:      "clean configuration is eligible",
			extraArgs: []string{"--verbose"},
			settings:  validSettings,
			wantErr:   "",
		},
		{
			name:      "rejects --agent flag",
			extraArgs: []string{"--agent", "custom"},
			settings:  validSettings,
			wantErr:   "--agent",
		},
		{
			name:      "rejects --agent=value form",
			extraArgs: []string{"--agent=custom"},
			settings:  validSettings,
			wantErr:   "--agent",
		},
		{
			name:      "rejects --dangerously-skip-permissions",
			extraArgs: []string{"--dangerously-skip-permissions"},
			settings:  validSettings,
			wantErr:   "--dangerously-skip-permissions",
		},
		{
			name:      "allows flags after option terminator",
			extraArgs: []string{"--", "--agent", "custom", "--dangerously-skip-permissions"},
			settings:  validSettings,
			wantErr:   "",
		},
		{
			name:      "rejects forbidden transport flag",
			extraArgs: []string{"--log-file", "/tmp/other.log"},
			settings:  validSettings,
			wantErr:   "--log-file",
		},
		{
			name:      "rejects missing backend settings",
			extraArgs: nil,
			settings:  nil,
			wantErr:   "missing Antigravity ACP backend settings",
		},
		{
			name:      "rejects invalid agents_dir JSON",
			extraArgs: nil,
			settings:  []byte(`{"agents_dir":""}`),
			wantErr:   "empty agents_dir",
		},
	}

	var p profile
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by validating backend eligibility for one-shot text generation.
			gotErr := p.ValidateTextGen(policy.Backend{
				Driver:    driver.ACP,
				Profile:   driver.Antigravity,
				Bin:       "agy",
				ExtraArgs: tc.extraArgs,
				Env:       nil,
				Settings:  tc.settings,
			})

			// Assert only valid one-shot Antigravity launches pass.
			if tc.wantErr == "" {
				require.NoError(t, gotErr)
			} else {
				require.ErrorContains(t, gotErr, tc.wantErr)
			}
		})
	}
}
