//go:build integration

package acp_test

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestWarmPermissionAndInputBarriers checks peer deliveries across accepted turns and a denied warm input.
func TestWarmPermissionAndInputBarriers(t *testing.T) {
	t.Parallel()

	// Arrange a peer that asks permission on every prompt and records each reply before settling.
	dir := t.TempDir()
	capture := filepath.Join(dir, "requests")
	bin := filepath.Join(dir, "permissions")
	const script = `#!/bin/sh
set -eu
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$CAPTURE"
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{}}}\n' "$id" ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"native"}}\n' "$id" ;;
    *'"method":"session/prompt"'*)
      printf '%s%s\n' '{"jsonrpc":"2.0","id":"p","method":"session/request_permission","params":' \
        '{"sessionId":"native","options":[{"optionId":"yes","kind":"allow_once"}]}}'
      IFS= read -r reply
      printf '%s\n' "$reply" >> "$CAPTURE"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id" ;;
  esac
done
`
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))
	snapshot, err := json.Marshal(acp.LaunchSnapshot{
		Profile:         driver.Generic,
		Executable:      bin,
		ExtraArgs:       nil,
		Env:             map[string]string{"CAPTURE": capture},
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)
	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{driver.Generic: generic.Registration()}, "test")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	events := make(chan executionuc.DriverEvent)
	settled := make(chan struct{}, 1)
	grant := make(chan struct{})
	var permissions []int64
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-events:
				var denial error
				if ev.Kind == executionuc.TurnEffect {
					permissions = append(permissions, ev.AttemptID)
					if ev.AttemptID == 104 {
						close(grant)
						continue
					}
					if ev.AttemptID != 71 {
						denial = executionuc.ErrStaleHandle
					}
				}
				if ev.Kind == executionuc.GuidedInputSent && ev.AttemptID == 93 {
					denial = executionuc.ErrStaleHandle
				}
				if ev.Ack != nil {
					ev.Ack <- denial
				}
				if ev.Kind == executionuc.TurnSettled {
					select {
					case settled <- struct{}{}:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()
	h, err := svc.Launch(ctx, executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        generic.HandlerID,
		InstalledVersion: "",
		Snapshot:         snapshot,
		ManagedAgent:     "",
	}, executionuc.LaunchRequest{
		ID:          "warm",
		PhysicalCWD: dir,
		Agent:       "worker",
		Depth:       1,
		Epoch:       5,
		AttemptID:   71,
		BackendID:   "",

		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)
	defer func() { _ = h.Close() }()

	// Act: allow the first grant and refuse the next one under a different attempt on the same handle.
	for _, id := range []int64{71, 82} {
		require.NoError(t, h.Submit(ctx, executionuc.Input{
			Trailing:  nil,
			AttemptID: id,
			Images:    nil,
			Text:      "task",
			Frozen:    "",
			Context:   "",
		}, id != 71))
		select {
		case <-settled:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	// Assert each grant requested authorization under the accepted input, not the native RPC or launch ID.
	require.Equal(t, []int64{71, 82}, permissions)

	// Act: retire the next guided dispatch before it reaches the peer.
	err = h.Submit(ctx, executionuc.Input{
		Trailing:  nil,
		AttemptID: 93,
		Images:    nil,
		Text:      "blocked",
		Frozen:    "",
		Context:   "guide",
	}, true)

	// Assert the peer saw exactly two prompts and only the authorized permission selection.
	require.ErrorIs(t, err, executionuc.ErrStaleHandle)
	data, err := os.ReadFile(capture)
	require.NoError(t, err)
	require.Equal(t, 2, strings.Count(string(data), `"method":"session/prompt"`))
	require.Equal(t, 1, strings.Count(string(data), `"optionId":"yes"`))
	const canceledReply = `"outcome":"` + requests.OutcomeCancelled + `"`
	require.Equal(t, 1, strings.Count(string(data), canceledReply))

	// Act: withhold the next permission ACK until Stop takes over.
	require.NoError(t, h.Submit(ctx, executionuc.Input{
		Trailing:  nil,
		AttemptID: 104,
		Images:    nil,
		Text:      "last",
		Frozen:    "",
		Context:   "",
	}, true))
	select {
	case <-grant:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err = h.Interrupt(ctx)

	// Assert the peer got a cancellation reply, never a selection, while terminal observation stayed live.
	require.NoError(t, err)
	data, err = os.ReadFile(capture)
	require.NoError(t, err)
	require.Equal(t, 3, strings.Count(string(data), `"method":"session/prompt"`))
	require.Equal(t, 1, strings.Count(string(data), `"optionId":"yes"`))
	require.Equal(t, 2, strings.Count(string(data), canceledReply))
}
