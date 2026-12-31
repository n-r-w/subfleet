//go:build !integration

package status

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestWaitDeadlineKeepsTimelyBatch checks that mandatory reads classify inactive targets even after expiry.
func TestWaitDeadlineKeepsTimelyBatch(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"mixed", "inactive", "unknown"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// Arrange a classification that finishes after a very short timeout.
				ctrl := gomock.NewController(t)
				repo := NewMockSessionReader(ctrl)
				live := NewMockLiveObserver(ctrl)
				svc := New(repo, NewMockDeliveryClaimer(ctrl), live, nil, time.Now)
				finished := waitView("sf-1", true)
				sibling := waitView("sf-2", name == "inactive")
				live.EXPECT().SubscribeChanges().Return(make(chan struct{}))
				live.EXPECT().WriteFault(gomock.Any()).Return(delegation.View{}, false).Times(2)
				repo.EXPECT().ReadSessions(t.Context(), "owner", "").DoAndReturn(
					func(_ context.Context, _, _ string) ([]delegation.View, error) {
						time.Sleep(2 * time.Nanosecond)
						return []delegation.View{finished, sibling}, nil
					},
				)
				ids := []string{"sf-2", "sf-1", "sf-2"}
				if name == "unknown" {
					ids = append(ids, "sf-missing")
				}

				// Act without giving the observation context time to claim either turn.
				result, err := svc.Wait(t.Context(), "owner", mcp.WaitRequest{
					LocalIDs: ids,
					Timeout:  time.Nanosecond,
				}, nil)

				// Assert classification is complete even though no results can be claimed.
				switch name {
				case "unknown":
					rejection, ok := errors.AsType[delegation.RejectionError](err)
					require.True(t, ok)
					require.Equal(t, delegation.UnknownSession, rejection.Reason())
				case "inactive":
					require.NoError(t, err)
					require.False(t, result.TimedOut)
					require.Empty(t, result.Results)
					require.Equal(t, []string{"sf-2", "sf-1"}, result.InactiveLocalIDs)
				default:
					require.NoError(t, err)
					require.True(t, result.TimedOut)
					require.Empty(t, result.Results)
					require.Equal(t, []string{"sf-1"}, result.InactiveLocalIDs)
				}
			})
		})
	}
}

// waitView builds an owned session that has either a running or delivered turn.
func waitView(id string, delivered bool) delegation.View {
	state := execution.Reserve(id).BeginTurn()
	if delivered {
		state = state.Settle(execution.Settlement{})
	}
	return delegation.View{
		State:              state,
		ResultAttempt:      mo.Some[int64](1),
		Delivered:          delivered,
		CandidateDelivered: delivered,
		LocalID:            id,
		Agent:              "worker",
		Description:        "test",
	}
}

// TestWaitPreservesReadErrors checks that parent cancellation and storage failure are not timeouts.
func TestWaitPreservesReadErrors(t *testing.T) {
	t.Parallel()
	for _, parentCancel := range []bool{false, true} {
		name := "storage"
		if parentCancel {
			name = "parent"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange a read that either cancels the caller or fails with a storage cause.
			ctrl := gomock.NewController(t)
			repo := NewMockSessionReader(ctrl)
			live := NewMockLiveObserver(ctrl)
			live.EXPECT().SubscribeChanges().Return(make(chan struct{}))
			svc := New(repo, NewMockDeliveryClaimer(ctrl), live, nil, time.Now)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cause := errors.New("original SQLite read failure")
			repo.EXPECT().
				ReadSessions(gomock.Any(), "owner", "").
				DoAndReturn(func(readCtx context.Context, _, _ string) ([]delegation.View, error) {
					if parentCancel {
						cancel()
						<-readCtx.Done()
						return nil, readCtx.Err()
					}
					return nil, cause
				})
			// Act on the owned batch.
			_, err := svc.Wait(
				ctx,
				"owner",
				mcp.WaitRequest{
					LocalIDs: []string{"sf-1"},
					Timeout:  time.Second,
				},
				nil,
			)
			// Assert the specific caller or storage error is preserved.
			if parentCancel {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.ErrorIs(t, err, cause)
			}
		})
	}
}

