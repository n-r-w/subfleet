//go:build integration

package submission

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestRemovedSkill checks availability even while Pi still advertises a cached resource.
func TestRemovedSkill(t *testing.T) {
	t.Parallel()
	// Arrange a catalog entry with a real, readable file.
	var entry nativeCommand
	entry.Name, entry.Source = "skill:review", "skill"
	entry.SourceInfo.Path = filepath.Join(t.TempDir(), "SKILL.md")
	require.NoError(t, os.WriteFile(entry.SourceInfo.Path, []byte("Review"), 0o600))
	var registry nativeRegistry
	registry.Commands = []nativeCommand{entry}
	_, err := registry.checkPrompt("/skill:review task", false)
	require.NoError(t, err)
	// Act after the backing file disappears without a catalog reload.
	require.NoError(t, os.Remove(entry.SourceInfo.Path))
	_, err = registry.checkPrompt("/skill:review task", false)
	// Assert the native failure is retained before writing the prompt.
	require.ErrorIs(t, err, os.ErrNotExist)
}

// TestRefreshCapabilitiesPreservesWakeAndRegistryOnError verifies failed refreshes keep wakeVerified and prior state.
func TestRefreshCapabilitiesPreservesWakeAndRegistryOnError(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		modelsReply  string
		commandReply string
		wantErr      string
	}{
		{
			name: "get_available_models refusal",
			modelsReply: `{"type":"response","id":%q,"command":"get_available_models",` +
				`"success":false,"error":"denied env-tok inline-tok"}`,
			commandReply: "",
			wantErr:      "denied",
		},
		{
			name: "get_commands missing wake command",
			modelsReply: `{"type":"response","id":%q,"command":"get_available_models",` +
				`"success":true,"data":{"models":[{"provider":"anthropic","id":"claude-sonnet-4",` +
				`"input":["text"],"reasoning":true}]}}`,
			commandReply: `{"type":"response","id":%q,"command":"get_commands","success":true,"data":{"commands":[]}}`,
			wantErr:      "private Pi wake command is missing",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a live transport with verified wake command, prior registry/caps, and configured secrets.
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			r, w, err := os.Pipe()
			require.NoError(t, err)
			t.Cleanup(func() { _ = r.Close(); _ = w.Close() })

			events := make(chan uc.DriverEvent, 4)
			transport := NewTransport(&proc.Process{
				Input:      w,
				Output:     nil,
				LaunchedAt: time.Time{},
			}, make(chan struct{}), 1, false, events)
			transport.Attach(launch.Extension{
				ID:          "session-1",
				Nonce:       "nonce-1",
				WakeCommand: "subfleet-wake-test",
			}, "proof-tok", true)
			transport.AttachRedaction(
				map[string]string{"PROVIDER_TOKEN": "env-tok"},
				[]string{"--api-key=inline-tok"},
			)
			transport.managed.wakeVerified.Store(true)
			priorCaps := chat.Capabilities{
				Compact: true,
				Images: map[string]chat.ImageLimits{
					"anthropic/old": {
						Supported:     true,
						MaxPerMessage: mo.None[int32](),
						MaxPerRequest: mo.None[int32](),
					},
				},
				Revision:    3,
				Steer:       true,
				SteerImages: true,
				Effective: mo.Some(chat.Selection{
					Model:    "anthropic/old",
					Thinking: "high",
				}),
				Models:          []chat.Model{{Name: "anthropic/old", Thinking: []string{"high"}, ModelOnly: false}},
				Commands:        nil,
				CommandsPending: false,
				Provisional:     false,
				ImageKnown:      true,
			}
			transport.managed.caps = priorCaps
			var priorModel nativeModel
			priorModel.Provider, priorModel.ID = "anthropic", "old"
			var priorWake nativeCommand
			priorWake.Name, priorWake.Source = "subfleet-wake-test", extensionSource
			priorRegistry := nativeRegistry{
				Models:   []nativeModel{priorModel},
				Levels:   []string{"high"},
				Commands: []nativeCommand{priorWake},
			}
			transport.managed.registry = priorRegistry

			stream := NewStream(SettlementCallbacks{})
			go func() {
				for line, readErr := range common.StdoutLines(r) {
					if readErr != nil {
						return
					}
					var cmd framing.Command
					if json.Unmarshal(line, &cmd) != nil {
						return
					}
					var reply string
					switch cmd.Type {
					case framing.CommandGetState:
						reply = fmt.Sprintf(
							`{"type":"response","id":%q,"command":"get_state","success":true,`+
								`"data":{"sessionId":"session-1","sessionFile":"/tmp/s.jsonl",`+
								`"messageCount":0,"isStreaming":false,"pendingMessageCount":0,`+
								`"isCompacting":false,"model":{"provider":"anthropic","id":"old",`+
								`"input":["text","image"],"reasoning":true},"thinkingLevel":"high"}}`,
							cmd.ID,
						)
					case getModels:
						reply = fmt.Sprintf(tc.modelsReply, cmd.ID)
					case getLevels:
						reply = fmt.Sprintf(
							`{"type":"response","id":%q,"command":"get_available_thinking_levels",`+
								`"success":true,"data":{"levels":["high"]}}`,
							cmd.ID,
						)
					case framing.CommandGetCommands:
						reply = fmt.Sprintf(tc.commandReply, cmd.ID)
					}
					raw := []byte(reply)
					rec, _ := framing.DecodeEnvelope(raw)
					_ = stream.Consume(ctx, transport, raw, rec, nil)
				}
			}()

			// Act by running live RefreshCapabilities against the failing peer responses.
			refreshErr := transport.RefreshCapabilities(ctx)

			// Assert failure is returned with secrets redacted while wakeVerified, caps, and registry stay intact.
			require.ErrorContains(t, refreshErr, tc.wantErr)
			require.NotContains(t, refreshErr.Error(), "env-tok")
			require.NotContains(t, refreshErr.Error(), "inline-tok")
			require.True(t, transport.managed.wakeVerified.Load())
			require.Equal(t, priorCaps, transport.managed.caps)
			require.Equal(t, priorRegistry, transport.managed.registry)
			require.Empty(t, events)
		})
	}
}
