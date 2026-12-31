//go:build integration

package tmux

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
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

	v2Sess := NewMockSession(ctrl)
	v2Sess.EXPECT().State().Return([]byte(`{}`), nil).AnyTimes()
	v2Sess.EXPECT().Arguments().Return([]string{"--v2"}, nil).AnyTimes()
	v2Sess.EXPECT().InterruptKey().DoAndReturn(func() string {
		if emptyKey.Load() {
			return ""
		}
		return "C-c"
	}).AnyTimes()
	v2Sess.EXPECT().Ready(gomock.Any(), gomock.Any()).Return(Readiness{
		Ready:      true,
		WaitingFor: "",
	}, nil).AnyTimes()
	v2Sess.EXPECT().Identity(gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, int) (string, error) {
			identityCalls.Add(1)
			cancelAck()
			return "", nil
		},
	).Times(1)
	v2Sess.EXPECT().Close().Return(nil).AnyTimes()

	v2 := NewMockProfile(ctrl)
	v2.EXPECT().ValidateLaunch(gomock.Any()).Return(nil).AnyTimes()
	v2.EXPECT().PrepareSession(gomock.Any(), gomock.Any()).Return(v2Sess, nil).AnyTimes()

	table, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "2.0.0", HandlerID: "v2-term", Verified: []string{"2.0.0"}, Operations: v2},
	})
	require.NoError(t, err)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		testProfileKind: {
			Label:         "CustomTerm",
			DefaultEnv:    nil,
			Compatibility: table,
		},
	})
	require.NoError(t, os.WriteFile(f.versionFile, []byte("2.0.0\n"), 0o600))
	prepared, err := svc.PrepareLaunch(t.Context(), f.launchSettings(nil), f.dir)
	require.NoError(t, err)

	events := make(chan executionuc.DriverEvent, 16)
	var intentCount atomic.Int32
	var deny atomic.Bool
	deny.Store(true)
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	go func() {
		for {
			select {
			case <-drainCtx.Done():
				return
			case ev := <-events:
				if ev.Kind == executionuc.StopInterruptIntent {
					intentCount.Add(1)
					if deny.Load() || ev.AttemptID != 0 {
						ev.Ack <- executionuc.ErrStaleHandle
						continue
					}
				}
				if ev.Ack != nil {
					ev.Ack <- nil
				}
			}
		}
	}()

	rawHandle, err := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
		ID:           "sf-int",
		AttemptID:    17,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		PhysicalCWD:  f.dir,
		BackendID:    "",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)
	h := rawHandle.(*handle)
	t.Cleanup(func() { _ = h.Close() })

	// Act and Assert empty InterruptKey fails before pane query, InterruptIntent, or interruptSent.
	emptyKey.Store(true)
	beforeDisplays := f.displayCount(t)
	err = h.sendInterrupt(t.Context(), executionuc.NewBarrierEvent(executionuc.StopInterruptIntent, h.epoch))
	afterDisplays := f.displayCount(t)
	require.ErrorContains(t, err, "empty interrupt key")
	require.Equal(t, beforeDisplays, afterDisplays)
	require.False(t, h.interruptSent)
	require.Zero(t, intentCount.Load())

	// Arrange an active turn that needs a terminal interrupt.
	emptyKey.Store(false)
	obs := NewMockObserver(ctrl)
	obs.EXPECT().Observe(gomock.Any(), false).Return(Observation{
		Progress:   nil,
		Result:     mo.None[Result](),
		Checkpoint: "",
		Idle:       false,
	}, nil).Times(2)
	obs.EXPECT().Observe(gomock.Any(), true).Return(Observation{
		Progress:   nil,
		Result:     mo.None[Result](),
		Checkpoint: "",
		Idle:       true,
	}, nil)
	h.mu.Lock()
	h.active = obs
	h.mu.Unlock()
	// Act and assert that a denied Stop barrier never reaches the pane.
	_, err = h.Interrupt(t.Context())
	require.ErrorIs(t, err, executionuc.ErrStaleHandle)
	require.NoFileExists(t, f.keysFile)

	// Act and assert that only the granted Stop sends C-c once.
	deny.Store(false)
	_, err = h.Interrupt(t.Context())
	require.NoError(t, err)
	require.Equal(t, int32(2), intentCount.Load())
	keysSent, err := os.ReadFile(f.keysFile)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(keysSent), "C-c"))

	// Act and Assert deterministic cancellation inside Identity formats diagnostic with injected label.
	_, _, ackErr := h.awaitInput(ackCtx, obs, "")
	require.Equal(t, int32(1), identityCalls.Load())
	require.ErrorContains(t, ackErr, "no CustomTerm input acknowledgment")
	require.ErrorIs(t, ackErr, context.Canceled)
}