// TestWaitProgress ignores rereads of a failed turn but reports new output and a live write fault.
func TestWaitProgress(t *testing.T) {
	t.Parallel()
	// Arrange a failed turn and a running peer whose output advances only on the third read.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionReader(ctrl)
	live, notify, publishFault := newLiveObserverMock(ctrl)
	claimer := NewMockDeliveryClaimer(ctrl)
	claimer.EXPECT().ClaimDeliveries(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	svc := New(repo, claimer, live, nil, time.Now)
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-8",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  4,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      4,
		HasRuntime:   true,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	running := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-2",
		Agent:       "worker",
		Description: "test",
	}
	failed := running
	failed.ID, failed.LocalID = "sf-7", "sf-1"
	failed.Status, failed.Outcome = execution.Error, mo.Some(execution.Failed)
	failed.HasRuntime = false
	failed.Delivered = true
	writeErr := errors.New("write failed")
	var read int
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "").DoAndReturn(
		func(_ context.Context, _, _ string) ([]delegation.View, error) {
			read++
			// Each read reconstructs the same persisted failure with a fresh cause.
			failed.Failure = mo.Some(execution.FailureError{
				Code:           "turn_failed",
				Cause:          errors.New("refused"),
				Uncertain:      false,
				MayHaveEffects: false,
			})
			switch read {
			case 1:
				notify()
			case 2:
				notify()
			case 3:
				running.LastSeq++
				notify()
			case 4:
				fault := running
				fault.Status, fault.Outcome = execution.Error, mo.Some(execution.Failed)
				fault.Failure = mo.Some(execution.FailureError{
					Code:           "storage_write_failed",
					Cause:          writeErr,
					Uncertain:      false,
					MayHaveEffects: false,
				})
				publishFault(fault)
			}
			return []delegation.View{failed, running}, nil
		},
	).Times(4)
	// Act on each wake until the write fault settles the second task without a new commit.
	type update struct{ read, settled int }
	var updates []update
	result, err := svc.Wait(t.Context(), "owner", mcp.WaitRequest{
		LocalIDs: []string{"sf-1", "sf-2"},
		Timeout:  time.Second,
	}, func(_ context.Context, progress mcp.WaitProgress) {
		require.Equal(t, 1, progress.Total)
		updates = append(updates, update{
			read:    read,
			settled: progress.Settled,
		})
	})
	// Assert only the initial snapshot, output and fault prompted updates, with both causes intact.
	require.NoError(t, err)
	require.Equal(t, []update{{read: 1, settled: 0}, {read: 3, settled: 0}, {read: 4, settled: 1}}, updates)
	require.False(t, result.TimedOut)
	require.Equal(t, []string{"sf-1"}, result.InactiveLocalIDs)
	require.Len(t, result.Results, 1)
	require.ErrorIs(t, result.Results[0].Failure.MustGet(), writeErr)
}

// TestWaitPreservesCommittedFailure checks that a later session fault does not replace the turn result.
func TestWaitPreservesCommittedFailure(t *testing.T) {
	t.Parallel()
	// Arrange a committed failed turn and a live error overlay for a later write.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionReader(ctrl)
	live := NewMockLiveObserver(ctrl)
	claimer := NewMockDeliveryClaimer(ctrl)
	claimer.EXPECT().ClaimDeliveries(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	svc := New(repo, claimer, live, nil, time.Now)
	turnFailure := execution.FailureError{
		Code:           "turn_failed",
		Cause:          errors.New("original failure"),
		Uncertain:      false,
		MayHaveEffects: false,
	}
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Idle,
		Version: execution.Version{
			Revision:  7,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      7,
		HasRuntime:   false,
		Outcome:      mo.Some(execution.Failed),
		Response:     mo.None[string](),
		Failure:      mo.Some(turnFailure),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	view := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
	}
	view.ResultAttempt = mo.Some[int64](1)
	fault := view
	fault.Status = execution.Error
	fault.Failure = mo.Some(
		execution.FailureError{
			Code:           "storage_write_failed",
			Cause:          errors.New("later exit fault"),
			Uncertain:      false,
			MayHaveEffects: false,
		},
	)
	live.EXPECT().SubscribeChanges().Return(make(chan struct{}))
	live.EXPECT().WriteFault("sf-7").Return(fault, true).Times(2)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "").Return([]delegation.View{view}, nil)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "sf-1").Return([]delegation.View{view}, nil)
	// Act through both owner-facing reads.
	result, err := svc.Wait(
		t.Context(),
		"owner",
		mcp.WaitRequest{
			LocalIDs: []string{"sf-1"},
			Timeout:  time.Second,
		},
		nil,
	)
	require.NoError(t, err)
	status, err := svc.Status(t.Context(), "owner", "sf-1")
	require.NoError(t, err)
	// Assert the wait result stays committed while status retains the live fault.
	require.Equal(t, []delegation.View{view}, result.Results)
	require.Equal(t, []delegation.View{fault}, status)
}

