//go:build integration

package quota

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
)

// TestProbeSuccessAndProtocolSequence verifies initialize, account/read, and rateLimits/read without thread/start.
func TestProbeSuccessAndProtocolSequence(t *testing.T) {
	t.Parallel()

	// Arrange a fake codex app-server logging received lines and exercising notifications and server requests.
	dir := t.TempDir()
	logFile := filepath.Join(dir, "requests.log")
	writeFakeCodexCLI(t, dir, fmt.Sprintf(`
[ "$1" = "app-server" ] && [ "$2" = "--stdio" ] || exit 9
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %q
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
    *'"method":"account/read"'*)
      printf '{"jsonrpc":"2.0","method":"custom/notice","params":{}}\n'
      printf '{"jsonrpc":"2.0","id":"srv-1","method":"custom/ping"}\n'
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"account":{"type":"chatgpt"}}}\n' "$id"
      ;;
    *'"method":"account/rateLimits/read"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"rateLimitsByLimitId":{"codex":' "$id"
      printf '{"limitId":"codex","primary":{"usedPercent":27,"windowDurationMins":10080,'
      printf '"resetsAt":1780920000},"secondary":{"usedPercent":12,"windowDurationMins":300,'
      printf '"resetsAt":1780320000},"planType":"prolite",'
      printf '"credits":{"hasCredits":true,"unlimited":false,"balance":"62238.3570750000"}}}}}\n'
      ;;
  esac
done
`, logFile))

	backend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       filepath.Join(dir, "codex"),
		ExtraArgs: nil,
		Env:       nil,
		Settings:  []byte(fmt.Sprintf(`{"codex_home":%q}`, filepath.Join(dir, "home"))),
	}

	// Act by running the isolated one-shot probe.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result, err := Probe(ctx, backend, "dev-test")

	// Assert snapshot values and verify the exact RPC sequence had no thread/start.
	require.NoError(t, err)
	require.False(t, result.Unavailable)
	snap, ok := result.Snapshot.Get()
	require.True(t, ok)
	require.Equal(t, mo.Some("Prolite"), snap.Plan)
	require.Equal(t, mo.Some(domainquota.Credits{
		Unlimited: false,
		Balance:   mo.Some("62238.3570750000"),
	}), snap.Credits)
	require.Len(t, snap.Groups, 1)
	require.Empty(t, snap.Groups[0].Name)
	require.Len(t, snap.Groups[0].Windows, 2)
	require.Equal(t, "5h", snap.Groups[0].Windows[0].Key)
	require.Equal(t, 88, snap.Groups[0].Windows[0].RemainingPercent)
	require.Equal(t, "wk", snap.Groups[0].Windows[1].Key)
	require.Equal(t, 73, snap.Groups[0].Windows[1].RemainingPercent)

	rawLog, readErr := os.ReadFile(logFile)
	require.NoError(t, readErr)
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	require.NotContains(t, string(rawLog), framing.ThreadStart)

	var methods []string
	var sawRefreshFalse, sawExcludeResetTrue bool
	for _, line := range lines {
		var env struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &env))
		if env.Method != "" {
			methods = append(methods, env.Method)
		}
		if env.Method == framing.AccountRead && env.Params["refreshToken"] == false {
			sawRefreshFalse = true
		}
		if env.Method == framing.RateLimitsRead && env.Params["excludeResetCreditDetails"] == true {
			sawExcludeResetTrue = true
		}
	}
	require.Equal(
		t,
		[]string{framing.Initialize, framing.Initialized, framing.AccountRead, framing.RateLimitsRead},
		methods,
	)
	require.True(t, sawRefreshFalse)
	require.True(t, sawExcludeResetTrue)
}