// TestSampleAndWaitIdleRequireReadyPane defers idle settlement and follow-up readiness until the pane editor is ready.
func TestSampleAndWaitIdleRequireReadyPane(t *testing.T) {
	t.Parallel()

	// Arrange a tmux handle whose profile toggles pane readiness independently of native idle evidence.
	f := newFakeTmuxFixture(t)
	ctrl := gomock.NewController(t)
	var paneReady atomic.Bool
	var flipOnSecondReady atomic.Bool
	var readyChecks atomic.Int32

	sess := NewMockSession(ctrl)
	sess.EXPECT().State().Return([]byte(`{}`), nil).AnyTimes()
	sess.EXPECT().Arguments().Return([]string{"--v2"}, nil).AnyTimes()
	sess.EXPECT().Ready(gomock.Any(), false).DoAndReturn(func(string, bool) (Readiness, error) {
		if flipOnSecondReady.Load() && readyChecks.Add(1) >= 2 {
			paneReady.Store(true)
		}
		return Readiness{
			Ready:      paneReady.Load(),
			WaitingFor: "waiting for editor",
		}, nil
	}).AnyTimes()
	sess.EXPECT().Idle(gomock.Any(), "conv-idle").DoAndReturn(
		func(context.Context, string) (bool, error) {
			return true, nil
		},
	).AnyTimes()
	sess.EXPECT().Close().Return(nil).AnyTimes()

	prof := NewMockProfile(ctrl)
	prof.EXPECT().ValidateLaunch(gomock.Any()).Return(nil).AnyTimes()
	prof.EXPECT().PrepareSession(gomock.Any(), gomock.Any()).Return(sess, nil).AnyTimes()

	table, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "2.0.0", HandlerID: "v2-term", Verified: []string{"2.0.0"}, Operations: prof},
	})
	require.NoError(t, err)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		testProfileKind: {
			Label:         "CustomTerm",
			DefaultEnv:    nil,
			Compatibility: table,
		},
	})
	require.NoError(t, os.WriteFile(f.versionFile, []byte("2.0.0\n"), 0o600))
	prepared, err := svc.PrepareLaunch(t.Context(), f.launchSettings(nil), f.dir)
	require.NoError(t, err)

	events := make(chan executionuc.DriverEvent, 16)
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	drainEvents(drainCtx, t, events)

	rawHandle, err := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
		ID:           "sf-ready",
		AttemptID:    17,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		PhysicalCWD:  f.dir,
		BackendID:    "conv-idle",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)
	h := rawHandle.(*handle)
	t.Cleanup(func() { _ = h.Close() })

	obs := NewMockObserver(ctrl)
	gomock.InOrder(
		obs.EXPECT().Observe(gomock.Any(), false).Return(Observation{
			Progress: []execution.Progress{{
				NestedTools: nil,
				Background:  false,
				Kind:        execution.Diagnostic,
				Text:        "API error (attempt 1): HTTP 503",
				ToolServer:  "", ToolOutput: "",
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			}},
			Result: mo.Some(Result{
				Response:     "",
				Failure:      errors.New("API error (attempt 1): HTTP 503"),
				Stopped:      false,
				NonResumable: false,
				Progress: []execution.Progress{{
					NestedTools: nil,
					Background:  false,
					Kind:        execution.ToolResult,
					Text:        "settled while busy",
					ToolServer:  "", ToolOutput: "",
					Tool:    "",
					ToolID:  "bg-1",
					Subject: "",
					Args:    nil,
					Failed:  false,
				}},
			}),
			Checkpoint: "cp-retry",
			Idle:       true,
		}, nil),
		obs.EXPECT().Observe(gomock.Any(), false).Return(Observation{
			Progress: nil,
			Result: mo.Some(Result{
				Response:     "recovered answer",
				Failure:      nil,
				Stopped:      false,
				NonResumable: false,
				Progress: []execution.Progress{{
					NestedTools: nil,
					Background:  false,
					Kind:        execution.ToolResult,
					Text:        "closed on settlement",
					ToolServer:  "", ToolOutput: "",
					Tool:    "",
					ToolID:  "bg-1",
					Subject: "",
					Args:    nil,
					Failed:  false,
				}},
			}),
			Checkpoint: "cp-done",
			Idle:       true,
		}, nil),
	)
	h.mu.Lock()
	h.active = obs
	h.mu.Unlock()

	var emitted []executionuc.DriverEvent
	collect := func(_ context.Context, batch []executionuc.DriverEvent) error {
		emitted = append(emitted, batch...)
		return nil
	}

	// Act by sampling while native idle reports a failure candidate but the pane editor is still busy.
	idle, err := h.sample(t.Context(), false, false, collect)

	// Assert progress and checkpoint are published without settling the turn.
	require.NoError(t, err)
	require.False(t, idle)
	require.NotNil(t, h.active)
	require.Len(t, emitted, 1)
	require.Equal(t, executionuc.CheckpointSaved, emitted[0].Kind)
	require.Len(t, emitted[0].ProgressBatch, 1)
	require.Equal(t, "cp-retry", h.checkpoint)

	// Act by marking the pane ready and sampling the recovered answer.
	paneReady.Store(true)
	idle, err = h.sample(t.Context(), false, false, collect)

	// Assert the turn now settles with the recovered answer and commits settlement-only progress atomically.
	require.NoError(t, err)
	require.True(t, idle)
	require.Nil(t, h.active)
	require.Len(t, emitted, 2)
	require.Equal(t, executionuc.TurnSettled, emitted[1].Kind)
	require.Len(t, emitted[1].ProgressBatch, 1)
	require.Equal(t, execution.ToolResult, emitted[1].ProgressBatch[0].Kind)
	require.Equal(t, "bg-1", emitted[1].ProgressBatch[0].ToolID)
	gotRes, ok := emitted[1].Result.Get()
	require.True(t, ok)
	require.Equal(t, "recovered answer", gotRes.Response)

	// Act by sampling a dead pane whose native evidence already has a non-resumable failure while screen is not ready.
	deadObs := NewMockObserver(ctrl)
	deadObs.EXPECT().Observe(gomock.Any(), false).Return(Observation{
		Progress: nil,
		Result: mo.Some(Result{
			Response:     "answer before exit",
			Failure:      nil,
			Stopped:      false,
			NonResumable: true,
			Progress:     nil,
		}),
		Checkpoint: "cp-dead",
		Idle:       true,
	}, nil)
	h.mu.Lock()
	h.active = deadObs
	h.mu.Unlock()
	paneReady.Store(false)
	idle, err = h.sample(t.Context(), false, true, collect)

	// Assert the durable answer and NonResumable flag are preserved rather than discarded by the dead pane's screen state.
	require.NoError(t, err)
	require.True(t, idle)
	require.Nil(t, h.active)
	require.Len(t, emitted, 3)
	require.Equal(t, executionuc.TurnSettled, emitted[2].Kind)
	deadRes, ok := emitted[2].Result.Get()
	require.True(t, ok)
	require.Equal(t, "answer before exit", deadRes.Response)
	require.True(t, deadRes.NonResumable)

	// Act by waiting for idle while the pane is busy until the second readiness check turns ready.
	paneReady.Store(false)
	flipOnSecondReady.Store(true)
	require.NoError(t, h.waitIdle(t.Context()))
	require.GreaterOrEqual(t, readyChecks.Load(), int32(2))

	// Act by calling waitReady on a cold-resumed handle (known h.id, h.ready == false) to verify initial readiness gating.
	var observedInitial bool
	sess.EXPECT().Ready(gomock.Any(), true).DoAndReturn(func(_ string, initial bool) (Readiness, error) {
		observedInitial = initial
		return Readiness{
			Ready:      true,
			WaitingFor: "",
		}, nil
	}).Times(1)
	h.ready = false
	_, err = h.waitReady(t.Context())

	// Assert cold resume passes initial=true so startup readiness checks still run.
	require.NoError(t, err)
	require.True(t, observedInitial)
	require.True(t, h.ready)
}
