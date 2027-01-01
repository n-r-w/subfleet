//go:build !integration

package execution

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestManagedStopDisposition separates the winning operation from previous turn attribution.
func TestManagedStopDisposition(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{
		"returned input", "completed during drain", "preparing open", "standalone action", "close failed",
	} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange the final writer snapshot after the actor drained.
			ctrl := gomock.NewController(t)
			views := NewMockViewReader(ctrl)
			store := NewMockManagedRepository(ctrl)
			svc := New(nil, views, nil, nil, nil, newPublisher(t), nil)
			svc.managed.services.Store = store
			var node branch.Node
			node.ID = "chat"
			var record ManagedRecord
			record.State.ID = node.ID
			record.State.Status = chat.Released
			record.State.Outcome = mo.Some(execution.Completed)
			want := string(execution.Completed)
			by := mo.None[string]()
			switch scenario {
			case "returned input":
				node.Active, node.Attempt = true, 1
				record.State.Version.AttemptID = node.Attempt
				record.State.Outcome = mo.None[execution.Outcome]()
				var input chat.Message
				input.ID = 7
				record.State.Hold([]chat.Message{input})
				want, by = branch.Stopped, mo.Some(branch.User)
			case "preparing open":
				node.Preparing = true
				want, by = branch.Stopped, mo.Some(branch.User)
			case "standalone action":
				node.Action = "compact"
				var action chat.Receipt
				action.Kind, action.Disposition = chat.Compact, chat.Uncertain
				views.EXPECT().ReadReceipt(t.Context(), node.Action).Return(chat.Intent{}, action, nil)
				want, by = branch.Stopped, mo.Some(branch.User)
			case "close failed":
				record.State.Status = chat.Failed
				record.State.Outcome = mo.Some(execution.Stopped)
				record.State.StoppedBy = mo.Some(branch.User)
				var actor chatActor
				actor.done = make(chan struct{})
				close(actor.done)
				actor.stopErr = errors.New("close failed")
				svc.managed.handles = map[string]*chatActor{node.ID: &actor}
				want = branch.Failed
			}
			store.EXPECT().
				ChangeChat(t.Context(), node.ID, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
				DoAndReturn(
					func(
						_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
					) (ChangeResult, error) {
						c, err := decide(record)
						res := decidedResult(record, c, chat.Receipt{})
						record.State = res.State
						return res, err
					})
			// Act
			result, err := svc.dispatchStopMember(t.Context(), node, stopCommand)
			// Assert
			if want == branch.Failed {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, want, result.Disposition)
			require.Equal(t, by, result.StoppedBy)
			if scenario == "returned input" {
				require.True(t, record.State.Outcome.IsNone())
				require.True(t, record.State.StoppedBy.IsNone())
				require.True(t, record.State.Controls.Paused)
				require.Len(t, record.State.Queue, 1)
				require.EqualValues(t, 7, record.State.Queue[0].ID)
			}
		})
	}
}

