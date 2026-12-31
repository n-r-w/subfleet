//go:build integration

package codex

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// TestPassiveRateLimitsPushOnDelegatedAndManagedHandles verifies push delivery and malformed tolerance on both modes.
func TestPassiveRateLimitsPushOnDelegatedAndManagedHandles(t *testing.T) {
	t.Parallel()

	// Arrange a fake codex app-server supporting delegated and managed turns with valid, malformed, and empty pushes.
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	codexHome := filepath.Join(dir, "custom-home")
	const daemonURL = "http://127.0.0.1:43210"
	const proof = "managed-proof-token"

	bridgeCmd, bridgeArgs, err := proc.ManagedBridge(daemonURL)
	require.NoError(t, err)
	bridgeReg := launch.Registration{
		Command:     bridgeCmd,
		Args:        bridgeArgs,
		EnvVars:     []string{env.ManagedProofEnv},
		Environment: "local",
		Enabled:     true,
		Required:    true,
		Approval:    launch.Approve,
		Timeout:     launch.ManagedBridgeTimeout.Seconds(),
	}
	regJSON, err := json.Marshal(bridgeReg)
	require.NoError(t, err)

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
    *'"method":"config/read"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"config":{"mcp_servers":{"subfleet":%s}}}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"thread":{"id":"thread-1","cwd":%q,' "$id"
      printf '"ephemeral":false,"status":{"type":"idle"},"turns":[]},"cwd":%q,'
      printf '"approvalPolicy":"never","sandbox":{"type":"dangerFullAccess"},'
      printf '"model":"gpt-5","reasoningEffort":""}}\n'
      ;;
    *'"method":"mcpServerStatus/list"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"data":[{"name":"subfleet",' "$id"
      printf '"runtimeStatus":"connected","httpOrigin":"","serverInfo":{"name":"subfleet"},'
      printf '"tools":{"subagent_start":{}}}]}}\n'
      ;;
    *'"method":"model/list"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"data":[{"model":"gpt-5","hidden":false,' "$id"
      printf '"inputModalities":["text"],"supportedReasoningEfforts":[]}],"nextCursor":""}}\n'
      ;;
    *'"method":"turn/start"'*)
      client=$(printf '%%s' "$line" | sed -n 's/.*"clientUserMessageId":"\([^"]*\)".*/\1/p')
      printf '{"jsonrpc":"2.0","method":"account/rateLimits/updated",'
      printf '"params":{"rateLimits":{"primary":{"windowDurationMins":300}}}}\n'
      printf '{"jsonrpc":"2.0","method":"account/rateLimits/updated",'
      printf '"params":{"rateLimits":{"planType":"unknown"}}}\n'
      printf '{"jsonrpc":"2.0","method":"account/rateLimits/updated",'
      printf '"params":{"rateLimits":{"limitId":"codex","primary":'
      printf '{"usedPercent":40,"windowDurationMins":300,"resetsAt":1780320000},"planType":"plus"}}}\n'
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"turn":{"id":"turn-1"}}}\n' "$id"
      if [ -n "$client" ]; then
        printf '{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thread-1",'
        printf '"turnId":"turn-1","item":{"type":"userMessage","id":"u-1","clientId":"%%s",' "$client"
        printf '"content":[{"type":"text","text":"hello"}]}}}\n'
      fi
      printf '{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thread-1",'
      printf '"turn":{"id":"turn-1","status":"completed"}}}\n'
      ;;
    *'"method":"account/read"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"account":{"type":"chatgpt"}}}\n' "$id"
      ;;
    *'"method":"account/rateLimits/read"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"rateLimits":{"limitId":"codex",' "$id"
      printf '"primary":{"usedPercent":25,"windowDurationMins":300},"planType":"plus"}}}\n'
      ;;
  esac
