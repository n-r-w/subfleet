//go:build integration

package acp_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/antigravity"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedLaunchOverrideAndSelectionMismatch verifies fresh LaunchOverride native application, graceful fallback
// on stale model or dependent thinking tiers, Antigravity empty-catalog retry preservation, saved-resume isolation,
// and SelectSettings SelectionMismatchError vs transport/RPC error classification.
func TestManagedLaunchOverrideAndSelectionMismatch(t *testing.T) {
	t.Parallel()

	// Arrange a fake Antigravity ACP CLI whose session/new and set_config_option behavior is driven by env.
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy-override-peer")
	const script = `#!/bin/sh
set -eu
if [ "${1:-}" = "--version" ]; then
  echo "antigravity CLI version: 1.6.6"
  exit 0
fi
if [ "${1:-}" = "models" ]; then
  echo "Fetching available models..."
  printf 'm1-low\tM1 (Low)\n'
  printf 'm1-high\tM1 (High)\n'
  printf 'm2-low\tM2 (Low)\n'
  printf 'm2-medium\tM2 (Medium)\n'
  exit 0
fi
state_file="${ATTEMPT_FILE:-}"
attempt=1
if [ -n "$state_file" ]; then
  if [ -f "$state_file" ]; then
    attempt=$(($(cat "$state_file") + 1))
  fi
  printf '%s' "$attempt" > "$state_file"
fi
cur_model="m1"
cur_think="low"
model_options() {
  models='[{"value":"m1","name":"M1"},{"value":"m2","name":"M2"}]'
  if [ "$cur_model" = "m2" ]; then
    tiers='[{"value":"low","name":"Low"},{"value":"medium","name":"Medium"}]'
  else
    tiers='[{"value":"low","name":"Low"},{"value":"high","name":"High"}]'
  fi
  printf '[{"id":"model","category":"model","type":"select","currentValue":"%s","options":%s},' \
    "$cur_model" "$models"
  printf '{"id":"thinking_level","category":"thought_level","type":"select","currentValue":"%s","options":%s}]' \
    "$cur_think" "$tiers"
}
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      caps='{"loadSession":true,"sessionCapabilities":{"resume":{}}}'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":%s}}\n' "$id" "$caps"
      ;;
    *'"method":"session/new"'*)
      if [ "${EMPTY_FIRST:-0}" = "1" ] && [ "$attempt" -eq 1 ]; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"empty-1","configOptions":[]}}\n' "$id"
      else
        opts=$(model_options)
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sess-%s","configOptions":%s}}\n' \
          "$id" "$attempt" "$opts"
      fi
      ;;
    *'"method":"session/resume"'*)
      opts=$(model_options)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"saved-sess-1","configOptions":%s}}\n' "$id" "$opts"
      ;;
    *'"method":"session/set_config_option"'*)
      if [ "${FAIL_SET_RPC:-0}" = "1" ]; then
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"backend rpc failure"}}\n' "$id"
        continue
      fi
      if printf '%s' "$line" | grep -q '"configId":"model"'; then
        if [ "${REJECT_READBACK:-0}" != "1" ]; then
          if printf '%s' "$line" | grep -q '"value":"m2"'; then
            cur_model="m2"
            cur_think="low"
          elif printf '%s' "$line" | grep -q '"value":"m1"'; then
            cur_model="m1"
            cur_think="low"
          fi
        fi
      elif printf '%s' "$line" | grep -q '"configId":"thinking_level"'; then
        if [ "${REJECT_READBACK:-0}" != "1" ]; then
          val=$(printf '%s' "$line" | sed -n 's/.*"value":"\([^"]*\)".*/\1/p')
          cur_think="$val"
        fi
      fi
      printf '{"jsonrpc":"2.0","id":%s,"result":{"configOptions":%s}}\n' "$id" "$(model_options)"
      ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: antigravity.Registration(filepath.Join(dir, "acp-logs")),
	}, "test")
	backendSettings, err := json.Marshal(map[string]any{
		"startup_retry": map[string]any{
			"max_attempts":          3,
			"initial_delay_seconds": 0.01,
			"multiplier":            1,
			"timeout_seconds":       5,
		},
	})
	require.NoError(t, err)

	prepare := func(
		t *testing.T, staticModel, staticThinking string, extraEnv map[string]string,
	) executionuc.PreparedLaunch {
		t.Helper()
		prepared, prepErr := svc.PrepareManaged(t.Context(), executionuc.ManagedSettings{
			Choice: policy.ManagedOrchestrator{
				Backend:        "agy",
				Model:          staticModel,
				Thinking:       staticThinking,
				Instructions:   "",
				Tools:          mo.None[[]string](),
				ExcludeTools:   mo.None[[]string](),
				MaxWaitSeconds: mo.None[int](),
			},
			Backend: policy.Backend{
				Driver:    driver.ACP,
				Profile:   driver.Antigravity,
				Bin:       bin,
				ExtraArgs: nil,
				Env:       extraEnv,
				Settings:  backendSettings,
			},
			ServerSettings: nil,
			IdleTTLSeconds: 0,
			ManagedAgent:   "",
			LaunchOverride: mo.None[chat.Selection](),
		}, dir)
		require.NoError(t, prepErr)
		return prepared
	}

	collectEvents := func(events chan executionuc.DriverEvent) (<-chan []executionuc.DriverEvent, func()) {
		done := make(chan []executionuc.DriverEvent, 1)
		go func() {
			var collected []executionuc.DriverEvent
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				collected = append(collected, ev)
			}
			done <- collected
		}()
		return done, func() { close(events) }
	}

	lastCaps := func(collected []executionuc.DriverEvent) (chat.Capabilities, bool) {
		var caps chat.Capabilities
		var found bool
		for _, ev := range collected {
			if ev.Kind == executionuc.CapabilitiesChanged {
				caps = ev.Capabilities
				found = true
			}
		}
		return caps, found
	}

	hasBound := func(collected []executionuc.DriverEvent) bool {
		for _, ev := range collected {
			if ev.Kind == executionuc.BackendSessionBound {
				return true
			}
		}
		return false
	}

	openFreshAndClose := func(
		t *testing.T, id string, prepared executionuc.PreparedLaunch, override mo.Option[chat.Selection],
	) []executionuc.DriverEvent {
		t.Helper()
		events := make(chan executionuc.DriverEvent, 32)
		done, stop := collectEvents(events)
		h, openErr := svc.OpenManaged(t.Context(), prepared, executionuc.ManagedOpen{
			DaemonURL: "http://127.0.0.1:7337",
			Request: executionuc.LaunchRequest{
				ID:           id,
				SessionUsage: mo.None[execution.SessionUsage](),
				PhysicalCWD:  dir,
				Agent:        "",
				Depth:        0,
				Epoch:        1,
				AttemptID:    1,
				BackendID:    "",
				Observation:  "",
			},
			Proof:          "proof-1",
			RetryProof:     nil,
			ListedTools:    func(context.Context) ([]string, error) { return []string{"init"}, nil },
			Guidance:       "guidance",
			LaunchOverride: override,
		}, events)
		require.NoError(t, openErr)
		require.NoError(t, h.Close())
		stop()
		return <-done
	}

	t.Run("fresh LaunchOverride applies natively", func(t *testing.T) {
		t.Parallel()
		// Arrange a prepared launch with static default m1/low and explicit override m2/medium.
		prepared := prepare(t, "m1", "low", nil)

		// Act by opening a fresh managed session with LaunchOverride m2/medium.
		collected := openFreshAndClose(
			t, "override-native", prepared, mo.Some(chat.Selection{
				Model:    "m2",
				Thinking: "medium",
			}),
		)

		// Assert m2/medium was confirmed and both CapabilitiesChanged and BackendSessionBound emitted.
		caps, ok := lastCaps(collected)
		require.True(t, ok)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "m2",
			Thinking: "medium",
		}), caps.Effective)
		require.True(t, hasBound(collected))
	})

	t.Run("stale LaunchOverride model falls back gracefully", func(t *testing.T) {
		t.Parallel()
		// Arrange a prepared launch and an override naming a model removed from live ConfigOptions.
		prepared := prepare(t, "m1", "low", nil)

		// Act by opening a fresh managed session with a stale model override.
		collected := openFreshAndClose(
			t, "override-stale-model", prepared, mo.Some(chat.Selection{
				Model:    "removed-model",
				Thinking: "high",
			}),
		)

		// Assert the healthy session stayed on m1/low, refreshed thinking tiers, and emitted capabilities + bound.
		caps, ok := lastCaps(collected)
		require.True(t, ok)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "m1",
			Thinking: "low",
		}), caps.Effective)
		require.Equal(t, []chat.Model{
			{Name: "m1", Thinking: []string{"low", "high"}, ModelOnly: true},
			{Name: "m2", Thinking: []string{"low", "medium"}, ModelOnly: true},
		}, caps.Models)
		require.True(t, hasBound(collected))
	})

	t.Run("stale LaunchOverride dependent thinking falls back gracefully", func(t *testing.T) {
		t.Parallel()
		// Arrange an override whose model m2 exists, while thinking tier "high" is absent on m2.
		prepared := prepare(t, "m1", "low", nil)

		// Act by opening a fresh managed session with m2/high.
		collected := openFreshAndClose(
			t, "override-stale-tier", prepared, mo.Some(chat.Selection{
				Model:    "m2",
				Thinking: "high",
			}),
		)

		// Assert session opened cleanly on m2/low with live capabilities published.
		caps, ok := lastCaps(collected)
		require.True(t, ok)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "m2",
			Thinking: "low",
		}), caps.Effective)
		require.True(t, hasBound(collected))
	})

	t.Run("Antigravity empty-catalog retry rotates proof before applying LaunchOverride", func(t *testing.T) {
		t.Parallel()
		// Arrange a peer returning empty ConfigOptions on attempt 1 and full options on attempt 2.
		attemptFile := filepath.Join(dir, "empty-retry-attempt.txt")
		prepared := prepare(t, "m1", "low", map[string]string{
			"EMPTY_FIRST":  "1",
			"ATTEMPT_FILE": attemptFile,
		})
		events := make(chan executionuc.DriverEvent, 32)
		done, stop := collectEvents(events)
		rotations := 0

		// Act by opening with LaunchOverride m2/medium across an initial empty-catalog startup.
		h, openErr := svc.OpenManaged(t.Context(), prepared, executionuc.ManagedOpen{
			DaemonURL: "http://127.0.0.1:7337",
			Request: executionuc.LaunchRequest{
				ID:           "override-empty-retry",
				SessionUsage: mo.None[execution.SessionUsage](),
				PhysicalCWD:  dir,
				Agent:        "",
				Depth:        0,
				Epoch:        1,
				AttemptID:    1,
				BackendID:    "",
				Observation:  "",
			},
			Proof: "proof-1",
			RetryProof: func() (string, bool) {
				rotations++
				return "proof-2", true
			},
			ListedTools: func(context.Context) ([]string, error) { return []string{"init"}, nil },
			Guidance:    "guidance",
			LaunchOverride: mo.Some(chat.Selection{
				Model:    "m2",
				Thinking: "medium",
			}),
		}, events)
		require.NoError(t, openErr)
		require.NoError(t, h.Close())
		stop()
		collected := <-done

		// Assert startup retried once with proof rotation and applied m2/medium on attempt 2.
		require.Equal(t, 1, rotations)
		rawAttempts, readErr := os.ReadFile(attemptFile)
		require.NoError(t, readErr)
		require.Equal(t, "2", strings.TrimSpace(string(rawAttempts)))
		caps, ok := lastCaps(collected)
		require.True(t, ok)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "m2",
			Thinking: "medium",
		}), caps.Effective)
	})

	t.Run("LaunchOverride does not swallow RPC errors", func(t *testing.T) {
		t.Parallel()
		// Arrange a peer whose session/set_config_option returns an RPC error.
		prepared := prepare(t, "m1", "low", map[string]string{"FAIL_SET_RPC": "1"})
		events := make(chan executionuc.DriverEvent, 32)
		_, stop := collectEvents(events)
		defer stop()

		// Act by opening with a valid LaunchOverride that triggers session/set_config_option RPC failure.
		_, openErr := svc.OpenManaged(t.Context(), prepared, executionuc.ManagedOpen{
			DaemonURL: "http://127.0.0.1:7337",
			Request: executionuc.LaunchRequest{
				ID:           "override-rpc-err",
				SessionUsage: mo.None[execution.SessionUsage](),
				PhysicalCWD:  dir,
				Agent:        "",
				Depth:        0,
				Epoch:        1,
				AttemptID:    1,
				BackendID:    "",
				Observation:  "",
			},
			Proof:       "proof-1",
			RetryProof:  nil,
			ListedTools: func(context.Context) ([]string, error) { return []string{"init"}, nil },
			Guidance:    "guidance",
			LaunchOverride: mo.Some(chat.Selection{
				Model:    "m2",
				Thinking: "medium",
			}),
		}, events)

		// Assert RPC error fails open rather than being treated as a selection mismatch.
		require.ErrorContains(t, openErr, "backend rpc failure")
	})

	t.Run("saved resume never replays LaunchOverride", func(t *testing.T) {
		t.Parallel()
		// Arrange a prepared launch with static default m1/high and a LaunchOverride m2/medium.
		prepared := prepare(t, "m1", "high", nil)
		events := make(chan executionuc.DriverEvent, 32)
		done, stop := collectEvents(events)

		// Act by resuming a saved session (BackendID != "") with LaunchOverride populated.
		h, openErr := svc.OpenManaged(t.Context(), prepared, executionuc.ManagedOpen{
			DaemonURL: "http://127.0.0.1:7337",
			Request: executionuc.LaunchRequest{
				ID:           "resume-no-override",
				SessionUsage: mo.None[execution.SessionUsage](),
				PhysicalCWD:  dir,
				Agent:        "",
				Depth:        0,
				Epoch:        2,
				AttemptID:    2,
				BackendID:    "saved-sess-1",
				Observation:  "",
			},
			Proof:       "proof-1",
			RetryProof:  nil,
			ListedTools: func(context.Context) ([]string, error) { return []string{"init"}, nil },
			Guidance:    "guidance",
			LaunchOverride: mo.Some(chat.Selection{
				Model:    "m2",
				Thinking: "medium",
			}),
		}, events)
		require.NoError(t, openErr)
		require.NoError(t, h.Close())
		stop()
		collected := <-done

		// Assert static snapshot settings (m1/high) were applied rather than LaunchOverride (m2/medium).
		caps, ok := lastCaps(collected)
		require.True(t, ok)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "m1",
			Thinking: "high",
		}), caps.Effective)
	})

	t.Run("SelectSettings classifies mismatch vs RPC error", func(t *testing.T) {
		t.Parallel()
		// Arrange a live managed handle opened on m1/low.
		prepared := prepare(t, "m1", "low", nil)
		events := make(chan executionuc.DriverEvent, 64)
		done, stop := collectEvents(events)
		h, openErr := svc.OpenManaged(t.Context(), prepared, executionuc.ManagedOpen{
			DaemonURL: "http://127.0.0.1:7337",
			Request: executionuc.LaunchRequest{
				ID:           "select-mismatch",
				SessionUsage: mo.None[execution.SessionUsage](),
				PhysicalCWD:  dir,
				Agent:        "",
				Depth:        0,
				Epoch:        1,
				AttemptID:    1,
				BackendID:    "",
				Observation:  "",
			},
			Proof:          "proof-1",
			RetryProof:     nil,
			ListedTools:    func(context.Context) ([]string, error) { return []string{"init"}, nil },
			Guidance:       "guidance",
			LaunchOverride: mo.None[chat.Selection](),
		}, events)
		require.NoError(t, openErr)
		selector, ok := h.(executionuc.ManagedSelector)
		require.True(t, ok)

		// Act 1: selecting an unadvertised model returns SelectionMismatchError.
		selErr := selector.SelectSettings(t.Context(), chat.Selection{
			Model:    "unknown-model",
			Thinking: "",
		})
		_, isMismatch := errors.AsType[executionuc.SelectionMismatchError](selErr)
		require.True(t, isMismatch, "expected SelectionMismatchError, got %v", selErr)

		// Act 2: switching to m2 with unadvertised dependent thinking "high" returns SelectionMismatchError.
		selErr = selector.SelectSettings(t.Context(), chat.Selection{
			Model:    "m2",
			Thinking: "high",
		})
		_, isMismatch = errors.AsType[executionuc.SelectionMismatchError](selErr)
		require.True(t, isMismatch, "expected SelectionMismatchError, got %v", selErr)

		require.NoError(t, h.Close())
		stop()
		collected := <-done

		// Assert latest CapabilitiesChanged reflects m2's live options after the dependent-tier mismatch.
		caps, hasCaps := lastCaps(collected)
		require.True(t, hasCaps)
		require.Equal(t, mo.Some(chat.Selection{
			Model:    "m2",
			Thinking: "low",
		}), caps.Effective)

		// Arrange a second handle whose peer rejects model readback in returned ConfigOptions.
		rejectPrepared := prepare(t, "m1", "low", map[string]string{"REJECT_READBACK": "1"})
		rejectEvents := make(chan executionuc.DriverEvent, 32)
		rejectDone, stopReject := collectEvents(rejectEvents)
		hReject, openErr := svc.OpenManaged(t.Context(), rejectPrepared, executionuc.ManagedOpen{
			DaemonURL: "http://127.0.0.1:7337",
			Request: executionuc.LaunchRequest{
				ID:           "select-readback-reject",
				SessionUsage: mo.None[execution.SessionUsage](),
				PhysicalCWD:  dir,
				Agent:        "",
				Depth:        0,
				Epoch:        1,
				AttemptID:    1,
				BackendID:    "",
				Observation:  "",
			},
			Proof:          "proof-1",
			RetryProof:     nil,
			ListedTools:    func(context.Context) ([]string, error) { return []string{"init"}, nil },
			Guidance:       "guidance",
			LaunchOverride: mo.None[chat.Selection](),
		}, rejectEvents)
		require.NoError(t, openErr)
		rejectSelector, ok := hReject.(executionuc.ManagedSelector)
		require.True(t, ok)

		// Act 3: readback mismatch returns SelectionMismatchError and republishes capabilities.
		selErr = rejectSelector.SelectSettings(t.Context(), chat.Selection{
			Model:    "m2",
			Thinking: "",
		})
		_, isMismatch = errors.AsType[executionuc.SelectionMismatchError](selErr)
		require.True(t, isMismatch, "expected SelectionMismatchError on readback rejection, got %v", selErr)
		require.NoError(t, hReject.Close())
		stopReject()
		<-rejectDone

		// Arrange a third handle whose peer fails session/set_config_option with a JSON-RPC error.
		rpcPrepared := prepare(t, "m1", "low", map[string]string{"FAIL_SET_RPC": "1"})
		rpcEvents := make(chan executionuc.DriverEvent, 32)
		rpcDone, stopRPC := collectEvents(rpcEvents)
		hRPC, openErr := svc.OpenManaged(t.Context(), rpcPrepared, executionuc.ManagedOpen{
			DaemonURL: "http://127.0.0.1:7337",
			Request: executionuc.LaunchRequest{
				ID:           "select-rpc-err",
				SessionUsage: mo.None[execution.SessionUsage](),
				PhysicalCWD:  dir,
				Agent:        "",
				Depth:        0,
				Epoch:        1,
				AttemptID:    1,
				BackendID:    "",
				Observation:  "",
			},
			Proof:          "proof-1",
			RetryProof:     nil,
			ListedTools:    func(context.Context) ([]string, error) { return []string{"init"}, nil },
			Guidance:       "guidance",
			LaunchOverride: mo.None[chat.Selection](),
		}, rpcEvents)
		require.NoError(t, openErr)
		rpcSelector, ok := hRPC.(executionuc.ManagedSelector)
		require.True(t, ok)

		// Act 4: JSON-RPC failure during SelectSettings returns an ordinary error, NOT SelectionMismatchError.
		selErr = rpcSelector.SelectSettings(t.Context(), chat.Selection{
			Model:    "m2",
			Thinking: "",
		})
		require.ErrorContains(t, selErr, "backend rpc failure")
		_, isMismatch = errors.AsType[executionuc.SelectionMismatchError](selErr)
		require.False(t, isMismatch, "RPC error must not be classified as SelectionMismatchError")
		require.NoError(t, hRPC.Close())
		stopRPC()
		<-rpcDone
	})
}
