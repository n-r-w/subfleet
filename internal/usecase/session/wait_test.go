//go:build !integration

package session

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestWaitDeadlineKeepsTimelyBatch checks all-mode partial results and any-mode expiry.
func TestWaitDeadlineKeepsTimelyBatch(t *testing.T) {
	t.Parallel()
	for _, anyMode := range []bool{false, true} {
		name := "all"
		if anyMode {
			name = "any"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// Arrange a timely snapshot and a final read spanning expiry.
				repo := NewMockSessionRepository(gomock.NewController(t))
				svc := New(repo, nil, nil, nil, nil)
				first := state.View{
					ID:          "sf-7",
					LocalID:     "sf-1",
					Agent:       "worker",
					Description: "test",
					Status:      state.Starting,
					LastSeq:     3,
					HasRuntime:  false,
					Outcome:     mo.None[state.Outcome](),
					Response:    mo.None[string](),
					Failure:     mo.None[state.FailureError](),
				}
				late := first
				late.ID, late.LocalID = "sf-8", "sf-2"
				complete := func(view state.View) state.View { view.Outcome = mo.Some(state.Completed); return view }
				if !anyMode {
					first = complete(first)
				}
				ctx := t.Context()
				repo.EXPECT().
					OrchestratorID(gomock.Any(), tokenVerifier("token"), mo.None[string]()).
					Return("owner", nil).
					Times(2)
				gomock.InOrder(
					repo.EXPECT().ReadSessions(gomock.Any(), "owner", "").Return([]state.View{first, late}, nil),
					repo.EXPECT().
						ReadSessions(gomock.Any(), "owner", "").
						DoAndReturn(func(ctx context.Context, _, _ string) ([]state.View, error) {
							// In any mode, simulate a read returning data despite the expired context.
							if anyMode {
								time.Sleep(2 * time.Second)
								return []state.View{complete(first), complete(late)}, nil
							}
							select {
							case <-ctx.Done():
								return nil, ctx.Err()
							case <-time.After(2 * time.Second):
								return []state.View{complete(first), complete(late)}, nil
							}
						}),
					repo.EXPECT().
						ReadSessions(gomock.Any(), "owner", "").
						Return([]state.View{complete(first), complete(late)}, nil),
				)
				go func() { time.Sleep(time.Millisecond); svc.notify("sf-1") }()
				request := mcp.WaitRequest{
					Credentials: testCredentials("token"),
					LocalIDs:    []string{"sf-1", "sf-2"},
					Any:         anyMode,
					Timeout:     time.Second,
				}
				// Act before the final snapshot is available, then observe with a fresh wait.
				start := time.Now()
				result, err := svc.Wait(ctx, request, nil)
				require.NoError(t, err)
				// Assert the observation deadline retains only the timely subset and does not change subsequent results.
				require.True(t, result.TimedOut)
				if anyMode {
					require.Empty(t, result.Results)
				} else {
					require.Equal(t, []state.View{first}, result.Results)
					require.Equal(t, request.Timeout, time.Since(start))
				}
				fresh, err := svc.Wait(ctx, request, nil)
				require.NoError(t, err)
				require.False(t, fresh.TimedOut)
				require.Len(t, fresh.Results, 2)
			})
		})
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
			repo := NewMockSessionRepository(gomock.NewController(t))
			svc := New(repo, nil, nil, nil, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cause := errors.New("original SQLite read failure")
			repo.EXPECT().OrchestratorID(gomock.Any(), tokenVerifier("token"), mo.None[string]()).Return("owner", nil)
			repo.EXPECT().
				ReadSessions(gomock.Any(), "owner", "").
				DoAndReturn(func(readCtx context.Context, _, _ string) ([]state.View, error) {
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
				mcp.WaitRequest{
					Credentials: testCredentials("token"),
					LocalIDs:    []string{"sf-1"},
					Any:         false,
					Timeout:     time.Second,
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
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	running := state.View{
		ID:          "sf-8",
		LocalID:     "sf-2",
		Agent:       "worker",
		Description: "test",
		Status:      state.Running,
		LastSeq:     4,
		HasRuntime:  true,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	}
	failed := running
	failed.ID, failed.LocalID = "sf-7", "sf-1"
	failed.Status, failed.Outcome = state.Error, mo.Some(state.Failed)
	failed.HasRuntime = false
	writeErr := errors.New("write failed")
	var read int
	repo.EXPECT().OrchestratorID(gomock.Any(), tokenVerifier("token"), mo.None[string]()).Return("owner", nil)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "").DoAndReturn(
		func(_ context.Context, _, _ string) ([]state.View, error) {
			read++
			// Each read reconstructs the same persisted failure with a fresh cause.
			failed.Failure = mo.Some(state.FailureError{
				Code:           "turn_failed",
				Cause:          errors.New("refused"),
				Uncertain:      false,
				MayHaveEffects: false,
			})
			switch read {
			case 1:
				svc.notify("sf-9")
			case 2:
				svc.notify(running.ID)
			case 3:
				running.LastSeq++
				svc.notify("sf-9")
			case 4:
				fault := running
				fault.Status, fault.Outcome = state.Error, mo.Some(state.Failed)
				fault.Failure = mo.Some(state.FailureError{
					Code:           "storage_write_failed",
					Cause:          writeErr,
					Uncertain:      false,
					MayHaveEffects: false,
				})
				svc.publishFault(fault)
			}
			return []state.View{failed, running}, nil
		},
	).Times(4)
	// Act on each wake until the write fault settles the second task without a new commit.
	type update struct{ read, settled int }
	var updates []update
	result, err := svc.Wait(t.Context(), mcp.WaitRequest{
		Credentials: testCredentials("token"),
		LocalIDs:    []string{"sf-1", "sf-2"},
		Any:         false,
		Timeout:     time.Second,
	}, func(_ context.Context, progress mcp.WaitProgress) {
		require.Equal(t, 2, progress.Total)
		updates = append(updates, update{
			read:    read,
			settled: progress.Settled,
		})
	})
	// Assert only the initial snapshot, output and fault prompted updates, with both causes intact.
	require.NoError(t, err)
	require.Equal(t, []update{{read: 1, settled: 1}, {read: 3, settled: 1}, {read: 4, settled: 2}}, updates)
	require.False(t, result.TimedOut)
	require.Len(t, result.Results, 2)
	require.ErrorIs(t, result.Results[0].Failure.MustGet(), failed.Failure.MustGet().Cause)
	require.ErrorIs(t, result.Results[1].Failure.MustGet(), writeErr)
}

// TestWaitPreservesCommittedFailure checks that a later session fault does not replace the turn result.
func TestWaitPreservesCommittedFailure(t *testing.T) {
	t.Parallel()
	// Arrange a committed failed turn and a live error overlay for a later write.
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	turnFailure := state.FailureError{
		Code:           "turn_failed",
		Cause:          errors.New("original failure"),
		Uncertain:      false,
		MayHaveEffects: false,
	}
	view := state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
		Status:      state.Idle,
		LastSeq:     7,
		HasRuntime:  false,
		Outcome:     mo.Some(state.Failed),
		Response:    mo.None[string](),
		Failure:     mo.Some(turnFailure),
	}
	fault := view
	fault.Status = state.Error
	fault.Failure = mo.Some(
		state.FailureError{
			Code:           "storage_write_failed",
			Cause:          errors.New("later exit fault"),
			Uncertain:      false,
			MayHaveEffects: false,
		},
	)
	svc.publishFault(fault)
	repo.EXPECT().OrchestratorID(gomock.Any(), tokenVerifier("token"), mo.None[string]()).Return("owner", nil).Times(2)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "").Return([]state.View{view}, nil)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "sf-1").Return([]state.View{view}, nil)
	// Act through both owner-facing reads.
	result, err := svc.Wait(
		t.Context(),
		mcp.WaitRequest{
			Credentials: testCredentials("token"),
			LocalIDs:    []string{"sf-1"},
			Any:         false,
			Timeout:     time.Second,
		},
		nil,
	)
	require.NoError(t, err)
	status, err := svc.Status(t.Context(), testCredentials("token"), "sf-1")
	require.NoError(t, err)
	// Assert the wait result stays committed while status retains the live fault.
	require.Equal(t, []state.View{view}, result.Results)
	require.Equal(t, []state.View{fault}, status)
}

