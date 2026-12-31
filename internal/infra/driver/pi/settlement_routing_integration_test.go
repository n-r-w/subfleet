//go:build integration

package pi

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/submission"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestTwoRouteSettlementIsolation verifies overriding newSettlement selects isolated per-handle callbacks.
func TestTwoRouteSettlementIsolation(t *testing.T) {
	t.Parallel()
	// Arrange a fake Pi RPC script and a second route overriding only newSettlement.
	dir := t.TempDir()
	bin := filepath.Join(dir, "pi-settle-cli")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"--version\" ]; then echo 2.0.0; exit 0; fi\n" +
		"while IFS= read -r line; do\n" +
		"  id=$(printf '%s' \"$line\" | sed -n 's/.*\"id\":\"\\([^\"]*\\)\".*/\\1/p')\n" +
		"  case \"$line\" in *'\"type\":\"prompt\"'*) " +
		"printf '{\"type\":\"response\",\"id\":\"%s\",\"command\":\"prompt\",\"success\":true}\\n' \"$id\"; " +
		"printf '{\"type\":\"message_end\",\"message\":{\"role\":\"assistant\"," +
		"\"content\":[{\"type\":\"text\",\"text\":\"raw\"}],\"stopReason\":\"stop\"}}\\n'; " +
		"printf '{\"type\":\"agent_settled\"}\\n' ;; esac\n" +
		"done\n"
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	var factories atomic.Int32
	v2Ops := defaultOperations()
	v2Ops.newSettlement = func() submission.SettlementCallbacks {
		inst := factories.Add(1)
		var resets, obs int
		return submission.SettlementCallbacks{
			Reset:       func() { resets++ },
			AdvanceTurn: func() { resets++ },
			Observe: func(framing.Envelope, bool) ([]execution.Progress, int64) {
				obs++
				return []execution.Progress{{
					NestedTools: nil,
					Background:  false,
					Kind:        execution.Text, Text: fmt.Sprintf("h%d-r%d-o%d", inst, resets, obs),
					Tool: "", ToolID: "", Subject: "", Args: nil, Failed: false, ToolServer: "", ToolOutput: "",
				}}, 0
			},
			Settle: func(*bool) submission.SettlementResult {
				return submission.SettlementResult{
					Settlement: execution.Settlement{
						Response:     fmt.Sprintf("settled-%d-%d-%d", inst, resets, obs),
						Failure:      nil,
						Stopped:      false,
						NonResumable: false,
					},
					Aborted:    false,
					HasFailure: false,
				}
			},
		}
	}
	table, err := compat.NewCompatibility("", nil, []compat.Route[operations]{
		{Since: "1.7.0", HandlerID: "v1-rpc", Verified: []string{"1.7.0"}, Operations: defaultOperations()},
		{Since: "2.0.0", HandlerID: "v2-settle", Verified: []string{"2.0.0"}, Operations: v2Ops},
	})
	require.NoError(t, err)
	svc := newWithCompatibility(table)

	settings := executionuc.LaunchSettings{
		Initiator: "default",
		Agent:     "worker",
		Depth:     0,
		Backend: config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  []byte(`{}`),
		},
		Role: config.Agent{
			MemoryScope:      memory.ScopeNone,
			MaxWaitSeconds:   mo.None[int](),
			Permissions:      config.Permissions{},
			InitialWorkflow:  mo.None[string](),
			Backend:          "",
			Description:      "",
			Model:            "",
			Thinking:         "",
			Tools:            nil,
			ExcludeTools:     nil,
			Tags:             nil,
			IdleTTLSeconds:   0,
			Instructions:     "",
			InstructionsFile: "",
			Settings:         []byte(`{}`),
		},
		IdleTTLSeconds: 0,
		ServerSettings: nil,
		ManagedAgent:   "",
	}
	prepared, err := svc.PrepareLaunch(t.Context(), settings, dir)
	require.NoError(t, err)
	require.Equal(t, "v2-settle", prepared.HandlerID)

	// Act by launching two separate handles and submitting one prompt to each.
	runOne := func(id string) ([]string, string) {
		events := make(chan executionuc.DriverEvent, 8)
		var mu sync.Mutex
		var texts []string
		var attempts []int64
		var settled string
		var done atomic.Bool
		drainCtx, stopDrain := context.WithCancel(t.Context())
		defer stopDrain()
		go func() {
			for {
				select {
				case <-drainCtx.Done():
					return
				case ev := <-events:
					mu.Lock()
					if ev.Ack != nil {
						attempts = append(attempts, ev.AttemptID)
					}
					if ev.Kind == executionuc.Output {
						texts = append(texts, ev.Progress.MustGet().Text)
					} else if ev.Kind == executionuc.TurnSettled {
						settled = ev.Result.MustGet().Response
						done.Store(true)
					}
					mu.Unlock()
					if ev.Ack != nil {
						ev.Ack <- nil
					}
				}
			}
		}()
		h, launchErr := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
			ID:           id,
			AttemptID:    71,
			Agent:        "worker",
			Depth:        0,
			Epoch:        1,
			PhysicalCWD:  dir,
			BackendID:    "",
			Observation:  "",
			SessionUsage: mo.None[execution.SessionUsage](),
		}, events)
		require.NoError(t, launchErr)
		t.Cleanup(func() { _ = h.Close() })
		require.NoError(t, h.Submit(t.Context(), executionuc.Input{
			Trailing:  nil,
			AttemptID: 71,
			Images:    nil,
			Text:      "hi",
			Context:   "",
		}, false))
		require.Eventually(t, done.Load, 15*time.Second, 10*time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		require.Equal(t, []int64{71, 71, 71, 71}, attempts)
		return texts, settled
	}
	texts1, settled1 := runOne("sf-s1")
	texts2, settled2 := runOne("sf-s2")

	// Assert each handle got its own reset, progress, and settlement callbacks without shared state.
	require.Equal(t, int32(2), factories.Load())
	require.Equal(t, []string{"h1-r1-o1"}, texts1)
	require.Equal(t, "settled-1-1-1", settled1)
	require.Equal(t, []string{"h2-r1-o1"}, texts2)
	require.Equal(t, "settled-2-1-1", settled2)
}