// TestProbeAuthModesAndActionableErrors verifies non-subscription omission, signed-out errors, and relative paths.
func TestProbeAuthModesAndActionableErrors(t *testing.T) {
	t.Parallel()

	// Arrange a fake codex app-server whose account/read response is driven by FAKE_ACCOUNT_MODE.
	dir := t.TempDir()
	spawnMarker := filepath.Join(dir, "spawned")
	writeFakeCodexCLI(t, dir, fmt.Sprintf(`
: > %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
    *'"method":"account/read"'*)
      case "$FAKE_ACCOUNT_MODE" in
        apiKey)
          printf '{"jsonrpc":"2.0","id":%%s,"result":{"account":{"type":"apiKey"}}}\n' "$id"
          ;;
        null)
          printf '{"jsonrpc":"2.0","id":%%s,"result":{"account":null}}\n' "$id"
          ;;
        unknown)
          printf '{"jsonrpc":"2.0","id":%%s,"result":{"account":{"type":"mystery"}}}\n' "$id"
          ;;
      esac
      ;;
    *'"method":"account/rateLimits/read"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"error":{"code":-32600,' "$id"
      printf '"message":"codex account authentication required to read rate limits"}}\n'
      ;;
  esac
done
`, spawnMarker))

	// Act on a relative CODEX_HOME before any valid probe so we verify the CLI is never spawned.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	codexBin := filepath.Join(dir, "codex")
	relBackend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       codexBin,
		ExtraArgs: nil,
		Env:       map[string]string{"CODEX_HOME": "./relative-codex"},
		Settings:  []byte(`{"codex_home":""}`),
	}
	_, relErr := Probe(ctx, relBackend, "dev-test")
	// Assert actionable error without launching the CLI.
	require.Error(t, relErr)
	require.ErrorContains(t, relErr, "CODEX_HOME")
	require.NoFileExists(t, spawnMarker)

	// Act on apiKey auth mode.
	apiKeyBackend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       codexBin,
		ExtraArgs: nil,
		Env:       map[string]string{"FAKE_ACCOUNT_MODE": "apiKey"},
		Settings:  []byte(fmt.Sprintf(`{"codex_home":%q}`, filepath.Join(dir, "home"))),
	}
	apiRes, err := Probe(ctx, apiKeyBackend, "dev-test")
	// Assert apiKey reports Unavailable without error.
	require.NoError(t, err)
	require.True(t, apiRes.Unavailable)
	require.True(t, apiRes.Snapshot.IsNone())

	// Act on account: null (signed out).
	signedOutBackend := apiKeyBackend
	signedOutBackend.Env = map[string]string{"FAKE_ACCOUNT_MODE": "null"}
	_, signedOutErr := Probe(ctx, signedOutBackend, "dev-test")
	// Assert Codex's concrete error message surfaces cleanly without JSON-RPC wrapper clutter.
	require.Error(t, signedOutErr)
	require.Equal(t, "codex account authentication required to read rate limits", signedOutErr.Error())

	// Act on unrecognized account.type.
	unknownBackend := apiKeyBackend
	unknownBackend.Env = map[string]string{"FAKE_ACCOUNT_MODE": "unknown"}
	_, unknownErr := Probe(ctx, unknownBackend, "dev-test")
	// Assert unrecognized auth type returns an explicit error.
	require.Error(t, unknownErr)
	require.ErrorContains(t, unknownErr, "mystery")

	// Act on a missing executable to verify spawn failures return cleanly without leaking resources.
	missingBackend := apiKeyBackend
	missingBackend.Bin = filepath.Join(dir, "does-not-exist")
	_, missingErr := Probe(ctx, missingBackend, "dev-test")
	require.Error(t, missingErr)
}

