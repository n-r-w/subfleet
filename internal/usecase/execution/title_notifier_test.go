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
		) (ChangeResult, error) {
			c, err := decide(current)
			require.NoError(t, err)
			result := decidedResult(current, c, winningReceipt)
			result.State.Controls.SteeringRevision++
			return result, nil
		})
	store.EXPECT().
		ChangeChat(t.Context(), "chat-1", mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			c, err := decide(current)
			require.NoError(t, err)
			return decidedResult(current, c, chat.Receipt{}), nil
		})

	// Act by applying one commit with InitialTitleAttempt=2 and one with InitialTitleAttempt=0.
	firstErr := actor.apply(t.Context(), func(r ManagedRecord) (ManagedChange, error) {
		c := change(r)
		c.FinishInput = chat.Done
		next := begin(r, []chat.Message{{}}, true)
		c.Following = mo.Some(next)
		return c, nil
	})
	require.NoError(t, firstErr)
	require.True(t, actor.record.Queued)
	require.Equal(t, int64(1), actor.record.State.Version.AttemptID)
	require.Equal(t, int64(1), actor.record.State.Controls.SteeringRevision)
	current = actor.record
	secondErr := actor.apply(t.Context(), func(r ManagedRecord) (ManagedChange, error) {
		return change(r), nil
	})

	// Assert both commits succeed and TriggerInitialTitle fired only for the winning attempt.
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
		) (ChangeResult, error) {
			var record ManagedRecord
			record.State.ID = "chat-stop"
			record.State.Status = chat.Working
			record.State.Version.AttemptID = 1
			record.State.Epoch = 1
			c, err := decide(record)
			return decidedResult(record, c, winningReceipt), err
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
	require.Equal(t, mo.Some(branch.User), res.StoppedBy)
}

// TestManagedStopDisposition separates the winning operation from previous turn attribution.
func TestManagedStopDisposition(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"completed during drain", "preparing open", "standalone action", "close failed"} {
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
						return decidedResult(record, c, chat.Receipt{}), err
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
		})
	}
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
			Return(ChangeResult{
				State:    chat.State{},
				Receipt:  renameReceipt,
				Replayed: false,
			}, nil),
		notifier.EXPECT().CancelTask("chat-rename").Times(1),
		store.EXPECT().
			ChangeChat(t.Context(), "chat-rename", mo.Some(renameIntent), mo.None[string](), gomock.Any()).
			Return(ChangeResult{
				State:    chat.State{},
				Receipt:  renameReceipt,
				Replayed: true,
			}, nil),
		store.EXPECT().
			ChangeChat(t.Context(), "chat-rename", mo.Some(renameIntent), mo.None[string](), gomock.Any()).
			Return(ChangeResult{
				State:    chat.State{},
				Receipt:  chat.Receipt{},
				Replayed: false,
			}, errors.New("db failure")),
		store.EXPECT().
			ChangeChat(t.Context(), "chat-rename", mo.Some(sendIntent), mo.None[string](), gomock.Any()).
			Return(ChangeResult{
				State:    chat.State{},
				Receipt:  sendReceipt,
				Replayed: false,
			}, nil),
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
