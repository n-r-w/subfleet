//go:build integration

package quota

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
)

// TestProbeInvokesUsageJSONWithArgsAndEnv verifies plain usage --json argv, default .gemini, and custom-dir rejection.
func TestProbeInvokesUsageJSONWithArgsAndEnv(t *testing.T) {
	t.Parallel()

	// Arrange a fake agy executable that rejects --gemini-dir/--gemini_dir like agy 1.6.6 and records invocations.
	dir := t.TempDir()
	captureFile := filepath.Join(dir, "capture.txt")
	const usageJSON = `{` +
		`"command":{"data":{"groups":[{` +
		`"name":"Gemini Models","description":"Gemini 2.5 Pro","buckets":[` +
		`{"window":"weekly","remaining_fraction":0.8,"reset_time":"2026-04-27T00:00:00Z"},` +
		`{"window":"5h","remaining_fraction":0.5,"reset_time":"2026-04-20T15:00:00Z"}` +
		`]}]}}}`
	fakeBin := writeFakeAgy(t, dir, `#!/bin/sh
{
  printf 'ARGS:'
  for a in "$@"; do
    printf '[%s]' "$a"
  done
  printf '\nAUTO_UPDATE=%s\nCUSTOM_VAR=%s\n' "${AGY_CLI_DISABLE_AUTO_UPDATE:-}" "${CUSTOM_VAR:-}"
} > "`+captureFile+`"
for a in "$@"; do
  case "$a" in
    --gemini-dir|--gemini-dir=*|--gemini_dir|--gemini_dir=*)
      printf 'flags provided but not defined: %s\n' "$a" >&2
      exit 2
      ;;
  esac
done
printf '%s\n' '`+usageJSON+`'
`)

	// Act by probing without --gemini-dir.
	res, err := Probe(t.Context(), Selectors{
		Executable: fakeBin,
		Env: map[string]string{
			"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
			"CUSTOM_VAR":                  "alpha",
		},
		ExtraArgs: []string{"--add-dir", "/tmp"},
	})

	// Assert plain usage --json invocation, merged env, and normalized snapshot ordering (5h before Weekly).
	require.NoError(t, err)
	require.False(t, res.Unavailable)
	snap, ok := res.Snapshot.Get()
	require.True(t, ok)
	require.False(t, snap.UpdatedAt.IsZero())
	require.Len(t, snap.Groups, 1)
	require.Equal(t, "Gemini Models", snap.Groups[0].Name)
	require.Len(t, snap.Groups[0].Windows, 2)
	require.Equal(t, "5h", snap.Groups[0].Windows[0].Key)
	require.Equal(t, 50, snap.Groups[0].Windows[0].RemainingPercent)
	require.Equal(t, "wk", snap.Groups[0].Windows[1].Key)
	require.Equal(t, 80, snap.Groups[0].Windows[1].RemainingPercent)

	captured, readErr := os.ReadFile(captureFile)
	require.NoError(t, readErr)
	require.Contains(t, string(captured), "ARGS:[usage][--json]\n")
	require.Contains(t, string(captured), "AUTO_UPDATE=true\n")
	require.Contains(t, string(captured), "CUSTOM_VAR=alpha\n")

	// Act by probing explicit default .gemini values with both hyphen and underscore spellings.
	for _, defaultArgs := range [][]string{
		{"--gemini-dir", ".gemini"},
		{"--gemini_dir=./.gemini/"},
	} {
		require.NoError(t, os.Remove(captureFile))
		res, err = Probe(t.Context(), Selectors{
			Executable: fakeBin,
			Env: map[string]string{
				"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
			},
			ExtraArgs: defaultArgs,
		})

		// Assert explicit default .gemini runs plain usage --json without forwarding the ACP flag.
		require.NoError(t, err)
		require.True(t, res.Snapshot.IsSome())
		captured, readErr = os.ReadFile(captureFile)
		require.NoError(t, readErr)
		require.Contains(t, string(captured), "ARGS:[usage][--json]\n")
	}

	// Act by probing non-default directory overrides for both spellings.
	for _, customArgs := range [][]string{
		{"--gemini-dir", "/tmp/first", "--gemini-dir=/tmp/second dir/"},
		{"--gemini_dir", "/tmp/isolated"},
	} {
		require.NoError(t, os.RemoveAll(captureFile))
		_, err = Probe(t.Context(), Selectors{
			Executable: fakeBin,
			Env: map[string]string{
				"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
			},
			ExtraArgs: customArgs,
		})

		// Assert an actionable error is returned without spawning agy against the wrong home.
		require.Error(t, err)
		require.ErrorContains(t, err, "GEMINI_CLI_HOME")
		require.NoFileExists(t, captureFile)
	}

	// Act by probing an independent default sibling after custom-directory rejections.
	res, err = Probe(t.Context(), Selectors{
		Executable: fakeBin,
		Env: map[string]string{
			"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
		},
		ExtraArgs: nil,
	})

	// Assert the default sibling continues probing normally.
	require.NoError(t, err)
	require.True(t, res.Snapshot.IsSome())
	captured, readErr = os.ReadFile(captureFile)
	require.NoError(t, readErr)
	require.Contains(t, string(captured), "ARGS:[usage][--json]\n")
}