done
`, string(regJSON), dir, dir)
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	backend := config.Backend{
		Driver:    driver.CodexAppServer,
		Profile:   "",
		Bin:       bin,
		ExtraArgs: nil,
		Env:       nil,
		Settings:  []byte(fmt.Sprintf(`{"codex_home":%q}`, codexHome)),
	}

	assertPassivePush := func(
		t *testing.T,
		wantSubID string,
		pushes <-chan quotauc.PushObservation,
		open func(events chan<- executionuc.DriverEvent) (executionuc.AgentHandle, error),
	) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		events := make(chan executionuc.DriverEvent)
		turnDone := make(chan struct{})
		go func() {
			for {
				select {
				case ev := <-events:
					if ev.Kind == executionuc.TurnSettled {
						close(turnDone)
					}
					ev.Ack <- nil
				case <-ctx.Done():
					return
				}
			}
		}()

		h, startErr := open(events)
		require.NoError(t, startErr)
		t.Cleanup(func() { _ = h.Close() })

		require.NoError(t, h.Submit(ctx, executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 1,
			Text:      "hello",
			Context:   "",
		}, false))

		select {
		case <-turnDone:
		case <-ctx.Done():
			t.Fatal("turn did not settle")
		}

		// Assert the valid push observation arrived with the frozen SubscriptionID and normalized window.
		select {
		case obs := <-pushes:
			require.Equal(t, wantSubID, obs.SubscriptionID)
			require.Equal(t, mo.Some("Plus"), obs.Plan)
			group, hasGroup := obs.Group.Get()
			require.True(t, hasGroup)
			require.Equal(t, "codex", group.ID)
			require.Len(t, group.Windows, 1)
			require.Equal(t, "5h", group.Windows[0].Key)
			require.Equal(t, 60, group.Windows[0].RemainingPercent)
		case <-ctx.Done():
			t.Fatal("expected passive rate-limit push observation")
		}
	}

	t.Run("delegated handle", func(t *testing.T) {
		t.Parallel()
		// Arrange a dedicated service with push callback and delegated launch binding.
		svc := New("dev-test")
		pushes := make(chan quotauc.PushObservation, 4)
		svc.SubscribeQuotaPush(func(obs quotauc.PushObservation) { pushes <- obs })
		wantDesc, ok := svc.ResolveSubscription(backend)
		require.True(t, ok)

		prepared, prepErr := svc.PrepareLaunch(t.Context(), executionuc.LaunchSettings{
			Initiator:      "",
			Agent:          "worker",
			Depth:          1,
			IdleTTLSeconds: 0,
			Backend:        backend,
			ServerSettings: nil,
			ManagedAgent:   "",
			Role: config.Agent{
				MemoryScope:      memory.ScopeNone,
				Permissions:      config.Permissions{},
				InitialWorkflow:  mo.None[string](),
				Backend:          "",
				Description:      "",
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				MaxWaitSeconds:   mo.None[int](),
				Settings:         []byte(`{"mode":"workspace-write"}`),
			},
		}, dir)
		require.NoError(t, prepErr)

		// Act and assert delegated handle delivers push and ignores malformed notifications.
		assertPassivePush(t, wantDesc.SubscriptionID, pushes, func(
			events chan<- executionuc.DriverEvent,
		) (executionuc.AgentHandle, error) {
			return svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
				ID:           "session-delegated",
				Agent:        "worker",
				PhysicalCWD:  dir,
				Depth:        1,
				Epoch:        1,
				AttemptID:    1,
				BackendID:    "",
				Observation:  "",
				SessionUsage: mo.None[execution.SessionUsage](),
			}, events)
		})
	})

	t.Run("managed handle", func(t *testing.T) {
		t.Parallel()
		// Arrange a dedicated service with push callback and managed launch binding.
		svc := New("dev-test")
		pushes := make(chan quotauc.PushObservation, 4)
		svc.SubscribeQuotaPush(func(obs quotauc.PushObservation) { pushes <- obs })
		wantDesc, ok := svc.ResolveSubscription(backend)
		require.True(t, ok)

		prepared, prepErr := svc.PrepareManaged(t.Context(), executionuc.ManagedSettings{
			Backend:        backend,
			ServerSettings: nil,
			IdleTTLSeconds: 0,
			ManagedAgent:   "",
			LaunchOverride: mo.None[chat.Selection](),
			Choice: config.ManagedOrchestrator{
				Backend:        "",
				Model:          "",
				Thinking:       "",
				Instructions:   "",
				Tools:          mo.None[[]string](),
				ExcludeTools:   mo.None[[]string](),
				MaxWaitSeconds: mo.None[int](),
			},
		}, dir)
		require.NoError(t, prepErr)

		// Act and assert managed handle delivers push and ignores malformed notifications.
		assertPassivePush(t, wantDesc.SubscriptionID, pushes, func(
			events chan<- executionuc.DriverEvent,
		) (executionuc.AgentHandle, error) {
			return svc.OpenManaged(t.Context(), prepared, executionuc.ManagedOpen{
				Request: executionuc.LaunchRequest{
					ID:           "session-managed",
					Agent:        "",
					PhysicalCWD:  dir,
					Depth:        0,
					Epoch:        2,
					AttemptID:    2,
					BackendID:    "",
					Observation:  "",
					SessionUsage: mo.None[execution.SessionUsage](),
				},
				DaemonURL:  daemonURL,
				Proof:      proof,
				RetryProof: nil,
				Guidance:   "managed guidance",
				ListedTools: func(context.Context) ([]string, error) {
					return []string{"subagent_start"}, nil
				},
				LaunchOverride: mo.None[chat.Selection](),
			}, events)
		})
	})

	t.Run("probe quota", func(t *testing.T) {
		t.Parallel()
		// Arrange a fresh Codex service and bounded probe context.
		svc := New("dev-test")
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()

		// Act by probing quota through Service.ProbeQuota.
		res, probeErr := svc.ProbeQuota(ctx, backend)

		// Assert the snapshot matches the fake codex app-server response.
		require.NoError(t, probeErr)
		require.False(t, res.Unavailable)
		snap, hasSnap := res.Snapshot.Get()
		require.True(t, hasSnap)
		require.Equal(t, mo.Some("Plus"), snap.Plan)
		require.Len(t, snap.Groups, 1)
		require.Equal(t, 75, snap.Groups[0].Windows[0].RemainingPercent)
	})

	t.Run("relative home declines passive push", func(t *testing.T) {
		t.Parallel()
		// Arrange a backend with a relative CODEX_HOME override and no codex_home setting.
		svc := New("dev-test")
		pushes := make(chan quotauc.PushObservation, 4)
		svc.SubscribeQuotaPush(func(obs quotauc.PushObservation) { pushes <- obs })
		relBackend := config.Backend{
			Driver:    driver.CodexAppServer,
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       map[string]string{launch.HomeEnv: "relative-codex"},
			Settings:  []byte(`{"codex_home":""}`),
		}
		desc, ok := svc.ResolveSubscription(relBackend)
		require.True(t, ok)
		require.NotEmpty(t, desc.SubscriptionID)

		prepared, prepErr := svc.PrepareLaunch(t.Context(), executionuc.LaunchSettings{
			Initiator:      "",
			Agent:          "worker",
			Depth:          1,
			IdleTTLSeconds: 0,
			Backend:        relBackend,
			ServerSettings: nil,
			ManagedAgent:   "",
			Role: config.Agent{
				MemoryScope:      memory.ScopeNone,
				Permissions:      config.Permissions{},
				InitialWorkflow:  mo.None[string](),
				Backend:          "",
				Description:      "",
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				MaxWaitSeconds:   mo.None[int](),
				Settings:         []byte(`{"mode":"workspace-write"}`),
			},
		}, dir)
		require.NoError(t, prepErr)

		// Act: run a full turn that emits a valid account/rateLimits/updated notification and also probe pull-side.
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		events := make(chan executionuc.DriverEvent)
		turnDone := make(chan struct{})
		go func() {
			for {
				select {
				case ev := <-events:
					if ev.Kind == executionuc.TurnSettled {
						close(turnDone)
					}
					ev.Ack <- nil
				case <-ctx.Done():
					return
				}
			}
		}()

		h, startErr := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
			ID:           "session-relative-home",
			Agent:        "worker",
			PhysicalCWD:  dir,
			Depth:        1,
			Epoch:        3,
			AttemptID:    3,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		}, events)
		require.NoError(t, startErr)
		require.NoError(t, h.Submit(ctx, executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 3,
			Text:      "hello",
			Context:   "",
		}, false))

		select {
		case <-turnDone:
		case <-ctx.Done():
			t.Fatal("turn did not settle")
		}
		require.NoError(t, h.Close())

		// Assert zero passive push observations were emitted while pull still returns the configuration error.
		require.Empty(t, pushes)
		_, probeErr := svc.ProbeQuota(ctx, relBackend)
		require.Error(t, probeErr)
		require.ErrorContains(t, probeErr, "CODEX_HOME")
	})
}
