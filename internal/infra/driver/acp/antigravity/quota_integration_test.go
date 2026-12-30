//go:build integration

package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
)

// TestACPServiceProbeQuotaAntigravity verifies ACP service probing merges profile default env and decodes usage JSON.
func TestACPServiceProbeQuotaAntigravity(t *testing.T) {
	t.Parallel()

	// Arrange an ACP service with the real Antigravity profile and a fake agy CLI verifying AGY_CLI_DISABLE_AUTO_UPDATE.
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "agy")
	const script = `#!/bin/sh
if [ "${AGY_CLI_DISABLE_AUTO_UPDATE:-}" != "true" ]; then
  echo "missing AGY_CLI_DISABLE_AUTO_UPDATE" >&2
  exit 1
fi
cat <<'EOF'
{"command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.6}]}]}}}
EOF
`
	require.NoError(t, os.WriteFile(fakeBin, []byte(script), 0o700))

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(""),
	}, "test")

	// Act by probing quota through acp.Service.
	res, err := svc.ProbeQuota(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       fakeBin,
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})

	// Assert the probe succeeds and returns the decoded measurement.
	require.NoError(t, err)
	require.False(t, res.Unavailable)
	snap, ok := res.Snapshot.Get()
	require.True(t, ok)
	require.Len(t, snap.Groups, 1)
	require.Equal(t, 60, snap.Groups[0].Windows[0].RemainingPercent)
}