// TestFencedFollowup checks a worker denied before Fleet delivers the operator Stop.
func TestFencedFollowup(t *testing.T) {
	t.Parallel()
	for name, warm := range map[string]bool{"cold": false, "warm": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// Arrange an answered conversation and a Stop winning at the next driver barrier.
				ctrl := gomock.NewController(t)
				repo, queries := NewMockSessionRepository(ctrl), NewMockViewReader(ctrl)
				stops, flows := NewMockStopRepository(ctrl), NewMockWorkflowSupport(ctrl)
				adapter := NewMockDriver(ctrl)
				s := New(repo, queries, nil, nil, flows, newPublisher(t), map[driver.Kind]Driver{driver.PiRPC: adapter})
				s.managed.services.Stops = stops
				view := coldView()
				var saved SavedLaunch
				saved.Accepted, saved.PromptNumber = true, 1
				saved.Prepared = testPreparedLaunch()
				saved.Request.ID, saved.Request.BackendID = view.ID, "native"
				if warm {
					view.Status = execution.Idle
					a := newActor(s, view)
					handle := NewMockAgentHandle(ctrl)
					a.saved, a.handle, a.adapter = saved, handle, adapter
					a.epoch = s.epochs.Add(1)
					a.saved.Request.Epoch = a.epoch
					handle.EXPECT().Submit(gomock.Any(), gomock.Any(), true).DoAndReturn(
						func(ctx context.Context, in Input, _ bool) error {
							return NewBarrierEvent(InputSent, a.epoch).ForAttempt(in.AttemptID).Publish(ctx, a.events)
						})
					handle.EXPECT().Close()
					s.resident[view.ID] = a
					s.actors.Add(1)
					go a.run(t.Context())
				} else {
					repo.EXPECT().ReadLaunch(gomock.Any(), view.ID).Return(saved, nil)
					adapter.EXPECT().PrepareResume(gomock.Any(), saved.Prepared, "").Return(saved.Prepared, nil)
				}
				queries.EXPECT().ReadSessions(gomock.Any(), "owner", view.LocalID).DoAndReturn(
					func(context.Context, string, string) ([]delegation.View, error) {
						return []delegation.View{view}, nil
					}).Times(3)
				repo.EXPECT().AdmitAttempt(gomock.Any(), view.Admit(), int64(2), mo.None[string]())
				flows.EXPECT().Guidance(gomock.Any(), view.ID, saved.origin(), mo.None[workflow.Run]())
				stops.EXPECT().Fenced(gomock.Any(), view.ID).Return(branch.ErrFenced)
				repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Do(
					func(_ context.Context, u TurnUpdate, _ ...TurnUpdate) { view = u.View }).AnyTimes()
				var node branch.Node
				node.ID, node.Owner, node.Local, node.Attempt = view.ID, "owner", view.LocalID, 2
				var result branch.Result
				stops.EXPECT().FinishStopMember(gomock.Any(), node, gomock.Any(), gomock.Any()).Do(
					func(_ context.Context, _ branch.Node, r branch.Result, _ StopSettlementDecision) { result = r })

				// Act only after the worker has returned to the actor.
				sent := make(chan error, 1)
				go func() {
					sent <- s.Send(t.Context(), mcp.SessionCall{
						Owner: node.Owner,
						ID:    mo.None[string](),
					}, node.Local, "second")
				}()
				synctest.Wait()
				s.InterruptMember(t.Context(), node)
				synctest.Wait()

				// Assert B replied and progressed to stopped without replacing A's answer.
				require.Len(t, sent, 1)
				require.Error(t, <-sent)
				require.Equal(t, execution.Canceled, view.Attempt)
				require.Equal(t, execution.Completed, view.Outcome.OrEmpty())
				require.Equal(t, execution.Stopped, view.Current().Outcome.OrEmpty())
				require.Equal(t, branch.User, view.Current().StoppedBy.OrEmpty())
				require.Equal(t, branch.Stopped, result.Disposition)
				require.Equal(t, branch.User, result.StoppedBy.OrEmpty())
			})
		})
	}
}

// TestStopVerificationFailure preserves the exclusion if interruption and the final read both fail.
func TestStopVerificationFailure(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a live turn and two independent failures.
		ctrl := gomock.NewController(t)
		queries, stops := NewMockViewReader(ctrl), NewMockStopRepository(ctrl)
		repo, handle := NewMockSessionRepository(ctrl), NewMockAgentHandle(ctrl)
		s := New(repo, queries, nil, nil, nil, newPublisher(t), nil)
		s.managed.services.Stops = stops
		view := coldView()
		view.State = view.BeginTurn()
		var node branch.Node
		node.ID, node.Owner, node.Local, node.Attempt = view.ID, "owner", view.LocalID, 1
		a := newActor(s, view)
		a.handle = handle
		s.resident[node.ID] = a
		s.actors.Add(1)
		go a.run(t.Context())
		queries.EXPECT().ReadSessions(gomock.Any(), node.Owner, node.Local).Return([]delegation.View{view}, nil)
		handle.EXPECT().Interrupt(gomock.Cond(func(ctx context.Context) bool {
			_, bounded := ctx.Deadline()
			return bounded
		})).Return(nil, errors.New("interrupt refused"))
		handle.EXPECT().Close()
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any())
		queries.EXPECT().ReadSessions(gomock.Any(), node.Owner, node.Local).Return(nil, errors.New("read failed"))
		var result branch.Result
		stops.EXPECT().FinishStopMember(gomock.Any(), node, gomock.Any(), gomock.Any()).Do(
			func(_ context.Context, _ branch.Node, r branch.Result, _ StopSettlementDecision) { result = r })

		// Act through the same asynchronous path as Fleet.
		s.InterruptMember(t.Context(), node)
		synctest.Wait()

		// Assert neither diagnostic is lost, and cleanup remains unverified.
		require.Equal(t, branch.Failed, result.Disposition)
		require.Contains(t, result.Diagnostic.OrEmpty(), "interrupt refused")
		require.Contains(t, result.Diagnostic.OrEmpty(), "read failed")
		require.True(t, result.Retained)
	})
}
