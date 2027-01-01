//go:build integration

package codex

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestProbeModelCatalogSuccessAndNeutralLaunch verifies probe-neutral Codex model discovery and pagination.
func TestProbeModelCatalogSuccessAndNeutralLaunch(t *testing.T) {
	t.Parallel()

	// Arrange a fake codex binary on a custom PATH directory logging argv, env, and received RPCs.
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	require.NoError(t, os.MkdirAll(binDir, 0o750))
	codexHome := filepath.Join(dir, "codex-home")
	logFile := filepath.Join(dir, "requests.log")
	envFile := filepath.Join(dir, "env.log")
	argsFile := filepath.Join(dir, "args.log")

	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  printf 'codex-cli 0.179.0\n'
  exit 0
fi
printf '%%s\n' "$*" > %q
printf 'HOME=%%s\nPROOF=%%s\nSESSION=%%s\n' "$CODEX_HOME" "$%s" "$%s" > %q
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %q
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
    *'"method":"model/list"'*)
      case "$line" in
        *'"cursor":"p2"'*)
          printf '{"jsonrpc":"2.0","id":%%s,"result":{"data":[' "$id"
          printf '{"model":"gpt-bare","hidden":false,"inputModalities":["text"],'
          printf '"supportedReasoningEfforts":[]}]}}\n'
          ;;
        *)
          printf '{"jsonrpc":"2.0","id":%%s,"result":{"data":[' "$id"
          printf '{"model":"gpt-5.4","hidden":false,"inputModalities":["text","image"],'
          printf '"supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"high"}]},'
          printf '{"model":"hidden-vision","hidden":true,"inputModalities":["text","image"]}'
          printf '],"nextCursor":"p2"}}\n'
          ;;
      esac
      ;;
  esac
