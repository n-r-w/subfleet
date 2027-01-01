//go:build !integration

package execution

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestManagedChatTurnSettlementNotifiesQuotaBeforeAdoptingFollowing verifies managed chat turn settlement
// emits the committed turn's frozen launch identity before adopting a queued follow-up record.
func TestManagedChatTurnSettlementNotifiesQuotaBeforeAdoptingFollowing(t *testing.T) {
	t.Parallel()
	// Arrange a managed chat actor whose committed settlement also adopts a queued follow-up launch.
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	live := newPublisher(t)
	signals := NewMockChatSignals(ctrl)
	notifier := NewMockQuotaTurnNotifier(ctrl)

	svc := New(nil, nil, nil, nil, nil, live, nil)
	svc.ConfigureQuotaNotifier(notifier)
	suggestions := NewMockSuggestionInvalidator(ctrl)
	svc.ConfigureSuggestions(suggestions)
	suggestions.EXPECT().Invalidate("chat-1")
	svc.managed.services.Store = store
	svc.managed.services.Signals = signals

	settledLaunch := PreparedLaunch{
		Driver:           driver.CodexAppServer,
		HandlerID:        "codex-1",
		InstalledVersion: "0.179.0",
		Snapshot:         []byte(`{"env":{"CODEX_HOME":"/work/settled"}}`),
		ManagedAgent:     "",
	}
	followingLaunch := PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        "agy-1",
		InstalledVersion: "1.6.6",
		Snapshot:         []byte(`{"env":{"GEMINI_CLI_HOME":"/work/next"}}`),
		ManagedAgent:     "",
	}

	var current ManagedRecord
	current.State.ID = "chat-1"
	current.State.Epoch = 3
	current.Prepared = settledLaunch

	var following ManagedRecord
	following.State.ID = "chat-1"
	following.State.Epoch = 3
	following.Prepared = followingLaunch
	following.State.Version.AttemptID = 2

	var actor chatActor
	actor.id = "chat-1"
	actor.epoch = 3
	actor.manager = svc
	actor.record = current
	actor.openBlocks = map[string]struct{}{"b1": {}}

	var preparedAtNotification PreparedLaunch
	notifier.EXPECT().
		NotifyTurnSettled(settledLaunch.Driver, settledLaunch.Snapshot).
		Do(func(_ driver.Kind, _ []byte) {
			preparedAtNotification = actor.record.Prepared
		}).
		Times(1)
	store.EXPECT().
		ChangeChat(t.Context(), "chat-1", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			change, err := decide(current)
			require.NoError(t, err)
			require.Equal(t, chat.Done, change.FinishInput)
			return decidedResult(current, change, chat.Receipt{}), nil
		})

	// Act by applying the committed turn settlement with a queued follow-up record.
	err := actor.apply(t.Context(), func(r ManagedRecord) (ManagedChange, error) {
		var change ManagedChange
		change.Record = r
		change.FinishInput = chat.Done
		change.Following = mo.Some(following)
		return change, nil
	})

	// Assert the settled turn's launch was notified before Following replaced actor.record.
	require.NoError(t, err)
	require.Equal(t, settledLaunch, preparedAtNotification)
	require.Equal(t, followingLaunch, actor.record.Prepared)
	require.Empty(t, actor.openBlocks)
}

