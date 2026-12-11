//go:build integration

package acp

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// integrationCatalogProfileMock composes mockgen mocks for openNewSession integration tests.
type integrationCatalogProfileMock struct {
	*MockProfile
	*MockModelCatalogStartupProfile
	*MockDiagnosticLogProfile
}

// TestOpenNewSessionStartupRetryLifecycle verifies openNewSession retries on catalog errors, skips retries for
// unrecognized missing-model errors or MaxAttempts == 1, and emits BackendBound once after ApplyOptions succeeds.
func TestOpenNewSessionStartupRetryLifecycle(t *testing.T) {
	t.Parallel()

	// Arrange a reusable shell ACP peer script controlled by PEER_MODE:
	// - "recover": 1st session/new omits model option, 2nd returns model option and accepts prompt.
	// - "missing-model": every session/new omits the model option.
	dir := t.TempDir()
	peerBin := filepath.Join(dir, "fake-acp-startup")
	peerScript := `#!/bin/sh
new_count=0
model_opts='[{"id":"model","category":"model","currentValue":"m1"}]'
mode_opts='[{"id":"mode","category":"mode","currentValue":"default"}]'
while IFS= read -r line; do
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      new_count=$((new_count + 1))
      if [ "$PEER_MODE" = "recover" ] && [ "$new_count" -ge 2 ]; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sess-%s","configOptions":%s}}\n' \
          "$id" "$new_count" "$model_opts"
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sess-%s","configOptions":%s}}\n' \
          "$id" "$new_count" "$mode_opts"
      fi
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"configOptions":[]}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	require.NoError(t, os.WriteFile(peerBin, []byte(peerScript), 0o700))

	encodeBackendSettings := func(t *testing.T, retry startupRetrySettings) []byte {
		t.Helper()
		raw, err := json.Marshal(backendSettings{
			StartupRetry:    retry,
			ProfileSettings: []byte(`{}`),
		})
		require.NoError(t, err)
		return raw
	}

	launchWithPeer := func(
		t *testing.T,
		prof Profile,
		mode string,
		retry startupRetrySettings,
	) (session.AgentHandle, <-chan session.DriverEvent) {
		t.Helper()
		snapBytes, err := json.Marshal(LaunchSnapshot{
			Profile:         driver.Antigravity,
			Executable:      peerBin,
			ExtraArgs:       nil,
			Env:             map[string]string{"PEER_MODE": mode},
			Model:           "m1",
			Thinking:        "",
			Mode:            "",
			Instructions:    "",
			ManagedAgent:    "",
			BackendSettings: encodeBackendSettings(t, retry),
			RoleSettings:    nil,
		})
		require.NoError(t, err)
		svc := New(t.TempDir(), map[driver.ProfileKind]ProfileRegistration{
			driver.Antigravity: {Label: "mock-catalog", DefaultEnv: nil, Profile: prof},
		})
		events := make(chan session.DriverEvent, 16)
		h, err := svc.Launch(t.Context(), session.PreparedLaunch{
			Driver:           driver.ACP,
			HandlerID:        "standard-acp",
			InstalledVersion: "",
			Snapshot:         snapBytes,
			ManagedAgent:     "",
		}, session.LaunchRequest{
			ID:          "sess-startup",
			PhysicalCWD: dir,
			Agent:       "worker",
			Depth:       1,
			Epoch:       1,
			BackendID:   "",
			Observation: "",
		}, events)
		require.NoError(t, err)
		return h, events
	}

	t.Run("recovers on second attempt and emits BackendBound once after ApplyOptions", func(t *testing.T) {
		t.Parallel()

		// Arrange a catalog profile recognizing attempt 1's catalog timeout, then succeeding on attempt 2.
		ctrl := gomock.NewController(t)
		prof := &integrationCatalogProfileMock{
			MockProfile:                    newBaselineMockProfile(t),
			MockModelCatalogStartupProfile: NewMockModelCatalogStartupProfile(ctrl),
			MockDiagnosticLogProfile:       NewMockDiagnosticLogProfile(ctrl),
		}
		logPath := filepath.Join(t.TempDir(), "diag.log")
		prof.MockDiagnosticLogProfile.EXPECT().
			PrepareLogFile(gomock.Any(), gomock.Any()).
			Return(logPath, func() error { return nil }, nil)
		gomock.InOrder(
			prof.MockDiagnosticLogProfile.EXPECT().LogOffset(logPath).Return(int64(0)),
			prof.MockModelCatalogStartupProfile.EXPECT().
				ModelCatalogStartupError(logPath, int64(0)).
				Return(errors.New("catalog TLS timeout")),
			prof.MockDiagnosticLogProfile.EXPECT().LogOffset(logPath).Return(int64(128)),
			prof.MockDiagnosticLogProfile.EXPECT().LogOffset(logPath).Return(int64(256)),
		)

		h, events := launchWithPeer(t, prof, "recover", startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		})
		defer func() { _ = h.Close() }()

		boundCh := make(chan string, 4)
		settled := make(chan struct{})
		doneReader := make(chan struct{})
		go func() {
			defer close(doneReader)
			for ev := range events {
				if ev.Ack != nil {
					ev.Ack <- nil
				}
				switch ev.Kind {
				case session.BackendSessionBound:
					boundCh <- ev.BackendID.MustGet()
				case session.TurnSettled:
					close(settled)
					return
				case session.LaunchBound, session.RuntimeBound, session.CheckpointSaved,
					session.InputSent, session.InterruptIntent, session.TurnAccepted,
					session.SteeringQueued, session.SteeringDelivered, session.TurnConflict,
					session.SubmissionRejected, session.Output, session.ProcessExit, session.ObservationLost:
				}
			}
		}()

		// Act: submit the first prompt, triggering openNewSession with retry recovery.
		require.NoError(t, h.Submit(t.Context(), "hello", false))

		// Assert BackendBound is emitted exactly once with the recovered session ID ("sess-2") before turn completion.
		select {
		case <-settled:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for turn completion")
		}
		<-doneReader
		close(boundCh)
		boundIDs := make([]string, 0, 1)
		for id := range boundCh {
			boundIDs = append(boundIDs, id)
		}
		require.Equal(t, []string{"sess-2"}, boundIDs)
	})

	t.Run("missing model option without catalog error fails in ApplyOptions without retrying", func(t *testing.T) {
		t.Parallel()

		// Arrange a catalog profile that does not recognize the missing model option as a catalog error.
		ctrl := gomock.NewController(t)
		prof := &integrationCatalogProfileMock{
			MockProfile:                    newBaselineMockProfile(t),
			MockModelCatalogStartupProfile: NewMockModelCatalogStartupProfile(ctrl),
			MockDiagnosticLogProfile:       NewMockDiagnosticLogProfile(ctrl),
		}
		logPath := filepath.Join(t.TempDir(), "diag.log")
		prof.MockDiagnosticLogProfile.EXPECT().
			PrepareLogFile(gomock.Any(), gomock.Any()).
			Return(logPath, func() error { return nil }, nil)
		prof.MockDiagnosticLogProfile.EXPECT().LogOffset(logPath).Return(int64(0)).Times(1)
		prof.MockModelCatalogStartupProfile.EXPECT().ModelCatalogStartupError(logPath, int64(0)).Return(nil).Times(1)

		h, events := launchWithPeer(t, prof, "missing-model", startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		})
		defer func() { _ = h.Close() }()

		// Act: submit fails in ApplyOptions without retrying or binding a backend session.
		err := h.Submit(t.Context(), "hello", false)

		// Assert ApplyOptions rejects the missing model and no BackendBound event was emitted.
		require.Error(t, err)
		require.Contains(t, err.Error(), "m1")
		require.Empty(t, events)
	})

	t.Run("max attempts 1 skips retry loop and fails immediately without sleeping", func(t *testing.T) {
		t.Parallel()

		// Arrange MaxAttempts == 1 with a large initial delay that must never be slept.
		ctrl := gomock.NewController(t)
		prof := &integrationCatalogProfileMock{
			MockProfile:                    newBaselineMockProfile(t),
			MockModelCatalogStartupProfile: NewMockModelCatalogStartupProfile(ctrl),
			MockDiagnosticLogProfile:       NewMockDiagnosticLogProfile(ctrl),
		}
		logPath := filepath.Join(t.TempDir(), "diag.log")
		prof.MockDiagnosticLogProfile.EXPECT().
			PrepareLogFile(gomock.Any(), gomock.Any()).
			Return(logPath, func() error { return nil }, nil)

		h, events := launchWithPeer(t, prof, "missing-model", startupRetrySettings{
			MaxAttempts:         1,
			InitialDelaySeconds: 10,
			Multiplier:          1,
			TimeoutSeconds:      30,
		})
		defer func() { _ = h.Close() }()
		start := time.Now()

		// Act: submit runs once and fails in ApplyOptions without calling ModelCatalogStartupError or sleeping.
		err := h.Submit(t.Context(), "hello", false)

		// Assert immediate failure without BackendBound.
		require.Error(t, err)
		require.Contains(t, err.Error(), "m1")
		require.Less(t, time.Since(start), 2*time.Second)
		require.Empty(t, events)
	})
}