done
`, argsFile, env.ManagedProofEnv, env.SessionIDEnv, envFile, logFile)
	require.NoError(t, testfs.WriteExecutable(filepath.Join(binDir, "codex-custom"), []byte(script)))

	svc := New("dev-test")
	settings := testManagedSettings(config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       "codex-custom",
		ExtraArgs: []string{"-c", "foo=bar"},
		Env: map[string]string{
			"PATH": binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		},
		Settings: []byte(fmt.Sprintf(`{"codex_home":%q}`, codexHome)),
	}, "", "")

	// Act by probing the model catalog.
	snap, err := svc.ProbeModelCatalog(t.Context(), settings)
	require.NoError(t, err)

	// Assert catalog mapping and probe-neutral invocation with no bridge, proof, or thread creation.
	require.True(t, snap.ImageKnown)
	require.Equal(t, []chat.Model{
		{Name: "gpt-5.4", Thinking: []string{"low", "high"}, ModelOnly: false},
		{Name: "gpt-bare", Thinking: []string{}, ModelOnly: true},
	}, snap.Models)
	require.True(t, snap.Images["gpt-5.4"].Supported)
	require.True(t, snap.Images["hidden-vision"].Supported)
	require.False(t, snap.Images["gpt-bare"].Supported)

	gotArgs, readErr := os.ReadFile(argsFile)
	require.NoError(t, readErr)
	require.Equal(t, "-c foo=bar app-server --stdio", strings.TrimSpace(string(gotArgs)))
	require.NotContains(t, string(gotArgs), "mcp_servers.subfleet")

	gotEnv, readErr := os.ReadFile(envFile)
	require.NoError(t, readErr)
	require.Contains(t, string(gotEnv), "HOME="+codexHome)
	require.Contains(t, string(gotEnv), "PROOF=\n")
	require.Contains(t, string(gotEnv), "SESSION=\n")

	gotLog, readErr := os.ReadFile(logFile)
	require.NoError(t, readErr)
	require.NotContains(t, string(gotLog), framing.ThreadStart)
	require.NotContains(t, string(gotLog), "config/read")
}

// TestProbeModelCatalogErrorsAndRedaction verifies empty catalogs, repeated cursors, and secret redaction fail safely.
func TestProbeModelCatalogErrorsAndRedaction(t *testing.T) {
	t.Parallel()

	t.Run("empty selectable models fails", func(t *testing.T) {
		t.Parallel()
		// Arrange a fake Codex CLI returning only a hidden model.
		bin := writeFakeProbeCodexCLI(t, `
    *'"method":"model/list"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"data":[{"model":"hidden-only","hidden":true}]}}\n' "$id"
      ;;`)
		svc := New("dev-test")

		// Act by probing the catalog.
		_, err := svc.ProbeModelCatalog(t.Context(), testManagedSettings(config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  []byte(`{}`),
		}, "", ""))

		// Assert an explicit error is returned rather than an empty catalog.
		require.Error(t, err)
	})

	t.Run("repeated cursor fails", func(t *testing.T) {
		t.Parallel()
		// Arrange a fake Codex CLI repeating the same pagination cursor.
		bin := writeFakeProbeCodexCLI(t, `
    *'"method":"model/list"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"data":[{"model":"gpt-5.4"}],"nextCursor":"loop"}}\n' "$id"
      ;;`)
		svc := New("dev-test")

		// Act by probing the catalog.
		_, err := svc.ProbeModelCatalog(t.Context(), testManagedSettings(config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  []byte(`{}`),
		}, "", ""))

		// Assert pagination terminates with an explicit error.
		require.Error(t, err)
		require.Contains(t, err.Error(), "cursor")
	})

	t.Run("rpc error and stderr redact configured secrets and bearer tokens", func(t *testing.T) {
		t.Parallel()
		// Arrange a fake Codex CLI writing secrets to stderr and RPC error payload.
		bin := writeFakeProbeCodexCLI(t, `
    *'"method":"model/list"'*)
      printf 'stderr leaked cfg-env-secret Bearer stderr-tok-77\n' >&2
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,' "$id"
      printf '"message":"gateway auth Bearer rpc-tok-88","data":{"api_key":"cfg-env-secret"}}}\n'
      ;;`)
		svc := New("dev-test")

		// Act by probing with a configured secret env var.
		_, err := svc.ProbeModelCatalog(t.Context(), testManagedSettings(config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env: map[string]string{
				"OPENAI_API_KEY": "cfg-env-secret",
			},
			Settings: []byte(`{}`),
		}, "", ""))

		// Assert all secrets are scrubbed from the returned error.
		require.Error(t, err)
		require.NotContains(t, err.Error(), "cfg-env-secret")
		require.NotContains(t, err.Error(), "stderr-tok-77")
		require.NotContains(t, err.Error(), "rpc-tok-88")
		require.Contains(t, err.Error(), "[redacted]")
	})
}

// TestProbeModelCatalogCancellationReapsProcessGroup verifies canceling a stalled catalog probe reaps child processes.
func TestProbeModelCatalogCancellationReapsProcessGroup(t *testing.T) {
	t.Parallel()

	// Arrange a fake Codex CLI that spawns a lingering descendant and stalls on model/list.
	dir := t.TempDir()
	childPIDFile := filepath.Join(dir, "child.pid")
	readyFile := filepath.Join(dir, "ready")
	bin := filepath.Join(dir, "codex")
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  printf 'codex-cli 0.179.0\n'
  exit 0
fi
sleep 60 &
printf '%%s\n' "$!" > %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
    *'"method":"model/list"'*)
      : > %q
      sleep 60
      ;;
  esac
done
`, childPIDFile, readyFile)
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	svc := New("dev-test")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// Act by launching the probe and canceling once model/list is stalled.
	errCh := make(chan error, 1)
	go func() {
		_, err := svc.ProbeModelCatalog(ctx, testManagedSettings(config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  []byte(`{}`),
		}, "", ""))
		errCh <- err
	}()

	require.Eventually(t, func() bool {
		_, statErr := os.Stat(readyFile)
		return statErr == nil
	}, 5*time.Second, 10*time.Millisecond)
	cancel()

	// Assert context.Canceled is returned and the child process was reaped.
	select {
	case err := <-errCh:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("ProbeModelCatalog did not return promptly after cancellation")
	}

	rawPID, readErr := os.ReadFile(childPIDFile)
	require.NoError(t, readErr)
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	require.NoError(t, convErr)
	require.Eventually(t, func() bool {
		return syscall.Kill(pid, 0) != nil
	}, 5*time.Second, 20*time.Millisecond)
}

