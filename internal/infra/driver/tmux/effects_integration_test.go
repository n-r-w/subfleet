//go:build integration

package tmux

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// controlledTerminal routes the fixture CLI through a single controlled profile.
func controlledTerminal(t *testing.T, profile Profile) *Service {
	t.Helper()
	table, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "1.0.0", HandlerID: "test", Verified: []string{"1.0.0"}, Operations: profile},
	})
	require.NoError(t, err)
	return New(map[driver.ProfileKind]ProfileRegistration{
		testProfileKind: {Label: "CustomTerm", DefaultEnv: nil, Compatibility: table},
	})
}

// replyToEffects validates the handle and candidate before answering each barrier.
func replyToEffects(
	t *testing.T, events <-chan executionuc.DriverEvent, epoch uint64, attemptID int64,
	decide func(executionuc.DriverEvent) error,
) {
	t.Helper()
	go func() {
		for ev := range events {
			if ev.Kind == executionuc.TurnSettled {
				ev.Ack <- nil
				continue
			}
			if ev.AttemptID != attemptID || ev.HandleEpoch != epoch {
				t.Errorf("unexpected barrier %d: attempt %d, epoch %d", ev.Kind, ev.AttemptID, ev.HandleEpoch)
			}
			ev.Ack <- decide(ev)
		}
	}()
}

// TestLaunchReservation distinguishes denied preparation, a canceled reservation and an ambiguous spawn.
func TestLaunchReservation(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"prepare", "reserve", "cancel", "missing", "ambiguous", "identify"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			// Arrange a client with observable creation and pane destruction commands.
			f := newFakeTmuxFixture(t)
			ctrl := gomock.NewController(t)
			profile, sess := NewMockProfile(ctrl), NewMockSession(ctrl)
			profile.EXPECT().ValidateLaunch(gomock.Any()).Return(nil).AnyTimes()
			if phase != "prepare" {
				profile.EXPECT().PrepareSession(gomock.Any(), gomock.Any()).Return(sess, nil)
				sess.EXPECT().Arguments().Return(nil, nil)
				sess.EXPECT().State().Return(nil, nil).AnyTimes()
				sess.EXPECT().Close().Return(nil)
			}
			svc := controlledTerminal(t, profile)
			prepared, err := svc.PrepareLaunch(t.Context(), f.launchSettings(nil), f.dir)
			require.NoError(t, err)
			switch phase {
			case "missing":
				require.NoError(t, os.Remove(f.fakeTmux))
			case "ambiguous":
				require.NoError(t, testfs.WriteExecutable(f.fakeTmux, []byte("#!/bin/sh\nexit 42\n")))
			}
			req := executionuc.LaunchRequest{
				ID:           "sf-1",
				PhysicalCWD:  f.dir,
				Agent:        "worker",
				Depth:        1,
				Epoch:        5,
				AttemptID:    17,
				BackendID:    "native",
				Observation:  "checkpoint",
				SessionUsage: mo.None[execution.SessionUsage](),
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			events := make(chan executionuc.DriverEvent)
			replyToEffects(t, events, req.Epoch, req.AttemptID, func(ev executionuc.DriverEvent) error {
				if ev.Kind == executionuc.PrepareEffect && phase != "prepare" {
					return nil
				}
				var state retainedRuntime
				if ev.Kind == executionuc.RuntimeBound {
					if decodeErr := json.Unmarshal([]byte(ev.DriverState.Runtime.OrEmpty()), &state); decodeErr != nil {
						t.Error(decodeErr)
					}
				}
				switch {
				case phase == "prepare", phase == "reserve", phase == "identify" && state.PaneIdentity != "":
					return executionuc.ErrStaleHandle
				case phase == "cancel":
					cancel()
				}
				return nil
			})

			// Act by refusing one launch effect or failing creation itself.
			h, err := svc.Launch(ctx, prepared, req, events)
			close(events)
			// Assert only an issued client with no receipt leaves ownership unresolved.
			require.Error(t, err)
			if phase == "prepare" {
				require.Nil(t, h)
			} else {
				require.NotNil(t, h)
				closeErr := h.Close()
				if phase == "ambiguous" {
					require.ErrorIs(t, closeErr, errOwnedPaneChanged)
				} else {
					require.NoError(t, closeErr)
				}
			}
			if phase == "identify" {
				require.FileExists(t, f.argvFile)
				dead, readErr := os.ReadFile(f.paneDeadFile)
				require.NoError(t, readErr)
				require.Equal(t, "1", string(dead))
			} else {
				require.NoFileExists(t, f.argvFile)
				require.Zero(t, f.displayCount(t))
			}
		})
	}
}

