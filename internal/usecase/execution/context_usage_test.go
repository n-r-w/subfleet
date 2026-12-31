//go:build !integration

package execution

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestDelegatedContextUsageLifecycle verifies persistence, normalization, deduplication, and non-fatal errors.
func TestDelegatedContextUsageLifecycle(t *testing.T) {
	t.Parallel()
	// Arrange a running delegated actor with strict repository and live publisher mocks.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionRepository(ctrl)
	live := NewMockLivePublisher(ctrl)
	view := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.Some(int64(1)),
		State:              execution.Reserve("sf-ctx").BeginTurn(),
		LocalID:            "sf-1",
		Agent:              "worker",
		Description:        "context usage",
	}
	a := newActor(New(repo, nil, nil, nil, nil, live, nil), view)
	a.epoch = 3

	// Act on clear before any reported usage, and assert no repository write or wake occurs.
	a.applyEvent(t.Context(), NewContextUsageEvent(a.epoch, mo.None[execution.ContextUsage]()))
	require.True(t, a.view.ContextUsage.IsNone())

	// Act on valid, zero, and overfull snapshots; assert each distinct snapshot persists and wakes subscribers.
	valid := execution.ContextUsage{
		UsedTokens:  mo.Some(int64(42000)),
		LimitTokens: 100000,
	}
	zero := execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 100000,
	}
	overfull := execution.ContextUsage{
		UsedTokens:  mo.Some(int64(110000)),
		LimitTokens: 100000,
	}
	for _, snap := range []execution.ContextUsage{valid, zero, overfull} {
		expected := mo.Some(snap)
		repo.EXPECT().UpdateSessionContextUsage(gomock.Any(), view.ID, expected).Return(nil)
		live.EXPECT().ExecutionCommitted(view.ID)
		a.applyEvent(t.Context(), NewContextUsageEvent(a.epoch, expected))
		require.Equal(t, expected, a.view.ContextUsage)
	}

	// Act with duplicate and invalid snapshots; assert no repository write or wake occurs.
	for _, ignored := range []mo.Option[execution.ContextUsage]{
		mo.Some(overfull),
		mo.Some(execution.ContextUsage{
			UsedTokens:  mo.Some(int64(-1)),
			LimitTokens: 100000,
		}),
		mo.Some(execution.ContextUsage{
			UsedTokens:  mo.Some(int64(10)),
			LimitTokens: 0,
		}),
		mo.Some(execution.ContextUsage{
			UsedTokens:  mo.None[int64](),
			LimitTokens: -10,
		}),
	} {
		a.applyEvent(t.Context(), NewContextUsageEvent(a.epoch, ignored))
		require.Equal(t, mo.Some(overfull), a.view.ContextUsage)
	}

	// Act with an explicit post-compaction clear; assert delegated usage clears to None and wakes subscribers.
	repo.EXPECT().UpdateSessionContextUsage(gomock.Any(), view.ID, mo.None[execution.ContextUsage]()).Return(nil)
	live.EXPECT().ExecutionCommitted(view.ID)
	a.applyEvent(t.Context(), NewContextUsageEvent(a.epoch, mo.None[execution.ContextUsage]()))
	require.True(t, a.view.ContextUsage.IsNone())

	// Act with a limit-only snapshot (UsedTokens absent) after valid usage; assert it normalizes to None.
	repo.EXPECT().UpdateSessionContextUsage(gomock.Any(), view.ID, mo.Some(valid)).Return(nil)
	live.EXPECT().ExecutionCommitted(view.ID)
	a.applyEvent(t.Context(), NewContextUsageEvent(a.epoch, mo.Some(valid)))
	require.Equal(t, mo.Some(valid), a.view.ContextUsage)

	repo.EXPECT().UpdateSessionContextUsage(gomock.Any(), view.ID, mo.None[execution.ContextUsage]()).Return(nil)
	live.EXPECT().ExecutionCommitted(view.ID)
	a.applyEvent(t.Context(), NewContextUsageEvent(a.epoch, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.None[int64](),
		LimitTokens: 100000,
	})))
	require.True(t, a.view.ContextUsage.IsNone())

	// Act when storage returns an error; assert the error is non-fatal and installs no write fault.
	repo.EXPECT().UpdateSessionContextUsage(gomock.Any(), view.ID, mo.Some(valid)).Return(errors.New("sqlite busy"))
	a.applyEvent(t.Context(), NewContextUsageEvent(a.epoch, mo.Some(valid)))
	require.True(t, a.view.ContextUsage.IsNone())
	require.NoError(t, a.storageFault())
	require.Equal(t, execution.Running, a.view.Status)
}

// TestDelegatedContextUsagePreservedDuringStopDrain verifies final usage updates survive stop draining.
func TestDelegatedContextUsagePreservedDuringStopDrain(t *testing.T) {
	t.Parallel()
	// Arrange a delegated actor undergoing a stop release whose retiring epoch emits a final usage snapshot.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionRepository(ctrl)
	live := NewMockLivePublisher(ctrl)
	view := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.Some(int64(1)),
		State:              execution.Reserve("sf-stop-ctx").BeginTurn(),
		LocalID:            "sf-1",
		Agent:              "worker",
		Description:        "stop drain context usage",
	}
	a := newActor(New(repo, nil, nil, nil, nil, live, nil), view)
	const retiringEpoch uint64 = 4
	a.epoch = 5
	a.saved.Request.Epoch = retiringEpoch
	a.release = &releaseRequest{
		reason:          releaseStop,
		reply:           nil,
		handoff:         nil,
		loss:            nil,
		consumed:        false,
		lateHandle:      nil,
		writeFault:      nil,
		consumeOnCommit: false,
	}
	finalUsage := mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(88000)),
		LimitTokens: 100000,
	})
	ev := NewContextUsageEvent(retiringEpoch, finalUsage)

	// Assert stop observation accepts the retiring epoch's context usage event.
	require.True(t, a.acceptStopObservation(ev))

	// Act by replaying the drained event through applyDrain.
	repo.EXPECT().UpdateSessionContextUsage(gomock.Any(), view.ID, finalUsage).Return(nil)
	live.EXPECT().ExecutionCommitted(view.ID)
	err := a.applyDrain(t.Context(), retiringEpoch, []DriverEvent{ev})

	// Assert the drained snapshot persisted without error.
	require.NoError(t, err)
	require.Equal(t, finalUsage, a.view.ContextUsage)
}