// TestManagedOpenLaunchOverrideAndFallback verifies fresh LaunchOverride, fallback, and resume isolation.
func TestManagedOpenLaunchOverrideAndFallback(t *testing.T) {
	t.Parallel()

	t.Run("native override applied and synced to turn/start", func(t *testing.T) {
		t.Parallel()
		// Arrange a fake managed Codex CLI recording thread/start and turn/start requests.
		dir := t.TempDir()
		logFile := filepath.Join(dir, "wire.log")
		bin := writeFakeManagedCodexCLI(t, dir, logFile, managedFakeConfig{
			mode:            "echo-override",
			fallbackModel:   "gpt-5.4",
			fallbackEff:     "medium",
			catalogModeFile: "",
		})
		svc := New("dev-test")
		backend := config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  []byte(`{}`),
		}
		settings := testManagedSettings(backend, "gpt-static", "low")
		settings.Choice.Instructions = "role"
		prepared, err := svc.PrepareManaged(t.Context(), settings, dir)
		require.NoError(t, err)

		// Act by opening with LaunchOverride and submitting a turn.
		events, sink := startDriverEventSink(t)
		h, err := svc.OpenManaged(t.Context(), prepared, testManagedOpen(dir, "", mo.Some(chat.Selection{
			Model:    "gpt-5.4-mini",
			Thinking: "medium",
		})), events)
		require.NoError(t, err)
		t.Cleanup(func() { _ = h.Close() })

		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			AttemptID: 1,
			Text:      "hello",
			Images:    nil,
			Trailing:  nil,
			Frozen:    settings.Choice.Instructions,
			Context:   "guidance",
		}, false))

		// Assert capabilities emitted override and both thread/start and turn/start carried the override.
		caps, ok := sink.latestCapabilities()
		require.True(t, ok)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "gpt-5.4-mini",
			Thinking: "medium",
		}), caps.Effective)

		requests := readWireRequests(t, logFile)
		threadStarts := requestsByMethod(requests, framing.ThreadStart)
		require.Len(t, threadStarts, 1)
		require.Equal(t, "gpt-5.4-mini", threadStarts[0]["model"])
		require.Equal(t, "medium", threadStarts[0]["config"].(map[string]any)["model_reasoning_effort"])

		turnStarts := requestsByMethod(requests, framing.TurnStart)
		require.Len(t, turnStarts, 1)
		require.Equal(t, "role", threadStarts[0]["developerInstructions"])
		additional := turnStarts[0]["additionalContext"].(map[string]any)
		require.Equal(t, "guidance", additional["subfleet"].(map[string]any)["value"])
		require.Equal(t, "gpt-5.4-mini", turnStarts[0]["model"])
		require.Equal(t, "medium", turnStarts[0]["effort"])
	})

	t.Run("stale override retries once without model/effort and syncs submission plan", func(t *testing.T) {
		t.Parallel()
		// Arrange a fake managed Codex CLI rejecting retired-model and falling back to gpt-5.4/medium.
		dir := t.TempDir()
		logFile := filepath.Join(dir, "wire.log")
		bin := writeFakeManagedCodexCLI(t, dir, logFile, managedFakeConfig{
			mode:            "reject-retired",
			fallbackModel:   "gpt-5.4",
			fallbackEff:     "medium",
			catalogModeFile: "",
		})
		svc := New("dev-test")
		backend := config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  []byte(`{}`),
		}
		prepared, err := svc.PrepareManaged(t.Context(), testManagedSettings(backend, "gpt-static", "high"), dir)
		require.NoError(t, err)

		// Act by opening with stale LaunchOverride and submitting a turn.
		events, sink := startDriverEventSink(t)
		h, err := svc.OpenManaged(t.Context(), prepared, testManagedOpen(dir, "", mo.Some(chat.Selection{
			Model:    "retired-model",
			Thinking: "xhigh",
		})), events)
		require.NoError(t, err)
		t.Cleanup(func() { _ = h.Close() })

		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			AttemptID: 1,
			Text:      "hello",
			Images:    nil,
			Trailing:  nil,
			Frozen:    "",
			Context:   "guidance",
		}, false))

		// Assert thread/start retried once without model/effort, capabilities published actual selection,
		// and turn/start sent the confirmed selection instead of the stale override or static config.
		caps, ok := sink.latestCapabilities()
		require.True(t, ok)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "gpt-5.4",
			Thinking: "medium",
		}), caps.Effective)

		requests := readWireRequests(t, logFile)
		threadStarts := requestsByMethod(requests, framing.ThreadStart)
		require.Len(t, threadStarts, 2)
		require.Equal(t, "retired-model", threadStarts[0]["model"])
		_, hasModel := threadStarts[1]["model"]
		require.False(t, hasModel)
		_, hasEffort := threadStarts[1]["config"].(map[string]any)["model_reasoning_effort"]
		require.False(t, hasEffort)

		turnStarts := requestsByMethod(requests, framing.TurnStart)
		require.Len(t, turnStarts, 1)
		require.Equal(t, "gpt-5.4", turnStarts[0]["model"])
		require.Equal(t, "medium", turnStarts[0]["effort"])
	})

	t.Run("non-selection rpc error fails without retrying", func(t *testing.T) {
		t.Parallel()
		// Arrange a fake managed Codex CLI returning an auth RPC error on thread/start.
		dir := t.TempDir()
		logFile := filepath.Join(dir, "wire.log")
		bin := writeFakeManagedCodexCLI(t, dir, logFile, managedFakeConfig{
			mode:            "auth-error",
			fallbackModel:   "gpt-5.4",
			fallbackEff:     "medium",
			catalogModeFile: "",
		})
		svc := New("dev-test")
		backend := config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  []byte(`{}`),
		}
		prepared, err := svc.PrepareManaged(t.Context(), testManagedSettings(backend, "", ""), dir)
		require.NoError(t, err)

		// Act by opening with LaunchOverride.
		events, _ := startDriverEventSink(t)
		_, err = svc.OpenManaged(t.Context(), prepared, testManagedOpen(dir, "", mo.Some(chat.Selection{
			Model:    "retired-model",
			Thinking: "high",
		})), events)

		// Assert open failed immediately without a second thread/start retry.
		require.Error(t, err)
		requests := readWireRequests(t, logFile)
		require.Len(t, requestsByMethod(requests, framing.ThreadStart), 1)
	})

	t.Run("saved resume never replays LaunchOverride", func(t *testing.T) {
		t.Parallel()
		// Arrange a fake managed Codex CLI handling thread/resume with static model/effort.
		dir := t.TempDir()
		logFile := filepath.Join(dir, "wire.log")
		bin := writeFakeManagedCodexCLI(t, dir, logFile, managedFakeConfig{
			mode:            "echo-override",
			fallbackModel:   "gpt-static",
			fallbackEff:     "low",
			catalogModeFile: "",
		})
		svc := New("dev-test")
		backend := config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  []byte(`{}`),
		}
		prepared, err := svc.PrepareManaged(t.Context(), testManagedSettings(backend, "gpt-static", "low"), dir)
		require.NoError(t, err)

		// Act by resuming a saved thread while passing a LaunchOverride.
		events, _ := startDriverEventSink(t)
		h, err := svc.OpenManaged(t.Context(), prepared, testManagedOpen(dir, "thr-saved", mo.Some(chat.Selection{
			Model:    "gpt-override",
			Thinking: "high",
		})), events)
		require.NoError(t, err)
		t.Cleanup(func() { _ = h.Close() })

		// Assert thread/resume received the static selection and never the LaunchOverride.
		requests := readWireRequests(t, logFile)
		resumes := requestsByMethod(requests, framing.ThreadResume)
		require.Len(t, resumes, 1)
		require.Equal(t, "gpt-static", resumes[0]["model"])
		require.Equal(t, "low", resumes[0]["config"].(map[string]any)["model_reasoning_effort"])
	})
}