// TestRecoveredDispatch gates interruption, loading, paste, Enter and acceptance on the incoming attempt.
func TestRecoveredDispatch(t *testing.T) {
	t.Parallel()
	for denied, phase := range []string{"interrupt", "load", "paste", "enter", "accept", "granted"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			// Arrange a reattached pane with an unfinished native instruction.
			f := newFakeTmuxFixture(t)
			ctrl := gomock.NewController(t)
			profile, sess, obs := NewMockProfile(ctrl), NewMockSession(ctrl), NewMockObserver(ctrl)
			profile.EXPECT().ValidateLaunch(gomock.Any()).Return(nil)
			profile.EXPECT().ValidateRuntime(gomock.Any(), gomock.Any()).Return(nil)
			profile.EXPECT().RestoreSession(gomock.Any(), gomock.Any(), gomock.Any()).Return(sess, nil)
			sess.EXPECT().Identity(gomock.Any(), gomock.Any()).Return("native", nil).AnyTimes()
			sess.EXPECT().Restore(gomock.Any(), "native", "", true).Return(obs, nil)
			sess.EXPECT().InterruptKey().Return("C-c")
			sess.EXPECT().ClassifyPrompt("next").Return(false, nil)
			sess.EXPECT().Idle(gomock.Any(), "native").Return(true, nil).AnyTimes()
			sess.EXPECT().Ready(gomock.Any(), false).Return(Readiness{
				Ready:      true,
				WaitingFor: "",
			}, nil).AnyTimes()
			sess.EXPECT().Begin(gomock.Any(), "native", "").Return(obs, nil).AnyTimes()
			sess.EXPECT().State().Return(nil, nil).AnyTimes()
			sess.EXPECT().Close().Return(nil)
			obs.EXPECT().Observe(gomock.Any(), false).Return(Observation{}, nil)
			obs.EXPECT().Observe(gomock.Any(), true).Return(Observation{
				Progress:   nil,
				Result:     mo.None[Result](),
				Checkpoint: "",
				Idle:       true,
			}, nil).AnyTimes()
			obs.EXPECT().Acknowledge(gomock.Any(), "native").Return("next-checkpoint", nil).AnyTimes()
			svc := controlledTerminal(t, profile)
			prepared, err := svc.PrepareLaunch(t.Context(), f.launchSettings(nil), f.dir)
			require.NoError(t, err)
			runtime, err := json.Marshal(retainedRuntime{
				Target:       f.paneTarget,
				PaneIdentity: f.paneMatch,
				SocketPath:   "/tmp/subfleet-test",
				ProfileState: nil,
				InputPending: false,
			})
			require.NoError(t, err)
			events := make(chan executionuc.DriverEvent)
			result, err := svc.Recover(t.Context(), executionuc.RecoveryRequest{
				Operation:  executionuc.ObserveAccepted,
				Epoch:      8,
				BackendID:  "native",
				Checkpoint: "",
				Resource: executionuc.RetainedResource{
					Launch:  prepared,
					Runtime: string(runtime),
				},
			}, events)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, result.Handle.Close()) })
			input := executionuc.Input{
				Trailing:  nil,
				AttemptID: 31,
				Images:    nil,
				Text:      "next",
				Context:   "guide:",
			}
			var seen []executionuc.DriverEventKind
			replyToEffects(t, events, 8, input.AttemptID, func(ev executionuc.DriverEvent) error {
				seen = append(seen, ev.Kind)
				if len(seen) == denied+1 {
					return executionuc.ErrStaleHandle
				}
				return nil
			})

			// Act with a different attempt on the recovered generation.
			err = result.Handle.Submit(t.Context(), input, true)
			close(events)
			// Assert that no operation beyond the last grant reached the client.
			want := []executionuc.DriverEventKind{
				executionuc.InterruptIntent, executionuc.GuidedInputSent,
				executionuc.DispatchEffect, executionuc.DispatchEffect, executionuc.TurnAccepted,
			}
			if denied < len(want) {
				require.ErrorIs(t, err, executionuc.ErrStaleHandle)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, want[:min(denied+1, len(want))], seen)
			raw, readErr := os.ReadFile(f.keysFile)
			if !errors.Is(readErr, os.ErrNotExist) {
				require.NoError(t, readErr)
			}
			var lines []string
			if len(raw) > 0 {
				lines = strings.Split(strings.TrimSpace(string(raw)), "\n")
			}
			commands := []string{"C-c", "load-buffer", "paste-buffer", "Enter"}
			require.Len(t, lines, min(denied, len(commands)))
			for i, line := range lines {
				require.Contains(t, line, commands[i])
			}
		})
	}
}