// TestWaitRereadsAfterNewerExitWriteFault exercises a live fault arriving during an older snapshot read.
func TestWaitRereadsAfterNewerExitWriteFault(t *testing.T) {
	t.Parallel()
	// Arrange an older running snapshot, a committed settlement, and a later exit write fault.
	repo := NewMockSessionRepository(gomock.NewController(t))
	svc := New(repo, nil, nil, nil, nil)
	running := state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
		Status:      state.Running,
		LastSeq:     6,
		HasRuntime:  false,
		Outcome:     mo.None[state.Outcome](),
		Response:    mo.None[string](),
		Failure:     mo.None[state.FailureError](),
	}
	settled := running
	settled.Status = state.Idle
	settled.LastSeq++
	settled.Outcome = mo.Some(state.Failed)
	settled.Failure = mo.Some(
		state.FailureError{
			Code:           "turn_failed",
			Cause:          errors.New("original failure"),
			Uncertain:      false,
			MayHaveEffects: false,
		},
	)
	fault := settled
	fault.Status = state.Error
	fault.Failure = mo.Some(
		state.FailureError{
			Code:           "storage_write_failed",
			Cause:          errors.New("exit write failed\noriginal failure"),
			Uncertain:      false,
			MayHaveEffects: false,
		},
	)
	repo.EXPECT().OrchestratorID(gomock.Any(), tokenVerifier("token"), mo.None[string]()).Return("owner", nil)
	gomock.InOrder(
		repo.EXPECT().
			ReadSessions(gomock.Any(), "owner", "").
			DoAndReturn(func(_ context.Context, _, _ string) ([]state.View, error) {
				// Publish both changes while the earlier running snapshot is already selected.
				svc.notify(running.ID)
				svc.publishFault(fault)
				return []state.View{running}, nil
			}),
		repo.EXPECT().ReadSessions(gomock.Any(), "owner", "").Return([]state.View{settled}, nil),
	)
	// Act through wait with both notifications arriving during the first read.
	result, err := svc.Wait(
		t.Context(),
		mcp.WaitRequest{
			Credentials: testCredentials("token"),
			LocalIDs:    []string{"sf-1"},
			Any:         false,
			Timeout:     time.Second,
		},
		nil,
	)
	// Assert the subscribed wake led to the committed result, not the later session diagnostic.
	require.NoError(t, err)
	require.False(t, result.TimedOut)
	require.Equal(t, []state.View{settled}, result.Results)
}