// TestProbeCancelReapsProcessGroupAndDrainsScanner verifies cancellation reaps the process group and drains stdout.
func TestProbeCancelReapsProcessGroupAndDrainsScanner(t *testing.T) {
	t.Parallel()

	// Arrange a fake codex app-server that spawns a child sleep process, signals readiness, and hangs after initialize.
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "ready")
	childPIDFile := filepath.Join(dir, "child.pid")
	writeFakeCodexCLI(t, dir, fmt.Sprintf(`
/bin/sleep 60 &
child=$!
printf '%%s\n' "$child" > %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
    *'"method":"account/read"'*)
      : > %q
      wait "$child"
      ;;
  esac
done
`, childPIDFile, readyFile))

	backend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       filepath.Join(dir, "codex"),
		ExtraArgs: nil,
		Env:       nil,
		Settings:  []byte(fmt.Sprintf(`{"codex_home":%q}`, filepath.Join(dir, "home"))),
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// Act by launching Probe and canceling as soon as account/read reaches the hanging subprocess.
	done := make(chan error, 1)
	go func() {
		_, probeErr := Probe(ctx, backend, "dev-test")
		done <- probeErr
	}()

	require.Eventually(t, func() bool {
		_, statErr := os.Stat(readyFile)
		return statErr == nil
	}, 5*time.Second, 10*time.Millisecond)
	cancel()

	var probeErr error
	select {
	case probeErr = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Probe did not return after context cancellation")
	}

	// Assert cancellation error is preserved and the spawned child in the process group is gone.
	require.ErrorIs(t, probeErr, context.Canceled)
	pidBytes, err := os.ReadFile(childPIDFile)
	require.NoError(t, err)
	childPID, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return syscall.Kill(childPID, 0) == syscall.ESRCH
	}, 5*time.Second, 10*time.Millisecond)
}

// TestProbeDeadlineAppendsStderrDiagnostic verifies timed-out probes preserve both deadline and stderr tail.
func TestProbeDeadlineAppendsStderrDiagnostic(t *testing.T) {
	t.Parallel()

	// Arrange a fake codex app-server that writes a stderr diagnostic sentinel, spawns a child, and hangs past deadline.
	const sentinel = "diagnostic-before-hang: auth proxy stalled"
	dir := t.TempDir()
	childPIDFile := filepath.Join(dir, "child.pid")
	writeFakeCodexCLI(t, dir, fmt.Sprintf(`
printf '%%s\n' %q >&2
/bin/sleep 60 &
child=$!
printf '%%s\n' "$child" > %q
wait "$child"
`, sentinel, childPIDFile))

	backend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       filepath.Join(dir, "codex"),
		ExtraArgs: nil,
		Env:       nil,
		Settings:  []byte(fmt.Sprintf(`{"codex_home":%q}`, filepath.Join(dir, "home"))),
	}

	// Act by probing with a short deadline so initialize times out after stderr has been written.
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, probeErr := Probe(ctx, backend, "dev-test")

	// Assert human-readable timeout text + stderr without raw Go context internals, while errors.Is preserves deadline.
	require.Error(t, probeErr)
	require.ErrorIs(t, probeErr, context.DeadlineExceeded)
	require.Contains(t, probeErr.Error(), "Codex quota check timed out")
	require.NotContains(t, probeErr.Error(), "context deadline exceeded")
	require.NotContains(t, probeErr.Error(), "await Codex")
	require.ErrorContains(t, probeErr, sentinel)

	pidBytes, err := os.ReadFile(childPIDFile)
	require.NoError(t, err)
	childPID, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return syscall.Kill(childPID, 0) == syscall.ESRCH
	}, 5*time.Second, 10*time.Millisecond)

	// Arrange a fake codex app-server that prints a stderr diagnostic and exits immediately with status 1.
	exitDir := t.TempDir()
	const exitSentinel = "exit-diagnostic-once"
	writeFakeCodexCLI(t, exitDir, fmt.Sprintf(`
printf '%%s\n' %q >&2
exit 1
`, exitSentinel))
	exitBackend := backend
	exitBackend.Bin = filepath.Join(exitDir, "codex")

	// Act by probing the exiting process.
	exitCtx, exitCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer exitCancel()
	_, exitErr := Probe(exitCtx, exitBackend, "dev-test")

	// Assert stderr appears once without duplicating ExitCause diagnostics.
	require.Error(t, exitErr)
	require.Equal(t, 1, strings.Count(exitErr.Error(), exitSentinel))
}

// writeFakeCodexCLI installs a fake codex executable in dir using testfs.WriteExecutable.
func writeFakeCodexCLI(t *testing.T, dir, script string) {
	t.Helper()
	target := filepath.Join(dir, "codex")
	require.NoError(t, testfs.WriteExecutable(target, []byte("#!/bin/sh\n"+script+"\n")))
}