// TestWaitRereadsAfterNewerExitWriteFault exercises a live fault arriving during an older snapshot read.
func TestWaitRereadsAfterNewerExitWriteFault(t *testing.T) {
	t.Parallel()
	// Arrange an older running snapshot, a committed settlement, and a later exit write fault.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionReader(ctrl)
	live, notify, publishFault := newLiveObserverMock(ctrl)
	claimer := NewMockDeliveryClaimer(ctrl)
	claimer.EXPECT().ClaimDeliveries(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	svc := New(repo, claimer, live, nil, time.Now)
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  6,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      6,
		HasRuntime:   false,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	running := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
	}
	settled := running
	settled.Status = execution.Idle
	settled.Version.Revision++
	settled.LastSeq++
	settled.Outcome = mo.Some(execution.Failed)
	settled.ResultAttempt = mo.Some[int64](1)
	settled.Failure = mo.Some(
		execution.FailureError{
			Code:           "turn_failed",
			Cause:          errors.New("original failure"),
			Uncertain:      false,
			MayHaveEffects: false,
		},
	)
	fault := settled
	fault.Status = execution.Error
	fault.Failure = mo.Some(
		execution.FailureError{
			Code:           "storage_write_failed",
			Cause:          errors.New("exit write failed\noriginal failure"),
			Uncertain:      false,
			MayHaveEffects: false,
		},
	)
	gomock.InOrder(
		repo.EXPECT().
			ReadSessions(gomock.Any(), "owner", "").
			DoAndReturn(func(_ context.Context, _, _ string) ([]delegation.View, error) {
				// Publish both changes while the earlier running snapshot is already selected.
				notify()
				publishFault(fault)
				return []delegation.View{running}, nil
			}),
		repo.EXPECT().ReadSessions(gomock.Any(), "owner", "").Return([]delegation.View{settled}, nil),
	)
	// Act through wait with both notifications arriving during the first read.
	result, err := svc.Wait(
		t.Context(),
		"owner",
		mcp.WaitRequest{
			LocalIDs: []string{"sf-1"},
			Timeout:  time.Second,
		},
		nil,
	)
	// Assert the subscribed wake led to the committed result, not the later session diagnostic.
	require.NoError(t, err)
	require.False(t, result.TimedOut)
	require.Equal(t, []delegation.View{settled}, result.Results)
}

// TestWaitRejectsUnknownSession checks that Wait returns UnknownSession when any requested ID is missing.
func TestWaitRejectsUnknownSession(t *testing.T) {
	t.Parallel()
	// Arrange an owner with one known session and a wait request referencing an unknown ID.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionReader(ctrl)
	live := NewMockLiveObserver(ctrl)
	svc := New(repo, NewMockDeliveryClaimer(ctrl), live, nil, time.Now)
	live.EXPECT().SubscribeChanges().Return(make(chan struct{}))
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "").Return(nil, nil)

	// Act by waiting on the unknown session ID.
	_, err := svc.Wait(
		t.Context(),
		"owner",
		mcp.WaitRequest{
			LocalIDs: []string{"sf-missing"},
			Timeout:  time.Second,
		},
		nil,
	)

	// Assert UnknownSession is returned with the missing ID in the cause.
	require.Error(t, err)
	require.Equal(t, delegation.UnknownSession.WithCause(errors.Unwrap(err)), err)
	require.ErrorContains(t, err, "sf-missing")
}