// TestManagedHandleRefreshCapabilities verifies live handle refresh across idle, changed, error, and active turns.
func TestManagedHandleRefreshCapabilities(t *testing.T) {
	t.Parallel()

	// Arrange a fake managed Codex CLI whose model/list responses are controlled by a state file.
	dir := t.TempDir()
	logFile := filepath.Join(dir, "wire.log")
	catalogModeFile := filepath.Join(dir, "catalog.mode")
	require.NoError(t, os.WriteFile(catalogModeFile, []byte("v1"), 0o600))
	bin := writeFakeManagedCodexCLI(t, dir, logFile, managedFakeConfig{
		mode:            "refresh-driver",
		fallbackModel:   "gpt-5.4",
		fallbackEff:     "high",
		catalogModeFile: catalogModeFile,
	})
	svc := New("dev-test")
	backend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       bin,
		ExtraArgs: nil,
		Env: map[string]string{
			"OPENAI_API_KEY": "live-refresh-secret",
		},
		Settings: []byte(`{}`),
	}
	prepared, err := svc.PrepareManaged(t.Context(), testManagedSettings(backend, "gpt-5.4", "high"), dir)
	require.NoError(t, err)

	events, sink := startDriverEventSink(t)
	h, err := svc.OpenManaged(t.Context(), prepared, testManagedOpen(dir, "", mo.None[chat.Selection]()), events)
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Close() })

	refresher, ok := h.(executionuc.ManagedRefresher)
	require.True(t, ok)
	require.True(t, refresher.SupportsLiveRefresh())
	initialCaps, hasInitial := sink.latestCapabilities()
	require.True(t, hasInitial)
	require.Equal(t, int64(1), initialCaps.Revision)
	require.Len(t, initialCaps.Models, 1)
	beforeCount := sink.capabilitiesCount()

	// Act & Assert 1: unchanged refresh succeeds without emitting a new CapabilitiesChanged event.
	require.NoError(t, refresher.RefreshCapabilities(t.Context()))
	require.Equal(t, beforeCount, sink.capabilitiesCount())

	// Act & Assert 2: changed refresh updates models, bumps Revision, preserves Effective and retained provider.
	require.NoError(t, os.WriteFile(catalogModeFile, []byte("v2"), 0o600))
	require.NoError(t, refresher.RefreshCapabilities(t.Context()))
	require.Equal(t, beforeCount+1, sink.capabilitiesCount())
	updatedCaps, hasUpdated := sink.latestCapabilities()
	require.True(t, hasUpdated)
	require.Equal(t, int64(2), updatedCaps.Revision)
	require.Len(t, updatedCaps.Models, 2)
	require.Equal(t, mo.Some(chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	}), updatedCaps.Effective)

	// Act & Assert 3: error refresh redacts secrets and does not emit empty capabilities.
	require.NoError(t, os.WriteFile(catalogModeFile, []byte("error"), 0o600))
	refreshErr := refresher.RefreshCapabilities(t.Context())
	require.Error(t, refreshErr)
	require.NotContains(t, refreshErr.Error(), "live-refresh-secret")
	require.NotContains(t, refreshErr.Error(), "bearer-live-secret")
	require.Equal(t, beforeCount+1, sink.capabilitiesCount())

	// Act & Assert 4: refresh during an active turn is refused with ErrStaleHandle.
	require.NoError(t, h.Submit(t.Context(), executionuc.Input{
		AttemptID: 2,
		Text:      "hold-turn",
		Images:    nil,
		Trailing:  nil,
		Frozen:    "",
		Context:   "guidance",
	}, false))
	activeErr := refresher.RefreshCapabilities(t.Context())
	require.ErrorIs(t, activeErr, executionuc.ErrStaleHandle)

	// Verify modelProvider from initial thread/start was retained on subsequent model/list calls.
	requests := readWireRequests(t, logFile)
	modelLists := requestsByMethod(requests, "model/list")
	require.GreaterOrEqual(t, len(modelLists), 3)
	for _, params := range modelLists {
		require.Equal(t, "retained-provider", params["modelProvider"])
	}
}

