//go:build !integration

package submission

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedPiStartupDiagnostics keeps redacted notices alongside each qualification failure.
func TestManagedPiStartupDiagnostics(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"deadline", "closed", "listing", "inventory"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange startup notices before the worker starts waiting on the reader.
			ctx := t.Context()
			done := make(chan struct{})
			transport := NewTransport(nil, done, 1, nil)
			ext := launch.Extension{
				ID:    "",
				Nonce: "launch",
			}
			transport.Attach(ext, "test-proof")
			stream := NewStream(SettlementCallbacks{})
			notify := func(body string) {
				t.Helper()
				line := []byte(`{"type":"extension_ui_request","method":"notify",` + body + "}")
				record, ok := framing.DecodeEnvelope(line)
				require.True(t, ok)
				require.NoError(t, stream.Consume(ctx, transport, line, record, nil))
			}
			notify(`"notifyType":"info","message":"not a diagnostic"`)
			notify(`"notifyType":"warning","message":"offline: test-proof"`)
			notify(`"notifyType":"error","message":"load failed: test-proof/test-proof"`)
			open := uc.ManagedOpen{
				Request:    uc.LaunchRequest{},
				DaemonURL:  "",
				Proof:      "test-proof",
				RetryProof: nil,
				ListedTools: func(ctx context.Context) ([]string, error) {
					if scenario == "listing" {
						return nil, context.DeadlineExceeded
					}
					return []string{"init"}, ctx.Err()
				},
				Guidance: "",
			}
			switch scenario {
			case "deadline":
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Time{})
				defer cancel()
			case "closed":
				close(done)
			default:
				notify(`"notifyType":"info","message":"{\"nonce\":\"launch\",\"tools\":[]}"`)
			}

			// Act without a live process: all failures precede the first state query.
			err := transport.Qualify(ctx, launch.Snapshot{}, open)

			// Assert the original cause survives; notices neither qualify nor leak the binding.
			require.Error(t, err)
			if scenario == "deadline" || scenario == "listing" {
				require.ErrorIs(t, err, context.DeadlineExceeded)
			}
			if scenario == "inventory" {
				require.ErrorContains(t, err, "init")
			}
			require.ErrorContains(t, err, "warning")
			require.ErrorContains(t, err, "offline")
			require.ErrorContains(t, err, "error")
			require.ErrorContains(t, err, "load failed")
			require.NotContains(t, err.Error(), "test-proof")
			require.NotContains(t, err.Error(), "not a diagnostic")
		})
	}
}