// TestWaitStopsOnShutdown checks that Wait returns errClosing when the session service shuts down.
func TestWaitStopsOnShutdown(t *testing.T) {
	t.Parallel()
	// Arrange a running session and a closed shutdown channel.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionReader(ctrl)
	live := NewMockLiveObserver(ctrl)
	shutdown := make(chan struct{})
	svc := New(repo, NewMockDeliveryClaimer(ctrl), live, shutdown, time.Now)
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Running,
		Version: execution.Version{
			Revision:  1,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      1,
		HasRuntime:   true,
		Outcome:      mo.None[execution.Outcome](),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	running := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
	}
	close(shutdown)
	live.EXPECT().SubscribeChanges().Return(make(chan struct{}))
	live.EXPECT().WriteFault("sf-7").Return(delegation.View{}, false)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "").Return([]delegation.View{running}, nil)

	// Act while shutdown is already signaled.
	_, err := svc.Wait(
		t.Context(),
		"owner",
		mcp.WaitRequest{
			LocalIDs: []string{"sf-1"},
			Timeout:  time.Second,
		},
		nil,
	)

	// Assert Wait terminates with errClosing.
	require.ErrorIs(t, err, errClosing)
}

// TestWaitRefreshesAfterContentionAtDeadline checks that a losing wait still classifies the fresh snapshot.
func TestWaitRefreshesAfterContentionAtDeadline(t *testing.T) {
	t.Parallel()
	for _, siblingSettled := range []bool{false, true} {
		name := "new candidate after deadline"
		if siblingSettled {
			name = "all inactive after deadline"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// Arrange a claim that loses as the observation deadline expires.
				ctrl := gomock.NewController(t)
				repo := NewMockSessionReader(ctrl)
				claimer := NewMockDeliveryClaimer(ctrl)
				live := NewMockLiveObserver(ctrl)
				svc := New(repo, claimer, live, nil, time.Now)
				first, next := waitView("sf-1", true), waitView("sf-2", false)
				first.Delivered = false
				first.CandidateDelivered = false
				live.EXPECT().SubscribeChanges().Return(make(chan struct{})).Times(2)
				live.EXPECT().WriteFault(gomock.Any()).Return(delegation.View{}, false).Times(4)
				gomock.InOrder(
					repo.EXPECT().ReadSessions(t.Context(), "owner", "").Return([]delegation.View{first, next}, nil),
					claimer.EXPECT().ClaimDeliveries(t.Context(), []DeliveryClaim{
						{SessionID: first.ID, AttemptID: 1},
					}, gomock.Any()).DoAndReturn(func(context.Context, []DeliveryClaim, time.Time) error {
						time.Sleep(2 * time.Second)
						return ErrClaimContended
					}),
					repo.EXPECT().ReadSessions(t.Context(), "owner", "").DoAndReturn(
						func(context.Context, string, string) ([]delegation.View, error) {
							first := waitView("sf-1", true)
							next := waitView("sf-2", true)
							next.Delivered = siblingSettled
							return []delegation.View{first, next}, nil
						},
					),
				)

				// Act when both targets are active but only the first is initially claimable.
				result, err := svc.Wait(t.Context(), "owner", mcp.WaitRequest{
					LocalIDs: []string{"sf-2", "sf-1"},
					Timeout:  time.Second,
				}, nil)

				// Assert the fresh inactive list is returned without a post-deadline second claim.
				require.NoError(t, err)
				require.Empty(t, result.Results)
				if siblingSettled {
					require.False(t, result.TimedOut)
					require.Equal(t, []string{"sf-2", "sf-1"}, result.InactiveLocalIDs)
				} else {
					require.True(t, result.TimedOut)
					require.Equal(t, []string{"sf-1"}, result.InactiveLocalIDs)
				}
			})
		})
	}
}

// newLiveObserverMock exposes controllable notifications and write fault overlays to status tests.
func newLiveObserverMock(ctrl *gomock.Controller) (*MockLiveObserver, func(), func(delegation.View)) {
	live := NewMockLiveObserver(ctrl)
	var mu sync.Mutex
	wake := make(chan struct{})
	faults := make(map[string]delegation.View)
	live.EXPECT().SubscribeChanges().DoAndReturn(func() <-chan struct{} {
		mu.Lock()
		defer mu.Unlock()
		return wake
	}).AnyTimes()
	live.EXPECT().WriteFault(gomock.Any()).DoAndReturn(func(sessionID string) (delegation.View, bool) {
		mu.Lock()
		defer mu.Unlock()
		fault, ok := faults[sessionID]
		return fault, ok
	}).AnyTimes()
	notify := func() {
		mu.Lock()
		close(wake)
		wake = make(chan struct{})
		mu.Unlock()
	}
	publishFault := func(fault delegation.View) {
		mu.Lock()
		faults[fault.ID] = fault
		close(wake)
		wake = make(chan struct{})
		mu.Unlock()
	}
	return live, notify, publishFault
}
