//go:build integration

package tmux

import (
	"context"
	"os"
	"sync/atomic"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// TestTwoRouteTmuxInterruptAndTimeout verifies routed InterruptKey, empty-key guard, and label cancellation.
func TestTwoRouteTmuxInterruptAndTimeout(t *testing.T) {
	t.Parallel()
	// Arrange a handle bound to a v2 profile with custom InterruptKey and deterministic Identity cancellation.
	f := newFakeTmuxFixture(t)
	ctrl := gomock.NewController(t)

	var emptyKey atomic.Bool
	var identityCalls atomic.Int32
	ackCtx, cancelAck := context.WithCancel(t.Context())

	v2 := NewMockProfile(ctrl)
	v2.EXPECT().ValidateExtraArgs(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	v2.EXPECT().Arguments(gomock.Any()).Return([]string{"--v2"}, nil).AnyTimes()
	v2.EXPECT().InterruptKey().DoAndReturn(func() string {
		if emptyKey.Load() {
			return ""
		}
		return "C-c"
	}).AnyTimes()
	v2.EXPECT().Ready(gomock.Any(), gomock.Any()).Return(Readiness{
		Ready:      true,
		WaitingFor: "",
	}, nil).AnyTimes()
	v2.EXPECT().Identity(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, string, int) (string, error) {
			identityCalls.Add(1)
			cancelAck()
			return "", nil
		},
	).Times(1)

	table, err := common.NewCompatibility("", nil, []common.Route[Profile]{
		{Since: "2.0.0", HandlerID: "v2-term", Verified: []string{"2.0.0"}, Operations: v2},
	})
	require.NoError(t, err)
	svc := New(f.logsDir, map[driver.ProfileKind]ProfileRegistration{
		testProfileKind: {
			Label:            "CustomTerm",
			DefaultBin:       f.fakeCLI,
			DefaultDataDir:   f.dir,
			DefaultAgentsDir: f.dir,
			Compatibility:    table,
		},
	})
	require.NoError(t, os.WriteFile(f.versionFile, []byte("2.0.0\n"), 0o600))
	prepared, err := svc.PrepareLaunch(t.Context(), f.launchSettings(nil), f.dir)
	require.NoError(t, err)

	events := make(chan session.DriverEvent, 16)
	var intentCount atomic.Int32
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	go func() {
		for {
			select {
			case <-drainCtx.Done():
				return
			case ev := <-events:
				if ev.Kind == session.InterruptIntent {
					intentCount.Add(1)
				}
				if ev.Ack != nil {
					ev.Ack <- nil
				}
			}
		}
	}()

	rawHandle, err := svc.Launch(t.Context(), prepared, session.LaunchRequest{
		ID:          "sf-int",
		Agent:       "worker",
		Depth:       1,
		Epoch:       1,
		PhysicalCWD: f.dir,
		BackendID:   "",
		Observation: "",
	}, events)
	require.NoError(t, err)
	h := rawHandle.(*handle)
	t.Cleanup(func() { _ = h.Close() })

	// Act and Assert empty InterruptKey fails before pane query, InterruptIntent, or interruptSent.
	emptyKey.Store(true)
	beforeDisplays := f.displayCount(t)
	err = h.sendInterrupt(t.Context())
	afterDisplays := f.displayCount(t)
	require.ErrorContains(t, err, "empty interrupt key")
	require.Equal(t, beforeDisplays, afterDisplays)
	require.False(t, h.interruptSent)
	require.Zero(t, intentCount.Load())

	// Act and Assert non-empty InterruptKey sends C-c during live Interrupt.
	emptyKey.Store(false)
	obs := NewMockObserver(ctrl)
	obs.EXPECT().Observe(gomock.Any(), false).Return(Observation{
		Progress:   nil,
		Result:     mo.None[Result](),
		Checkpoint: "",
		Idle:       false,
	}, nil)
	obs.EXPECT().Observe(gomock.Any(), true).Return(Observation{
		Progress:   nil,
		Result:     mo.None[Result](),
		Checkpoint: "",
		Idle:       true,
	}, nil)
	h.mu.Lock()
	h.active = obs
	h.mu.Unlock()
	_, err = h.Interrupt(t.Context())
	require.NoError(t, err)
	keysSent, err := os.ReadFile(f.keysFile)
	require.NoError(t, err)
	require.Contains(t, string(keysSent), "C-c")

	// Act and Assert deterministic cancellation inside Identity formats diagnostic with injected label.
	_, _, ackErr := h.awaitInput(ackCtx, obs, "")
	require.Equal(t, int32(1), identityCalls.Load())
	require.ErrorContains(t, ackErr, "no CustomTerm input acknowledgment")
	require.ErrorIs(t, ackErr, context.Canceled)
}
