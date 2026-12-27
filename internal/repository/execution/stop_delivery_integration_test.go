//go:build integration

package execution_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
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
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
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

// TestParentStopDeliveryPendingSend compares loss before candidate commit with loss-free commit before close fails.
func TestParentStopDeliveryPendingSend(t *testing.T) {
	t.Parallel()
	failure := errors.New("fixture retiring handle failure")
	for _, tc := range []struct {
		name string
		loss bool
	}{
		{name: "pre-commit observation loss", loss: true},
		{name: "post-commit close failure", loss: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a follow-up that has crossed its input barrier but has not been accepted.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			f := newStopDeliveryFixture(t)
			inputSent := make(chan struct{})
			f.handle.EXPECT().Submit(gomock.Any(), gomock.Any(), false).DoAndReturn(
				func(submitCtx context.Context, input uc.Input, _ bool) error {
					if err := uc.NewBarrierEvent(uc.InputSent, f.epoch).ForAttempt(input.AttemptID).
						Publish(submitCtx, f.events); err != nil {
						return err
					}
					close(inputSent)
					select {
					case <-submitCtx.Done():
					case <-ctx.Done():
						return ctx.Err()
					}
					if tc.loss {
						// Stop has fenced the handle but the submission cannot retire before this observation.
						ev := uc.NewObservationLostEvent(f.epoch, failure)
						ev.Ack = make(chan error, 1)
						if err := ev.Publish(ctx, f.events); err != nil {
							return err
						}
					}
					return submitCtx.Err()
				})
			closing, allowClose := make(chan struct{}), make(chan struct{})
			f.handle.EXPECT().Close().DoAndReturn(func() error {
				close(closing)
				select {
				case <-allowClose:
				case <-ctx.Done():
					return ctx.Err()
				}
				if tc.loss {
					return nil
				}
				return failure
			})

			// Act by stopping the pending send and holding close after the candidate retires.
			sent := make(chan error, 1)
			go func() { sent <- f.tools.SendSubagent(ctx, f.caller, f.session.LocalID, "follow-up") }()
			awaitStopDelivery(t, ctx, inputSent)
			stopping := make(chan error, 1)
			go func() {
				_, err := f.tools.StopSubagent(ctx, f.caller, f.session.LocalID)
				stopping <- err
			}()
			awaitStopDelivery(t, ctx, closing)
			// Assert the candidate is already stopped and only a clean early commit consumes it.
			views, err := f.tools.SubagentStatus(ctx, f.caller, f.session.LocalID)
			require.NoError(t, err)
			require.Len(t, views, 1)
			current := views[0].Current()
			require.Equal(t, mo.Some(execution.Stopped), current.Outcome)
			require.Equal(t, mo.Some(int64(2)), current.ResultAttempt)
			require.Equal(t, !tc.loss, current.Delivered)
			require.Equal(t, !tc.loss, stopAttemptDelivered(t, ctx, f, 2))

			// Act by completing close and waiting after the MCP stop error.
			close(allowClose)
			require.ErrorIs(t, awaitStopDelivery(t, ctx, stopping), failure)
			require.Error(t, awaitStopDelivery(t, ctx, sent))
			require.Equal(t, !tc.loss, stopAttemptDelivered(t, ctx, f, 2))
			wait, err := f.tools.WaitSubagents(ctx, f.caller, f.wait, nil)
			// Assert a known early loss leaves a single unread result; late close cannot retract delivery.
			require.NoError(t, err)
			assertStopDeliveryWait(t, f.wait.LocalIDs, wait, execution.Stopped, !tc.loss)
			require.True(t, stopAttemptDelivered(t, ctx, f, 2))
			replay, err := f.tools.WaitSubagents(ctx, f.caller, f.wait, nil)
			require.NoError(t, err)
			assertStopDeliveryWait(t, f.wait.LocalIDs, replay, execution.Stopped, true)
		})
	}
}

