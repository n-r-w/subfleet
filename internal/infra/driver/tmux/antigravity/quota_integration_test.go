//go:build integration

package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
)

// TestTmuxServiceProbeQuotaWithoutTmuxServer verifies tmux.Service probes Antigravity CLI without requiring tmux.
func TestTmuxServiceProbeQuotaWithoutTmuxServer(t *testing.T) {
	// Arrange a temp directory with only a fake agy CLI (no tmux binary on PATH).
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "agy")
	const usageJSON = `{"command":{"data":{"groups":[{` +
		`"name":"Gemini Models","buckets":[` +
		`{"window":"weekly","remaining_fraction":0.9},` +
		`{"window":"5h","remaining_fraction":0.4}` +
		`]}]}}}`
	const script = `#!/bin/sh
if [ "${AGY_CLI_DISABLE_AUTO_UPDATE:-}" != "true" ]; then
  printf 'missing AGY_CLI_DISABLE_AUTO_UPDATE\n' >&2
  exit 1
fi
printf '%s\n' '` + usageJSON + `'
`
	require.NoError(t, os.WriteFile(fakeBin, []byte(script), 0o700))
	t.Setenv("PATH", dir)

	svc := tmux.New(map[driver.ProfileKind]tmux.ProfileRegistration{
		driver.Antigravity: Registration(""),
	})

	// Act by probing quota through tmux.Service with no tmux executable available.
	res, err := svc.ProbeQuota(t.Context(), policy.Backend{
		Driver:    driver.TmuxSession,
		Profile:   driver.Antigravity,
		Bin:       fakeBin,
		ExtraArgs: nil,
		Env:       nil,
		Settings:  []byte(`{"profile_settings":"eyJkYXRhX2RpciI6Ii9ub25leGlzdGVudC9kYXRhX2RpciJ9"}`),
	})

	// Assert probing succeeds without tmux and returns normalized 5h-before-Weekly windows.
	require.NoError(t, err)
	require.False(t, res.Unavailable)
	snap, ok := res.Snapshot.Get()
	require.True(t, ok)
	require.Len(t, snap.Groups, 1)
	require.Len(t, snap.Groups[0].Windows, 2)
	require.Equal(t, "5h", snap.Groups[0].Windows[0].Key)
	require.Equal(t, 40, snap.Groups[0].Windows[0].RemainingPercent)
	require.Equal(t, "wk", snap.Groups[0].Windows[1].Key)
	require.Equal(t, 90, snap.Groups[0].Windows[1].RemainingPercent)
}