// TestManagedHandleLiveLossRedactsStderr verifies live refresh process exit redacts secret env values on DriverEvent.
func TestManagedHandleLiveLossRedactsStderr(t *testing.T) {
	t.Parallel()

	// Arrange a live managed Codex handle with a configured secret env value echoed on stderr upon exit.
	dir := t.TempDir()
	logFile := filepath.Join(dir, "wire.log")
	catalogModeFile := filepath.Join(dir, "catalog.mode")
	require.NoError(t, os.WriteFile(catalogModeFile, []byte("v1"), 0o600))
	bin := writeFakeManagedCodexCLI(t, dir, logFile, managedFakeConfig{
		mode:            "refresh-driver",
		fallbackModel:   "gpt-5.4",
		fallbackEff:     "high",
		catalogModeFile: catalogModeFile,
	})
	svc := New("dev-test")
	backend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       bin,
		ExtraArgs: nil,
		Env: map[string]string{
			"OPENAI_API_KEY": "live-loss-env-secret",
		},
		Settings: []byte(`{}`),
	}
	prepared, err := svc.PrepareManaged(t.Context(), testManagedSettings(backend, "gpt-5.4", "high"), dir)
	require.NoError(t, err)
	events, sink := startDriverEventSink(t)
	h, err := svc.OpenManaged(t.Context(), prepared, testManagedOpen(dir, "", mo.None[chat.Selection]()), events)
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Close() })

	// Act: trigger a process exit during live refresh that echoes the configured secret on stderr.
	require.NoError(t, os.WriteFile(catalogModeFile, []byte("exit-secret"), 0o600))
	refresher := h.(executionuc.ManagedRefresher)
	refreshErr := refresher.RefreshCapabilities(t.Context())
	lossEvent := sink.awaitLoss(t)

	// Assert both the returned error and the published ProcessExit DriverEvent redact configured secrets.
	require.Error(t, refreshErr)
	require.NotContains(t, refreshErr.Error(), "live-loss-env-secret")
	require.Equal(t, executionuc.ProcessExit, lossEvent.Kind)
	require.Error(t, lossEvent.Cause)
	require.Contains(t, lossEvent.Cause.Error(), "stderr boom")
	require.NotContains(t, lossEvent.Cause.Error(), "live-loss-env-secret")
	require.NotContains(t, lossEvent.Cause.Error(), "bearer-stderr-secret")
}