// TestParentStopDeliveryQueuedConflict covers live handoff, close errors, and drain and attempt-fence controls.
func TestParentStopDeliveryQueuedConflict(t *testing.T) {
	t.Parallel()
	conflict := errors.New("fixture queued steering conflict")
	closeFailure := errors.New("fixture could not close the handle")
	drainLoss := errors.New("fixture observation lost in drain")
	for _, tc := range []struct {
		name      string
		drained   bool
		obsolete  bool
		closeErr  error
		drainLoss bool
		outcome   execution.Outcome
	}{
		{
			name: "live", drained: false, obsolete: false,
			closeErr: nil, drainLoss: false, outcome: execution.Failed,
		},
		{
			name: "live with close failure", drained: false, obsolete: false,
			closeErr: closeFailure, drainLoss: false, outcome: execution.Failed,
		},
		{
			name: "live with drain loss", drained: false, obsolete: false,
			closeErr: nil, drainLoss: true, outcome: execution.Failed,
		},
		{
			name: "obsolete live", drained: false, obsolete: true,
			closeErr: nil, drainLoss: false, outcome: execution.Stopped,
		},
		{
			name: "already drained", drained: true, obsolete: false,
			closeErr: nil, drainLoss: false, outcome: execution.Failed,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a running continuation and an acknowledged queued steer on the same handle.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			f := newStopDeliveryFixture(t)
			f.handle.EXPECT().Submit(gomock.Any(), gomock.Any(), gomock.Any()).Times(2).DoAndReturn(
				func(submitCtx context.Context, input uc.Input, steer bool) error {
					if err := uc.NewBarrierEvent(uc.InputSent, f.epoch).ForAttempt(input.AttemptID).
						Publish(submitCtx, f.events); err != nil {
						return err
					}
					kind := uc.TurnAccepted
					if steer {
						kind = uc.SteeringQueued
					}
					return uc.NewBarrierEvent(kind, f.epoch).ForAttempt(input.AttemptID).Publish(submitCtx, f.events)
				})
			interruptAck := make(chan error, 1)
			f.handle.EXPECT().
				Interrupt(gomock.Any()).
				DoAndReturn(func(interruptCtx context.Context) ([]uc.DriverEvent, error) {
					attempt := int64(3)
					if tc.obsolete {
						attempt--
					}
					ev := uc.NewBarrierEvent(uc.TurnConflict, f.epoch).ForAttempt(attempt)
					ev.Cause = conflict
					if tc.drained {
						return []uc.DriverEvent{ev}, nil
					}
					interruptAck <- ev.Publish(interruptCtx, f.events)
					if tc.drainLoss {
						return []uc.DriverEvent{uc.NewObservationLostEvent(f.epoch, drainLoss)}, nil
					}
					return nil, nil
				})
			closing, allowClose := make(chan struct{}), make(chan struct{})
			f.handle.EXPECT().Close().DoAndReturn(func() error {
				close(closing)
				select {
				case <-allowClose:
					return tc.closeErr
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			require.NoError(t, f.tools.SendSubagent(ctx, f.caller, f.session.LocalID, "continue"))
			require.NoError(t, f.tools.SendSubagent(ctx, f.caller, f.session.LocalID, "steer"))
			waiting, waited := make(chan struct{}), make(chan struct{})
			signalWaiting := sync.OnceFunc(func() { close(waiting) })
			var wait mcpcontroller.WaitResult
			var waitErr error
			go func() {
				defer close(waited)
				wait, waitErr = f.tools.WaitSubagents(
					ctx,
					f.caller,
					f.wait,
					func(_ context.Context, p mcpcontroller.WaitProgress) {
						if p.Settled == 0 {
							signalWaiting()
						}
					},
				)
			}()
			awaitStopDelivery(t, ctx, waiting)

			// Act by stopping while the waiter is subscribed and holding close after interrupt returns.
			stopped := make(chan error, 1)
			var outcome execution.Outcome
			go func() {
				var err error
				outcome, err = f.tools.StopSubagent(ctx, f.caller, f.session.LocalID)
				stopped <- err
			}()
			awaitStopDelivery(t, ctx, closing)
			// Assert no terminal result has been published, even if a waiter could already have claimed it.
			if !tc.drained {
				var expected error
				if tc.obsolete {
					expected = uc.ErrStaleHandle
				}
				require.ErrorIs(t, awaitStopDelivery(t, ctx, interruptAck), expected)
			}
			views, err := f.tools.SubagentStatus(ctx, f.caller, f.session.LocalID)
			require.NoError(t, err)
			require.Len(t, views, 1)
			require.True(t, views[0].Current().Outcome.IsNone(), "terminal became visible before close")
			require.False(t, stopAttemptDelivered(t, ctx, f, 3))

			// Act by allowing close to complete, then receive the concurrent Stop and Wait replies.
			close(allowClose)
			stopErr := tc.closeErr
			if tc.drainLoss {
				stopErr = drainLoss
			}
			require.ErrorIs(t, awaitStopDelivery(t, ctx, stopped), stopErr)
			awaitStopDelivery(t, ctx, waited)
			// Assert only the successful delivery path owns the candidate outcome.
			require.Equal(t, tc.outcome, outcome)
			require.NoError(t, waitErr)
			assertStopDeliveryWait(t, f.wait.LocalIDs, wait, tc.outcome, stopErr == nil)
			if stopErr != nil {
				require.Equal(t, mo.Some(int64(3)), wait.Results[0].ResultAttempt)
			}
			require.True(t, stopAttemptDelivered(t, ctx, f, 3))
			replay, err := f.tools.WaitSubagents(ctx, f.caller, f.wait, nil)
			require.NoError(t, err)
			assertStopDeliveryWait(t, f.wait.LocalIDs, replay, tc.outcome, true)
		})
	}
}

// stopDeliveryFixture holds a verified parent, an answered session, and a controllable continuation handle.
type stopDeliveryFixture struct {
	tools   *mcp.Service
	caller  mcpcontroller.Caller      // Verified parent of the seeded session.
	wait    mcpcontroller.WaitRequest // Wait targeting only the seeded session.
	session delegation.View           // Identity of the seeded session.
	reader  *sql.DB                   // Independent connection for checking the delivery marker.
	handle  *MockAgentHandle
	epoch   uint64                // Handle epoch captured at launch for retirement events.
	events  chan<- uc.DriverEvent // Actor stream captured at launch for live observations.
}

// newStopDeliveryFixture wires the real use cases and SQLite stores around a mocked backend.
func newStopDeliveryFixture(t *testing.T) *stopDeliveryFixture {
	t.Helper()
	ctx, dir := t.Context(), t.TempDir()
	db := store.OpenSeededTestDB(t, dir)
	repo, reads, signals := store.New(db, nil), inspection.New(db.Reader), live.New()
	identity := orchestrator.New(registration.New(db), nil, signals, time.Now)
	token, _, err := identity.Initialize(ctx, mo.None[string](), mo.None[string]())
	require.NoError(t, err)
	dirs := projectdir.New(hostfile.New())
	cwd, err := dirs.ResolveWorkingDirectory(dir)
	require.NoError(t, err)
	view := reserveSessionAt(t, repo, cwd)
	answerFirstPrompt(t, repo, view, mo.None[string]())
	saved, _, err := repo.ReadLaunch(ctx, view.ID)
	require.NoError(t, err)
	ctrl := gomock.NewController(t)
	adapter, handle := NewMockDriver(ctrl), NewMockAgentHandle(ctrl)
	flows := workflow.New(nil, signals, nil, catalog.New(config.Config{}, nil), workflow.ActivationText{})
	svc := uc.New(repo, reads, dirs, nil, flows, signals, map[driver.Kind]uc.Driver{driver.ACP: adapter})
	t.Cleanup(func() { require.NoError(t, svc.Close(context.WithoutCancel(ctx))) })
	parent := status.New(reads, repo, signals, svc.Shutdown(), time.Now)
	f := &stopDeliveryFixture{
		tools: mcp.New(nil, identity, parent, svc, nil, repo, signals, nil),
		caller: mcpcontroller.Caller{
			Credentials: delegation.Credentials{
				SessionID: mo.None[string](),
				Token:     token,
			},
			Binding:    mo.None[delegation.ManagedBinding](),
			WaitPolicy: delegation.WaitPolicy{},
		},
		wait: mcpcontroller.WaitRequest{
			LocalIDs: []string{view.LocalID},
			Timeout:  mo.Some(time.Minute),
		},
		session: view,
		reader:  openMigrationDB(t, dir),
		handle:  handle,
		epoch:   0,
		events:  nil,
	}
	adapter.EXPECT().PrepareResume(gomock.Any(), saved.Prepared, cwd).Return(saved.Prepared, nil)
	adapter.EXPECT().Launch(gomock.Any(), saved.Prepared, gomock.Any(), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ uc.PreparedLaunch, req uc.LaunchRequest, events chan<- uc.DriverEvent,
		) (uc.AgentHandle, error) {
			f.epoch, f.events = req.Epoch, events
			return handle, nil
		})
	handle.EXPECT().ConfirmResume(gomock.Any(), gomock.Any())
	wait, err := f.tools.WaitSubagents(ctx, f.caller, f.wait, nil)
	require.NoError(t, err)
	assertStopDeliveryWait(t, f.wait.LocalIDs, wait, execution.Completed, false)
	return f
}

// awaitStopDelivery bounds an event barrier without relying on scheduling delays.
func awaitStopDelivery[T any](t *testing.T, ctx context.Context, signal <-chan T) T {
	t.Helper()
	select {
	case value := <-signal:
		return value
	case <-ctx.Done():
		require.NoError(t, ctx.Err())
		var zero T
		return zero
	}
}

// stopAttemptDelivered reads the persisted marker independently of status projections and live signals.
func stopAttemptDelivered(t *testing.T, ctx context.Context, f *stopDeliveryFixture, attempt int64) bool {
	t.Helper()
	var delivered bool
	require.NoError(t, f.reader.QueryRowContext(ctx, `SELECT delivered_at_ms IS NOT NULL
FROM execution_attempts WHERE session_id=? AND attempt_id=?`, f.session.ID, attempt).Scan(&delivered))
	return delivered
}

// assertStopDeliveryWait checks whether the parent can still claim the requested outcome.
func assertStopDeliveryWait(
	t *testing.T, ids []string, wait mcpcontroller.WaitResult, outcome execution.Outcome, inactive bool,
) {
	t.Helper()
	require.False(t, wait.TimedOut)
	if inactive {
		require.Empty(t, wait.Results)
		require.Equal(t, ids, wait.InactiveLocalIDs)
		return
	}
	require.Empty(t, wait.InactiveLocalIDs)
	require.Len(t, wait.Results, 1)
	require.Equal(t, mo.Some(outcome), wait.Results[0].Outcome)
}
