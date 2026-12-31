//go:build integration

package antigravity

import (
	"context"
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedCompactionLifecycle verifies exact usage emission and retirement of a poisoned handle.
func TestManagedCompactionLifecycle(t *testing.T) {
	t.Parallel()
	t.Run("end turn notice", func(t *testing.T) {
		t.Parallel()
		assertPoisonedCompaction(t, `notice '⚠ agent executor error: INVALID_THINKING_SIGNATURE'`,
			"INVALID_THINKING_SIGNATURE")
	})
	t.Run("correlated RPC error", func(t *testing.T) {
		t.Parallel()
		const cause = "Failed to rebuild agent: corrupted trajectory"
		assertPoisonedCompaction(t, `rpc_error -32603 '`+cause+`'; continue`, cause)
	})
}

// assertPoisonedCompaction exercises the same lifecycle for each terminal poison signal.
func assertPoisonedCompaction(t *testing.T, poisonReply, cause string) {
	t.Helper()
	// Arrange a peer that reports the old footprint, rejects compaction, then succeeds before losing continuity.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	compactor, observed := openCompactionPeer(t, ctx, driver.Antigravity, poisonReply)

	// Act by compacting when the peer sends a quota warning and ends the turn.
	err := compactor.Compact(ctx)

	// Assert the filtered warning is a refusal.
	_, refused := errors.AsType[executionuc.RefusalError](err)
	require.True(t, refused, "%v", err)
	require.ErrorContains(t, err, "⚠ Individual quota reached.")

	for _, tc := range []struct {
		diagnostic string
		refusal    bool
	}{
		{diagnostic: "JSON-RPC error -32602: test invalid params", refusal: true},
		{diagnostic: "JSON-RPC error -32603: test internal error", refusal: false},
	} {
		// Act by compacting when a verification notice precedes the correlated RPC error.
		err = compactor.Compact(ctx)

		// Assert the RPC disposition and both parts of the diagnostic survive.
		_, refused = errors.AsType[executionuc.RefusalError](err)
		require.Equal(t, tc.refusal, refused, "%v", err)
		require.ErrorContains(t, err, tc.diagnostic)
		require.ErrorContains(t, err, "Verification URL: https://example.invalid/verify")
	}

	// Act and assert: the same handle can still compact when the peer returns an empty end_turn.
	require.NoError(t, compactor.Compact(ctx))

	// Act by requesting compaction when the peer can no longer rebuild the session.
	err = compactor.Compact(ctx)

	// Assert the poison is not a healthy refusal and the original diagnostic survives.
	_, refused = errors.AsType[executionuc.RefusalError](err)
	require.False(t, refused)
	require.ErrorContains(t, err, cause)

	// Assert the ordered stream reports only pre-compaction usage and one clear, never stale usage or ordinary output.
	var usage []executionuc.DriverEvent
	for {
		select {
		case event := <-observed:
			switch {
			case event.Kind == executionuc.CapabilitiesChanged:
				require.True(t, event.Capabilities.Compact)
			case event.Kind == executionuc.ContextUsageUpdated:
				usage = append(usage, event)
			case event.Kind == executionuc.Output, event.Kind == executionuc.TurnSettled:
				t.Fatalf("compaction emitted an ordinary turn event: %v", event.Kind)
			case event.Kind == executionuc.ObservationLost:
				require.ErrorContains(t, event.Cause, cause)
				require.Len(t, usage, 2)
				require.Equal(t, mo.Some(int64(750)), usage[0].ContextUsage.MustGet().UsedTokens)
				require.True(t, usage[1].ContextUsage.IsNone())

				// Act by retrying on the same handle after observation loss.
				retryErr := compactor.Compact(ctx)

				// Assert retirement rejects reuse; the peer would return success if prompted again.
				require.ErrorIs(t, retryErr, err)
				return
			}
		case <-ctx.Done():
			t.Fatal("compaction did not retire the poisoned handle")
		}
	}
}

// TestGenericRejectsNativeCompaction verifies a bound generic handle refuses a direct compaction call.
func TestGenericRejectsNativeCompaction(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// Arrange the same native peer under the generic profile, which has no compaction hook.
	compactor, _ := openCompactionPeer(t, ctx, driver.Generic, ":")

	// Act by attempting compaction directly on the driver handle.
	err := compactor.Compact(ctx)

	// Assert the generic profile does not route the request to the peer.
	_, refused := errors.AsType[executionuc.RefusalError](err)
	require.True(t, refused, "%v", err)
	require.ErrorIs(t, err, executionuc.ErrStaleHandle)
}

// openCompactionPeer binds a scripted subprocess and collects ordered driver events.
func openCompactionPeer(
	t *testing.T, ctx context.Context, kind driver.ProfileKind, poisonReply string,
) (executionuc.ManagedCompactor, <-chan executionuc.DriverEvent) {
	t.Helper()
	peer := `#!/bin/sh
round=0
reply() { printf '{"jsonrpc":"2.0","id":%s,"result":%s}\n' "$id" "$1"; }
rpc_error() { printf '{"jsonrpc":"2.0","id":%s,"error":{"code":%s,"message":"%s"}}\n' "$id" "$1" "$2"; }
update() { printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"native","update":%s}}\n' "$1"; }
notice() {
  update "$(printf '{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"%s"}}' "$1")"
}
while IFS= read -r line; do
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*) reply '{"protocolVersion":1,"agentCapabilities":{}}' ;;
    *'"method":"session/new"'*)
      update '{"sessionUpdate":"usage_update","size":1000,"used":750}'
      reply '{"sessionId":"native","configOptions":[{"id":"model","category":"model","currentValue":"m1"}]}' ;;
    *'"method":"session/prompt"'*)
      round=$((round + 1))
      update '{"sessionUpdate":"usage_update","size":1000,"used":850}'
      case "$round" in
        1) notice '⚠ Individual quota reached.' ;;
        2|3)
          notice '⚠ Verification Required: VALIDATION_REQUIRED please open https://example.invalid/verify'
          if [ "$round" -eq 2 ]; then
            rpc_error -32602 'test invalid params'
          else
            rpc_error -32603 'test internal error'
          fi
          continue ;;
        5) ` + poisonReply + ` ;;
      esac
      reply '{"stopReason":"end_turn"}' ;;
  esac
done
`
	dir := t.TempDir()
	bin := filepath.Join(dir, "compaction-peer")
	require.NoError(t, testfs.WriteExecutable(bin, []byte(peer)))
	var config []byte
	reg, handler, version := generic.Registration(), generic.HandlerID, ""
	if kind == driver.Antigravity {
		reg, handler, version = Registration(filepath.Join(dir, "logs")), HandlerID, verifiedCLIVersion
		var err error
		config, err = json.Marshal(backendSettings{
			AgentsDir:         filepath.Join(dir, "agents"),
			StartupRetry:      defaultStartupRetry(),
			VerificationRetry: defaultVerificationRetry(),
		})
		require.NoError(t, err)
	}
	snapshot, err := json.Marshal(acp.LaunchSnapshot{
		Profile:         kind,
		Executable:      bin,
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "standing guidance",
		ManagedAgent:    "",
		BackendSettings: config,
		RoleSettings:    nil,
	})
	require.NoError(t, err)
	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		kind: reg,
	}, "test")
	observed := make(chan executionuc.DriverEvent, 16)
	events := make(chan executionuc.DriverEvent)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-events:
				if event.Kind != executionuc.PrepareEffect {
					observed <- event
				}
				if event.Ack != nil {
					event.Ack <- nil
				}
			}
		}
	}()
	h, err := svc.OpenManaged(ctx, executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        handler,
		InstalledVersion: version,
		Snapshot:         snapshot,
		ManagedAgent:     "",
	}, executionuc.ManagedOpen{
		Request: executionuc.LaunchRequest{
			AttemptID:    1,
			ID:           "compaction-test",
			PhysicalCWD:  dir,
			Agent:        "",
			Depth:        0,
			Epoch:        1,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		},
		DaemonURL:      "http://127.0.0.1:1234",
		Proof:          "fixture-proof",
		RetryProof:     nil,
		Guidance:       "active workflow guidance",
		ListedTools:    func(context.Context) ([]string, error) { return []string{"init"}, nil },
		LaunchOverride: mo.None[chat.Selection](),
	}, events)
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Close() })
	compactor, ok := h.(executionuc.ManagedCompactor)
	require.True(t, ok)
	return compactor, observed
}