// managedFakeConfig parameterizes the fake managed Codex CLI script for integration scenarios.
type managedFakeConfig struct {
	mode            string
	fallbackModel   string
	fallbackEff     string
	catalogModeFile string
}

// testManagedSettings constructs ManagedSettings with all fields explicitly initialized.
func testManagedSettings(backend config.Backend, model, thinking string) executionuc.ManagedSettings {
	return executionuc.ManagedSettings{
		Choice: config.ManagedOrchestrator{
			Backend:        "codex",
			Model:          model,
			Thinking:       thinking,
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend: backend,

		IdleTTLSeconds: 0,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}
}

// testManagedOpen constructs ManagedOpen with required bridge fields and an optional launch override.
func testManagedOpen(cwd, backendID string, override mo.Option[chat.Selection]) executionuc.ManagedOpen {
	return executionuc.ManagedOpen{
		DaemonURL: "http://127.0.0.1:41234",
		Request: executionuc.LaunchRequest{
			ID:           "session-test",
			SessionUsage: mo.None[execution.SessionUsage](),
			Agent:        "",
			PhysicalCWD:  cwd,
			Depth:        0,
			Epoch:        1,
			AttemptID:    1,
			BackendID:    backendID,
		},
		Proof:      "proof-test-secret",
		RetryProof: nil,
		ListedTools: func(context.Context) ([]string, error) {
			return []string{"subagent_start"}, nil
		},
		Guidance:       "managed guidance",
		LaunchOverride: override,
	}
}

// writeFakeProbeCodexCLI writes an executable fake Codex CLI that replies to --version, initialize, and custom cases.
func writeFakeProbeCodexCLI(t *testing.T, modelCase string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "codex")
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  printf 'codex-cli 0.179.0\n'
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
%s
  esac
done
`, modelCase)
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))
	return bin
}

// writeFakeManagedCodexCLI creates a fake managed Codex CLI handling open, catalog, and turn RPCs.
func writeFakeManagedCodexCLI(t *testing.T, dir, logFile string, cfg managedFakeConfig) string {
	t.Helper()
	bin := filepath.Join(dir, "codex")
	exe, err := os.Executable()
	require.NoError(t, err)
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  printf 'codex-cli 0.179.0\n'
  exit 0
fi
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %q
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
    *'"method":"config/read"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"config":{"mcp_servers":{"subfleet":{' "$id"
      printf '"command":%q,"args":["mcp","--url","http://127.0.0.1:41234"],'
      printf '"env_vars":["%s"],"environment_id":"local","enabled":true,'
      printf '"required":true,"default_tools_approval_mode":"approve","tool_timeout_sec":3600}}}}}\n'
      ;;
    *'"method":"thread/start"'*|*'"method":"thread/resume"'*)
      mode=%q
      if [ "$mode" = "auth-error" ]; then
        printf '{"jsonrpc":"2.0","id":%%s,"error":{"code":-32000,' "$id"
        printf '"message":"unauthorized: invalid token for model"}}\n'
        continue
      fi
      if [ "$mode" = "reject-retired" ]; then
        case "$line" in
          *'"model":"retired-model"'*)
            printf '{"jsonrpc":"2.0","id":%%s,"error":{"code":-32602,' "$id"
            printf '"message":"unsupported model: retired-model"}}\n'
            continue
            ;;
        esac
      fi
      model=$(printf '%%s' "$line" | sed -n 's/.*"model":"\([^"]*\)".*/\1/p')
      effort=$(printf '%%s' "$line" | sed -n 's/.*"model_reasoning_effort":"\([^"]*\)".*/\1/p')
      if [ -z "$model" ]; then
        model=%q
      fi
      if [ -z "$effort" ]; then
        effort=%q
      fi
      tid=$(printf '%%s' "$line" | sed -n 's/.*"threadId":"\([^"]*\)".*/\1/p')
      if [ -z "$tid" ]; then
        tid="thr-1"
      fi
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"thread":{"id":"%%s","cwd":%q,' "$id" "$tid"
      printf '"ephemeral":false,"status":{"type":"idle"},"turns":[]},"cwd":%q,'
      printf '"approvalPolicy":"never","sandbox":{"type":"dangerFullAccess"},'
      printf '"model":"%%s","reasoningEffort":"%%s","modelProvider":"retained-provider"}}\n' "$model" "$effort"
      ;;
    *'"method":"mcpServerStatus/list"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"data":[{"name":"subfleet",' "$id"
      printf '"runtimeStatus":"connected","serverInfo":{"name":"subfleet"},'
      printf '"tools":{"subagent_start":{}}}]}}\n'
      ;;
    *'"method":"model/list"'*)
      cmode="v1"
      if [ -n %q ] && [ -f %q ]; then
        cmode=$(cat %q)
      fi
      case "$cmode" in
        v2)
          printf '{"jsonrpc":"2.0","id":%%s,"result":{"data":[' "$id"
          printf '{"model":"gpt-5.4","hidden":false,"inputModalities":["text","image"],'
          printf '"supportedReasoningEfforts":[{"reasoningEffort":"high"}]},'
          printf '{"model":"gpt-5.5","hidden":false,"inputModalities":["text"],'
          printf '"supportedReasoningEfforts":[{"reasoningEffort":"medium"}]}]}}\n'
          ;;
        error)
          printf '{"jsonrpc":"2.0","id":%%s,"error":{"code":-32000,' "$id"
          printf '"message":"gateway failure Bearer bearer-live-secret",'
          printf '"data":{"api_key":"live-refresh-secret"}}}\n'
          ;;
        exit-secret)
          printf 'stderr boom %%s Bearer bearer-stderr-secret\n' "${OPENAI_API_KEY:-}" >&2
          exit 2
          ;;
        *)
          printf '{"jsonrpc":"2.0","id":%%s,"result":{"data":[' "$id"
          printf '{"model":"gpt-5.4","hidden":false,"inputModalities":["text","image"],'
          printf '"supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}}\n'
          ;;
      esac
      ;;
    *'"method":"turn/start"'*)
      client=$(printf '%%s' "$line" | sed -n 's/.*"clientUserMessageId":"\([^"]*\)".*/\1/p')
      text="hello"
      case "$line" in
        *'hold-turn'*)
          text="hold-turn"
          ;;
      esac
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"turn":{"id":"turn-1"}}}\n' "$id"
      printf '{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thr-1","turnId":"turn-1",'
      printf '"item":{"type":"userMessage","id":"u1","clientId":"%%s",' "$client"
      printf '"content":[{"type":"text","text":"%%s"}]}}}\n' "$text"
      if [ "$text" != "hold-turn" ]; then
        printf '{"jsonrpc":"2.0","method":"turn/completed",'
        printf '"params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"completed"}}}\n'
      fi
      ;;
  esac
done
`, logFile, exe, env.ManagedProofEnv, cfg.mode, cfg.fallbackModel, cfg.fallbackEff, dir, dir,
		cfg.catalogModeFile, cfg.catalogModeFile, cfg.catalogModeFile)
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))
	return bin
}

