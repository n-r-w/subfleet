//go:build integration

package readiness

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCheckReadyStartupChecks verifies startup blockers and overlays still apply while checking the launch log.
func TestCheckReadyStartupChecks(t *testing.T) {
	t.Parallel()

	// Arrange a refreshed startup log file so startup-phase checks run past login evidence.
	refreshedLog := filepath.Join(t.TempDir(), "agy.log")
	require.NoError(t, os.WriteFile(refreshedLog, []byte("Experiments refreshed after login\n"), 0o600))

	cases := []struct {
		name      string
		screen    string
		wantReady bool
		wantErr   string
	}{
		{
			name: "startup overlay blocks ready footer during startup",
			screen: "Signing in...\n" +
				">\n" +
				"? for shortcuts\n",
			wantReady: false,
			wantErr:   "",
		},
		{
			name:      "launch blocker fails readiness during startup",
			screen:    "Do you trust the contents of this project?\n",
			wantReady: false,
			wantErr:   "blocked Antigravity startup",
		},
		{
			name: "clean startup editor becomes ready once login refresh is logged",
			screen: ">\n" +
				"? for shortcuts\n",
			wantReady: true,
			wantErr:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by evaluating startup readiness with the launch log path.
			got, err := CheckReady(tc.screen, refreshedLog)

			// Assert the expected startup error or readiness outcome.
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantReady, got.Ready)
		})
	}
}