// TestProbePreservesNonZeroExitErrorAndStderr verifies complete captured stderr diagnostics on CLI failure.
func TestProbePreservesNonZeroExitErrorAndStderr(t *testing.T) {
	t.Parallel()

	// Arrange a fake agy executable that writes diagnostic output to stderr and exits non-zero.
	dir := t.TempDir()
	fakeBin := writeFakeAgy(t, dir, `#!/bin/sh
echo "authentication expired: run agy login" >&2
echo "detail: refresh token revoked" >&2
exit 1
`)

	// Act by probing the failing executable.
	_, err := Probe(t.Context(), Selectors{
		Executable: fakeBin,
		Env:        nil,
		ExtraArgs:  nil,
	})

	// Assert the returned error preserves the stderr diagnostic lines.
	require.Error(t, err)
	require.Contains(t, err.Error(), "authentication expired: run agy login")
	require.Contains(t, err.Error(), "detail: refresh token revoked")

	// Arrange a fake agy executable that exits zero but emits malformed JSON.
	badJSONBin := writeFakeAgy(t, t.TempDir(), `#!/bin/sh
printf '{invalid'
`)

	// Act by probing the executable returning malformed JSON.
	_, err = Probe(t.Context(), Selectors{
		Executable: badJSONBin,
		Env:        nil,
		ExtraArgs:  nil,
	})

	// Assert decode failure is returned as an error.
	require.Error(t, err)
}

// TestProbeRespectsContextCancellation verifies hanging CLI probes terminate promptly when context is canceled.
func TestProbeRespectsContextCancellation(t *testing.T) {
	t.Parallel()

	// Arrange a fake agy executable that signals startup via a ready file and then blocks indefinitely.
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "started")
	fakeBin := writeFakeAgy(t, dir, `#!/bin/sh
: > "`+readyFile+`"
sleep 30
`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// Act by starting the probe and canceling as soon as the process has started.
	errCh := make(chan error, 1)
	go func() {
		_, probeErr := Probe(ctx, Selectors{
			Executable: fakeBin,
			Env:        nil,
			ExtraArgs:  nil,
		})
		errCh <- probeErr
	}()

	require.Eventually(t, func() bool {
		_, statErr := os.Stat(readyFile)
		return statErr == nil
	}, 3*time.Second, 10*time.Millisecond)
	cancel()

	// Assert the probe returns context.Canceled promptly without waiting for sleep 30.
	select {
	case err := <-errCh:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("probe did not terminate promptly after context cancellation")
	}

	// Arrange a hanging agy executable that emits stderr before hitting a caller timeout.
	timeoutDir := t.TempDir()
	const stderrHint = "upstream proxy stalled"
	timeoutBin := writeFakeAgy(t, timeoutDir, `#!/bin/sh
echo "`+stderrHint+`" >&2
sleep 30
`)
	timeoutCtx, timeoutCancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer timeoutCancel()

	// Act by probing with a short timeout.
	_, timeoutErr := Probe(timeoutCtx, Selectors{
		Executable: timeoutBin,
		Env:        nil,
		ExtraArgs:  nil,
	})

	// Assert timeout text avoids Go context/signal jargon while preserving stderr and DeadlineExceeded cause.
	require.Error(t, timeoutErr)
	require.ErrorIs(t, timeoutErr, context.DeadlineExceeded)
	require.Contains(t, timeoutErr.Error(), "Antigravity quota check timed out")
	require.NotContains(t, timeoutErr.Error(), "context deadline exceeded")
	require.NotContains(t, timeoutErr.Error(), "signal: killed")
	require.Contains(t, timeoutErr.Error(), stderrHint)
}

func writeFakeAgy(t *testing.T, dir, script string) string {
	t.Helper()
	binPath := filepath.Join(dir, "agy")
	require.NoError(t, testfs.WriteExecutable(binPath, []byte(strings.TrimLeft(script, "\n"))))
	return binPath
}