// driverEventSink acknowledges barrier events asynchronously and tracks CapabilitiesChanged and loss events.
type driverEventSink struct {
	mu     sync.Mutex
	caps   []chat.Capabilities
	lossCh chan executionuc.DriverEvent
}

// awaitLoss waits for a ProcessExit or ObservationLost event from the driver.
func (s *driverEventSink) awaitLoss(t *testing.T) executionuc.DriverEvent {
	t.Helper()
	select {
	case ev := <-s.lossCh:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for driver loss event")
		return executionuc.DriverEvent{}
	}
}

// latestCapabilities returns the most recently observed CapabilitiesChanged snapshot.
func (s *driverEventSink) latestCapabilities() (chat.Capabilities, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.caps) == 0 {
		return chat.Capabilities{}, false
	}
	return s.caps[len(s.caps)-1], true
}

// capabilitiesCount returns how many CapabilitiesChanged events have been acknowledged.
func (s *driverEventSink) capabilitiesCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.caps)
}

// startDriverEventSink runs an event pump that acknowledges every barrier event and records capabilities.
func startDriverEventSink(t *testing.T) (chan executionuc.DriverEvent, *driverEventSink) {
	t.Helper()
	events := make(chan executionuc.DriverEvent, 32)
	sink := &driverEventSink{
		mu:     sync.Mutex{},
		caps:   nil,
		lossCh: make(chan executionuc.DriverEvent, 4),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range events {
			if ev.Kind == executionuc.CapabilitiesChanged {
				sink.mu.Lock()
				sink.caps = append(sink.caps, ev.Capabilities)
				sink.mu.Unlock()
			} else if ev.Kind == executionuc.ProcessExit || ev.Kind == executionuc.ObservationLost {
				select {
				case sink.lossCh <- ev:
				default:
				}
			}
			if ev.Ack != nil {
				ev.Ack <- nil
			}
		}
	}()
	t.Cleanup(func() {
		close(events)
		<-done
	})
	return events, sink
}

// readWireRequests parses all JSON-RPC envelopes logged by a fake Codex CLI.
func readWireRequests(t *testing.T, logFile string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(logFile)
	require.NoError(t, err)
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var env map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &env))
		out = append(out, env)
	}
	return out
}

// requestsByMethod extracts params maps for all logged envelopes matching method.
func requestsByMethod(envelopes []map[string]any, method string) []map[string]any {
	var out []map[string]any
	for _, env := range envelopes {
		if env["method"] == method {
			if params, ok := env["params"].(map[string]any); ok {
				out = append(out, params)
			}
		}
	}
	return out
}
