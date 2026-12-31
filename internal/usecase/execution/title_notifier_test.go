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
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestPublishCommitTriggersInitialTitle verifies publishCommit notifies TitleNotifier only on winning attempts.
func TestPublishCommitTriggersInitialTitle(t *testing.T) {
	t.Parallel()
	// Arrange a managed chat actor with a configured TitleNotifier.
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	live := newPublisher(t)
	notifier := NewMockTitleNotifier(ctrl)

	svc := New(nil, nil, nil, nil, nil, live, nil)
	svc.ConfigureTitleNotifier(notifier)
	svc.managed.services.Store = store

	var current ManagedRecord
	current.State.ID = "chat-1"
	current.State.Epoch = 1

	var actor chatActor
	actor.id = "chat-1"
	actor.epoch = 1
	actor.manager = svc
	actor.record = current
	actor.openBlocks = map[string]struct{}{}

	suggestions := NewMockSuggestionInvalidator(ctrl)
	svc.ConfigureSuggestions(suggestions)
	suggestions.EXPECT().Invalidate("chat-1")
	var winningReceipt chat.Receipt
	winningReceipt.InitialTitleAttempt = 2

	notifier.EXPECT().TriggerInitialTitle("chat-1", int64(2)).Times(1)
	store.EXPECT().
		ChangeChat(t.Context(), "chat-1", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (chat.Receipt, bool, error) {
			_, err := decide(current)
			require.NoError(t, err)
			return winningReceipt, false, nil
		})
	store.EXPECT().
		ChangeChat(t.Context(), "chat-1", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (chat.Receipt, bool, error) {
			_, err := decide(current)
			require.NoError(t, err)
			return chat.Receipt{}, false, nil
		})

	// Act by applying one commit with InitialTitleAttempt=2 and one with InitialTitleAttempt=0.
	firstErr := actor.apply(t.Context(), func(r ManagedRecord) (ManagedChange, error) {
		c := change(r)
		c.FinishInput = chat.Done
		return c, nil
	})
	secondErr := actor.apply(t.Context(), func(r ManagedRecord) (ManagedChange, error) {
		return change(r), nil
	})

	// Assert both commits succeed and TriggerInitialTitle fired only for the winning attempt.
	require.NoError(t, firstErr)
	require.NoError(t, secondErr)
}

// TestActorlessStopTriggersInitialTitle verifies actorless stop commits notify TitleNotifier when fallback wins.
func TestActorlessStopTriggersInitialTitle(t *testing.T) {
	t.Parallel()
	// Arrange a managed stop without a resident actor where ChangeChat promotes an initial fallback title.
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	live := newPublisher(t)
	notifier := NewMockTitleNotifier(ctrl)

	svc := New(nil, nil, nil, nil, nil, live, nil)
	svc.ConfigureTitleNotifier(notifier)
	svc.managed.services.Store = store

	var winningReceipt chat.Receipt
	winningReceipt.InitialTitleAttempt = 1

	suggestions := NewMockSuggestionInvalidator(ctrl)
	svc.ConfigureSuggestions(suggestions)
	suggestions.EXPECT().Invalidate("chat-stop")
	notifier.EXPECT().TriggerInitialTitle("chat-stop", int64(1)).Times(1)
	store.EXPECT().
		ChangeChat(t.Context(), "chat-stop", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (chat.Receipt, bool, error) {
			var record ManagedRecord
			record.State.Status = chat.Working
			record.State.Version.AttemptID = 1
			record.State.Epoch = 1
			_, err := decide(record)
			return winningReceipt, false, err
		})

	// Act by running stopManaged for an actorless chat node.
	var res branch.Result
	var node branch.Node
	node.ID = "chat-stop"
	node.Epoch = 1
	node.Attempt = 1
	err := svc.stopManaged(t.Context(), node, &res, false)

	// Assert stop succeeds and TriggerInitialTitle fired once.
	require.NoError(t, err)
}

// TestCommandChatRenameCancelsTitleOnlyOnNewCommit checks Rename cancellation ignores replays, errors, and sends.
func TestCommandChatRenameCancelsTitleOnlyOnNewCommit(t *testing.T) {
	t.Parallel()
	// Arrange an execution service with a configured TitleNotifier and mocked managed store.
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	live := newPublisher(t)
	notifier := NewMockTitleNotifier(ctrl)

	svc := New(nil, nil, nil, nil, nil, live, nil)
	svc.ConfigureTitleNotifier(notifier)
	svc.managed.services.Store = store

	renameIntent := chat.Intent{
		ID:     "op-rename",
		Kind:   chat.Rename,
		Target: "chat-rename",
		Digest: "d1",
	}
	var renameReceipt chat.Receipt
	renameReceipt.OperationID = "op-rename"
	renameReceipt.TaskID = "chat-rename"

	sendIntent := chat.Intent{
		ID:     "op-send",
		Kind:   chat.Send,
		Target: "chat-rename",
		Digest: "d2",
	}
	var sendReceipt chat.Receipt
	sendReceipt.OperationID = "op-send"
	sendReceipt.TaskID = "chat-rename"
	sendReceipt.Delivery = execution.Dispatching

	// Order CancelTask strictly between the newly committed Rename and the subsequent replay/error/send calls.
	gomock.InOrder(
		store.EXPECT().
			ChangeChat(t.Context(), "chat-rename", mo.Some(renameIntent), mo.None[string](), gomock.Any()).
			Return(renameReceipt, false, nil),
		notifier.EXPECT().CancelTask("chat-rename").Times(1),
		store.EXPECT().
			ChangeChat(t.Context(), "chat-rename", mo.Some(renameIntent), mo.None[string](), gomock.Any()).
			Return(renameReceipt, true, nil),
		store.EXPECT().
			ChangeChat(t.Context(), "chat-rename", mo.Some(renameIntent), mo.None[string](), gomock.Any()).
			Return(chat.Receipt{}, false, errors.New("db failure")),
		store.EXPECT().
			ChangeChat(t.Context(), "chat-rename", mo.Some(sendIntent), mo.None[string](), gomock.Any()).
			Return(sendReceipt, false, nil),
	)

	// Act with a new Rename, a replayed Rename, a failing Rename, and a Send command.
	var renameReq chat.Request
	renameReq.Text = "Custom title"
	var sendReq chat.Request
	sendReq.Text = "Hello"

	_, firstRenameErr := svc.CommandChat(t.Context(), renameIntent, renameReq)
	_, replayRenameErr := svc.CommandChat(t.Context(), renameIntent, renameReq)
	_, failedRenameErr := svc.CommandChat(t.Context(), renameIntent, renameReq)
	_, sendErr := svc.CommandChat(t.Context(), sendIntent, sendReq)

	// Assert command outcomes match and CancelTask fired exclusively for the initial Rename commit.
	require.NoError(t, firstRenameErr)
	require.NoError(t, replayRenameErr)
	require.Error(t, failedRenameErr)
	require.NoError(t, sendErr)
}
