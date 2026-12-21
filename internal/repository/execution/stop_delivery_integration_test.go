//go:build integration

package execution_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/status"
)

// TestParentStopDelivery covers a blocked waiter during normal and failed release, plus an idle failed turn.
func TestParentStopDelivery(t *testing.T) {
	t.Parallel()
	failure := errors.New("fixture turn failure")
	interrupt := errors.New("fixture interrupt returned no terminal event")
	closeFailure := errors.New("fixture handle could not be closed")
	for _, tc := range []struct {
		name         string
		terminal     mo.Option[execution.Settlement]
		stopErr      error
		outcome      execution.Outcome
		inactive     bool
		idle         bool
		releaseFault bool
		handoff      bool
		closeErr     error
	}{
		{
			name: "active", terminal: mo.None[execution.Settlement](), stopErr: nil,
			outcome: execution.Stopped, inactive: true, idle: false, releaseFault: false,
			handoff: false, closeErr: nil,
		},
		{
			name: "drained failed", terminal: mo.Some(execution.Settlement{
				Response:     "",
				Failure:      failure,
				Stopped:      false,
				NonResumable: false,
			}), stopErr: nil, outcome: execution.Failed, inactive: true, idle: false, releaseFault: false,
			handoff: false, closeErr: nil,
		},
		{
			name: "drained completed", terminal: mo.Some(execution.Settlement{
				Response:     "answer",
				Failure:      nil,
				Stopped:      false,
				NonResumable: false,
			}), stopErr: nil, outcome: execution.Completed, inactive: false, idle: false, releaseFault: false,
			handoff: false, closeErr: nil,
		},
		{
			name: "interrupt error", terminal: mo.None[execution.Settlement](), stopErr: interrupt,
			outcome: execution.Failed, inactive: false, idle: false, releaseFault: false,
			handoff: false, closeErr: nil,
		},
		{
			name: "idle failure", terminal: mo.Some(execution.Settlement{
				Response:     "",
				Failure:      failure,
				Stopped:      false,
				NonResumable: false,
			}), stopErr: nil, outcome: execution.Failed, inactive: true, idle: true, releaseFault: false,
			handoff: false, closeErr: nil,
		},
		{
			name: "drained failed then storage fault", terminal: mo.Some(execution.Settlement{
				Response:     "",
				Failure:      failure,
				Stopped:      false,
				NonResumable: false,
			}), stopErr: nil, outcome: execution.Failed, inactive: true, idle: false, releaseFault: true,
			handoff: false, closeErr: nil,
		},
		{
			name: "live failed", terminal: mo.Some(execution.Settlement{
				Response:     "",
				Failure:      failure,
				Stopped:      false,
				NonResumable: false,
			}), stopErr: nil, outcome: execution.Failed, inactive: true, idle: false, releaseFault: false,
			handoff: true, closeErr: nil,
		},
		{
			name: "live failed with close error", terminal: mo.Some(execution.Settlement{
				Response:     "",
				Failure:      failure,
				Stopped:      false,
				NonResumable: false,
			}), stopErr: nil, outcome: execution.Failed, inactive: false, idle: false, releaseFault: false,
			handoff: true, closeErr: closeFailure,
		},
		{
			name: "live completed", terminal: mo.Some(execution.Settlement{
				Response:     "answer",
				Failure:      nil,
				Stopped:      false,
				NonResumable: false,
			}), stopErr: nil, outcome: execution.Completed, inactive: false, idle: false, releaseFault: false,
			handoff: true, closeErr: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a restored conversation with a controllable interrupt drain.
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			db, writer := openStores(t)
			repo := store.New(db, nil)
			view := reserveSession(t, repo)
			input, accepted := firstPrompt(view, mo.Some(`{"runtime":"retained"}`))
			accepted.At, accepted.StartedAt = time.Now(), time.Now()
			updates := []uc.TurnUpdate{accepted}
			if tc.idle {
				failed := accepted
				failed.Event = execution.TurnFinished
				failed.View.Version.Revision++
				failed.View.State = failed.View.State.Settle(tc.terminal.OrEmpty())
				updates = append(updates, failed)
			}
			_, err := repo.CommitTurn(ctx, input, updates...)
			require.NoError(t, err)
			reads, observations := inspection.New(db.Reader), live.New()
			ctrl := gomock.NewController(t)
			drv, retained, handle := NewMockDriver(ctrl), NewMockRetainedDriver(ctrl), NewMockAgentHandle(ctrl)
			drv.EXPECT().ValidateSaved(gomock.Any()).Return(nil).MinTimes(1)
			var epoch uint64
			var events chan<- uc.DriverEvent
			retained.EXPECT().Recover(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, req uc.RecoveryRequest, out chan<- uc.DriverEvent) (uc.RecoveredHandle, error) {
					epoch, events = req.Epoch, out
					return uc.RecoveredHandle{
						Handle:           handle,
						Activate:         func(context.Context) {},
						Observations:     nil,
						LossProgress:     nil,
						InspectionFailed: false,
						Gone:             false,
						PaneScreen:       "",
						Exited:           false,
					}, nil
				},
			)
			publishTerminal := func(ctx context.Context) ([]uc.DriverEvent, error) {
				terminal, ok := tc.terminal.Get()
				if !ok {
					return nil, tc.stopErr
				}
				ev := uc.NewSettlementEvent(epoch, terminal)
				if !tc.handoff {
					return []uc.DriverEvent{ev}, nil
				}
				// A barrier signals that the actor accepted the handoff before close.
				ev.Ack = make(chan error, 1)
				if err := ev.Publish(ctx, events); err != nil {
					return nil, err
				}
				// The earlier live result must take precedence over a later drain terminal.
				return []uc.DriverEvent{uc.NewSettlementEvent(epoch, execution.Settlement{
					Response:     "later drain",
					Failure:      nil,
					Stopped:      false,
					NonResumable: false,
				})}, nil
			}
			if !tc.idle {
				handle.EXPECT().Interrupt(gomock.Any()).DoAndReturn(publishTerminal)
			}
			closing, allowClose := make(chan struct{}), make(chan struct{})
			handle.EXPECT().Close().DoAndReturn(func() error {
				if tc.handoff {
					close(closing)
					select {
					case <-allowClose:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return tc.closeErr
			})
			if tc.closeErr != nil {
				retained.EXPECT().ReleaseResource(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			}
			svc := uc.New(repo, reads, nil, nil, nil, observations, map[driver.Kind]uc.Driver{
				driver.ACP: struct {
					*MockDriver
					*MockRetainedDriver
				}{
					MockDriver:         drv,
					MockRetainedDriver: retained,
				},
			})
			t.Cleanup(func() { require.NoError(t, svc.Close(context.WithoutCancel(ctx))) })
			require.NoError(t, svc.Restore(ctx))
			if tc.releaseFault {
				retained.EXPECT().ReleaseResource(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
				_, err = writer.ExecContext(ctx, `CREATE TRIGGER reject_release BEFORE INSERT ON session_events
 WHEN NEW.kind='session_suspended' BEGIN SELECT RAISE(ABORT,'secondary release rejected'); END`)
				require.NoError(t, err)
				t.Cleanup(func() {
					_, dropErr := writer.ExecContext(context.WithoutCancel(ctx), `DROP TRIGGER reject_release`)
					require.NoError(t, dropErr)
				})
			}
			parent := status.New(reads, repo, observations, svc.Shutdown(), time.Now)
			request := mcp.WaitRequest{
				LocalIDs: []string{view.LocalID},
				Timeout:  time.Minute,
			}

			// Act by stopping after the waiter has seen the active turn, or before waiting on an idle failure.
			started := make(chan struct{}, 1)
			var wait mcp.WaitResult
			var waitErr error
			finished := make(chan struct{})
			if !tc.idle {
				go func() {
					defer close(finished)
					wait, waitErr = parent.Wait(ctx, "orch-1", request, func(_ context.Context, p mcp.WaitProgress) {
						if p.Settled == 0 {
							select {
							case started <- struct{}{}:
							default:
							}
						}
					})
				}()
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			if tc.handoff {
				// Act by holding close after the actor acknowledges the live terminal.
				// Assert the terminal is not yet claimable while the release decision is pending.
				go func() {
					defer close(allowClose)
					select {
					case <-closing:
					case <-ctx.Done():
						t.Error(ctx.Err())
						return
					}
					current, readErr := parent.Status(ctx, "orch-1", view.LocalID)
					if readErr != nil || len(current) != 1 || current[0].Outcome.IsSome() {
						t.Errorf("terminal became visible before close: %v, %v", current, readErr)
					}
				}()
			}
			outcome, err := svc.Stop(ctx, "orch-1", view.LocalID)
			if tc.releaseFault {
				require.ErrorContains(t, err, "secondary release rejected")
			} else if tc.closeErr != nil {
				require.ErrorIs(t, err, tc.closeErr)
			} else {
				require.ErrorIs(t, err, tc.stopErr)
			}
			require.Equal(t, tc.outcome, outcome)
			if tc.idle {
				wait, waitErr = parent.Wait(ctx, "orch-1", request, nil)
			} else {
				select {
				case <-finished:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}

			// Assert parent delivery follows the terminal commit, even if a later release fails.
			require.NoError(t, waitErr)
			require.False(t, wait.TimedOut)
			if tc.inactive {
				require.Empty(t, wait.Results)
				require.Equal(t, request.LocalIDs, wait.InactiveLocalIDs)
			} else {
				require.Empty(t, wait.InactiveLocalIDs)
				require.Len(t, wait.Results, 1)
				require.Equal(t, tc.outcome, wait.Results[0].Outcome.OrEmpty())
				if terminal, ok := tc.terminal.Get(); ok && tc.outcome == execution.Completed {
					require.Equal(t, terminal.Response, wait.Results[0].WaitResponse().OrEmpty())
				}
			}
			if tc.handoff {
				// Act by waiting again after the original call reaches its delivery boundary.
				replay, replayErr := parent.Wait(ctx, "orch-1", request, nil)
				// Assert no handoff outcome is ever replayed.
				require.NoError(t, replayErr)
				require.False(t, replay.TimedOut)
				require.Empty(t, replay.Results)
				require.Equal(t, request.LocalIDs, replay.InactiveLocalIDs)
			}
		})
	}
}
