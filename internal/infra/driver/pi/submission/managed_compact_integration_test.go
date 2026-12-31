//go:build integration

package submission

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestCompactRPC checks that Pi sends no prompt and only confirmed compaction refreshes usage.
func TestCompactRPC(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"busy", "success", "refused", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange a managed RPC reader with a pipe for the real encoded requests.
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
			}, nil, 1, false, events)
			transport.Attach(launch.Extension{
				ID:          "native",
				Nonce:       "",
				WakeCommand: "",
			}, "", false)
			stream := NewStream(SettlementCallbacks{})
			requests := make(chan []byte, 1)
			go func() {
				scan := bufio.NewScanner(r)
				for scan.Scan() {
					select {
					case requests <- append([]byte(nil), scan.Bytes()...):
					case <-ctx.Done():
						return
					}
				}
			}()
			result := make(chan error, 1)
			read := func(kind string) string {
				t.Helper()
				select {
				case raw := <-requests:
					var cmd map[string]jsontext.Value
					require.NoError(t, json.Unmarshal(raw, &cmd))
					require.JSONEq(t, `"`+kind+`"`, string(cmd["type"]))
					require.Len(t, cmd, 2)
					require.NotEmpty(t, cmd["id"])
					return string(cmd["id"])
				case err := <-result:
					t.Fatalf("compact returned before %s: %v", kind, err)
				case <-ctx.Done():
					t.Fatalf("waiting for %s: %v", kind, ctx.Err())
				}
				return ""
			}
			feed := func(line string) {
				t.Helper()
				record, ok := framing.DecodeEnvelope([]byte(line))
				require.True(t, ok)
				unexpected := func(context.Context, *Stream, framing.Envelope) error {
					t.Error("compaction emitted ordinary turn output")
					return nil
				}
				require.NoError(t, stream.Consume(ctx, transport, []byte(line), record, unexpected))
			}

			// Act by returning a native idle check followed by the scenario's compaction response.
			go func() { result <- transport.Compact(ctx) }()
			stateID := read("get_state")
			streaming := "false"
			if scenario == "busy" {
				streaming = "true"
			}
			feed(`{"id":` + stateID + `,"type":"response","command":"get_state","success":true,` +
				`"data":{"sessionId":"native","sessionFile":"history","isStreaming":` + streaming +
				`,"model":{"id":"fixture","provider":"local","contextWindow":1000}}}`)
			if scenario != "busy" {
				compactID := read("compact")
				switch scenario {
				case "success":
					feed(`{"type":"compaction_end","reason":"manual","aborted":false,"result":{"summary":"short"}}`)
					feed(`{"id":` + compactID + `,"type":"response","command":"compact","success":true}`)
					statsID := read("get_session_stats")
					feed(`{"id":` + statsID + `,"type":"response","command":"get_session_stats","success":true,` +
						`"data":{"contextUsage":{"tokens":17,"contextWindow":1000}}}`)
				case "refused":
					feed(`{"type":"compaction_end","reason":"manual","aborted":false}`)
					feed(`{"id":` + compactID + `,"type":"response","command":"compact",` +
						`"success":false,"error":"Already compacted"}`)
				case "cancel":
					cancel()
				}
			}

			// Assert the native disposition, with usage invalidation and refresh only on success.
			err = <-result
			switch scenario {
			case "success":
				require.NoError(t, err)
				require.Len(t, events, 2)
				require.True(t, (<-events).ContextUsage.IsNone())
				require.Equal(t, mo.Some(int64(17)), (<-events).ContextUsage.OrEmpty().UsedTokens)
			case "refused", "busy":
				require.ErrorAs(t, err, new(uc.RefusalError))
				if scenario == "refused" {
					require.ErrorContains(t, err, "Already compacted")
				}
			case "cancel":
				require.ErrorIs(t, err, context.Canceled)
			}
			require.Empty(t, events)
			require.Empty(t, requests)
		})
	}
}