// TestManagedChatNonSettlingAndFailedCommitsSkipQuotaNotification verifies quota notifications are withheld
// for metadata-only commits and failed durable commits.
func TestManagedChatNonSettlingAndFailedCommitsSkipQuotaNotification(t *testing.T) {
	t.Parallel()
	// Arrange a managed chat actor wired to a strict quota notifier expecting zero calls.
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	live := newPublisher(t)
	signals := NewMockChatSignals(ctrl)
	notifier := NewMockQuotaTurnNotifier(ctrl)

	svc := New(nil, nil, nil, nil, nil, live, nil)
	svc.ConfigureQuotaNotifier(notifier)
	svc.managed.services.Store = store
	svc.managed.services.Signals = signals

	var current ManagedRecord
	current.State.ID = "chat-2"
	current.State.Epoch = 1
	current.Prepared = PreparedLaunch{
		Driver:           driver.CodexAppServer,
		HandlerID:        "codex-1",
		InstalledVersion: "0.179.0",
		Snapshot:         []byte(`{"env":{}}`),
		ManagedAgent:     "",
	}

	var actor chatActor
	actor.id = "chat-2"
	actor.epoch = 1
	actor.manager = svc
	actor.record = current

	commitErr := errors.New("sqlite write failed")
	signals.EXPECT().PublishChatFault(gomock.Any()).Times(1)
	gomock.InOrder(
		store.EXPECT().
			ChangeChat(t.Context(), "chat-2", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
			DoAndReturn(func(
				_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
			) (ChangeResult, error) {
				c, err := decide(current)
				require.NoError(t, err)
				return decidedResult(current, c, chat.Receipt{}), nil
			}),
		store.EXPECT().
			ChangeChat(t.Context(), "chat-2", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
			DoAndReturn(func(
				_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
			) (ChangeResult, error) {
				c, err := decide(current)
				require.NoError(t, err)
				return decidedResult(current, c, chat.Receipt{}), commitErr
			}),
	)

	// Act with a metadata-only commit followed by a failing settlement commit.
	metaErr := actor.apply(t.Context(), func(r ManagedRecord) (ManagedChange, error) {
		var change ManagedChange
		change.Record = r
		change.Title = "Updated title"
		return change, nil
	})
	failErr := actor.apply(t.Context(), func(r ManagedRecord) (ManagedChange, error) {
		var change ManagedChange
		change.Record = r
		change.FinishInput = chat.Done
		return change, nil
	})

	// Assert metadata commits succeed and failed commits return their cause without notifying quota.
	require.NoError(t, metaErr)
	require.ErrorIs(t, failErr, commitErr)
}

// TestDelegatedTurnSettlementNotifiesQuotaAfterCommit verifies delegated actors notify quota on committed
// settling updates (single or batched) and stay silent on non-settling or failed commits.
func TestDelegatedTurnSettlementNotifiesQuotaAfterCommit(t *testing.T) {
	t.Parallel()
	// Arrange a delegated actor with a frozen launch identity and a strict quota notifier.
	ctrl := gomock.NewController(t)
	var view delegation.View
	view.ID = "sess-1"
	view.Status = execution.Running
	a, repo, _ := newFaultActor(t, view)
	notifier := NewMockQuotaTurnNotifier(ctrl)
	a.manager.ConfigureQuotaNotifier(notifier)
	a.saved.Prepared = PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        "acp-agy",
		InstalledVersion: "1.6.6",
		Snapshot:         []byte(`{"profile":"antigravity"}`),
		ManagedAgent:     "",
	}

	outputUpdate := a.update(execution.Output)
	settledUpdate := a.update(execution.TurnFinished)
	settledUpdate.View.Status = execution.Idle
	settledUpdate.View.Outcome = mo.Some(execution.Completed)

	// Act with a non-settling commit, a fenced commit, and a batched settling commit.
	commitErr := errors.New("disk full")
	gomock.InOrder(
		repo.EXPECT().CommitTurn(t.Context(), gomock.Any()).Return(int64(1), nil),
		repo.EXPECT().CommitTurn(t.Context(), gomock.Any()).Return(int64(0), branch.ErrFenced),
		repo.EXPECT().CommitTurn(t.Context(), gomock.Any(), gomock.Any()).Return(int64(2), nil),
		notifier.EXPECT().NotifyTurnSettled(a.saved.Prepared.Driver, a.saved.Prepared.Snapshot).Times(1),
		repo.EXPECT().CommitTurn(t.Context(), gomock.Any()).Return(int64(3), nil),
		notifier.EXPECT().NotifyTurnSettled(a.saved.Prepared.Driver, a.saved.Prepared.Snapshot).Times(1),
		repo.EXPECT().CommitTurn(t.Context(), gomock.Any()).Return(int64(0), commitErr),
	)

	require.NoError(t, a.commit(t.Context(), outputUpdate))
	require.ErrorIs(t, a.commit(t.Context(), settledUpdate), branch.ErrFenced)
	require.NoError(t, a.commit(t.Context(), outputUpdate, settledUpdate))
	require.NoError(t, a.commit(t.Context(), settledUpdate))
	faults := expectFault(t, a)
	require.ErrorIs(t, a.commit(t.Context(), settledUpdate), commitErr)

	// Assert the storage failure published its fault while quota saw only the two durable settlements.
	require.NotEmpty(t, <-faults)
}
