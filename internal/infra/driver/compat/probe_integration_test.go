//go:build integration

package compat

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
)

// TestVersionProbeBoundsBothStreams checks parser stability and diagnostic truncation with an actual subprocess.
func TestVersionProbeBoundsBothStreams(t *testing.T) {
	t.Parallel()
	// Arrange a fixture that produces a version before verbose stdout and can fail with verbose stderr.
	dir := t.TempDir()
	const path = "./probe"
	const script = `#!/bin/sh
printf '\n1.7.0\nstdout byte \376 and valid caf\303\251 \357\277\275\n'
/usr/bin/head -c 131072 /dev/zero | /usr/bin/tr '\000' x
if [ -f fail ]; then
  printf 'discarded stderr prefix\n' >&2
  /usr/bin/head -c 131072 /dev/zero | /usr/bin/tr '\000' y >&2
  printf '\nlast failure detail!\nsecond line.\nstderr byte \377 and valid caf\303\251 \357\277\275\n' >&2
  exit 23
fi
`
	require.NoError(t, testfs.WriteExecutable(filepath.Join(dir, path), []byte(script)))
	rules := MustNewCompatibility("", nil, []Route[string]{{
		Since:      "1.7.0",
		HandlerID:  "fixture",
		Verified:   []string{"1.7.0"},
		Operations: "v1",
	}})
	// Act on the successful probe and then its failing variant, using a path relative to the probe cwd.
	success, ops := ProbeExecutable(t.Context(), path, dir, nil, rules)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "fail"), nil, 0o600))
	failed, failedOps := ProbeExecutable(t.Context(), path, dir, nil, rules)
	// Assert the leading version is unchanged and the two bounded excerpts report their truncation separately.
	require.NoError(t, success.Failure)
	require.Equal(t, "1.7.0", success.Version)
	require.Equal(t, "v1", ops)
	require.Empty(t, failedOps)
	require.ErrorContains(t, failed.Failure, "exit status 23")
	require.ErrorContains(t, failed.Failure, "stdout truncated: showing first 65536")
	require.ErrorContains(t, failed.Failure, "stderr truncated: showing last 65536")
	require.ErrorContains(t, failed.Failure, "last failure detail!\nsecond line.")
	require.ErrorContains(t, failed.Failure, `stdout byte \xfe and valid café �`)
	require.ErrorContains(t, failed.Failure, `stderr byte \xff and valid café �`)
	require.NotContains(t, failed.Failure.Error(), "discarded stderr prefix")
	const diagnosticLimit = 64 << 10
	require.Less(t, len(failed.Failure.Error()), 2*diagnosticLimit+1024)

	// Arrange a runnable marker script and an empty compatibility table.
	marker := filepath.Join(dir, "ran")
	markerScript := filepath.Join(dir, "marker-cli")
	require.NoError(t, testfs.WriteExecutable(markerScript, []byte("#!/bin/sh\ntouch "+marker+"\necho 1.7.0\n")))
	var empty Compatibility[string]
	// Act by probing the runnable script with an empty table.
	emptyAvail, emptyOps := ProbeExecutable(t.Context(), markerScript, dir, nil, empty)
	// Assert ProbeExecutable fails before executing the binary.
	require.EqualError(t, emptyAvail.Failure, "no CLI compatibility routes configured")
	require.Empty(t, emptyOps)
	_, statErr := os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist)
}
