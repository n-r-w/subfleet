//go:build !integration

package execution

import (
	"context"
	"io/fs"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	ws "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// TestOpenRemovedCheckout leaves a missing workspace readable without consulting a driver.
func TestOpenRemovedCheckout(t *testing.T) {
	t.Parallel()
	// Arrange an actor without a driver and a directory that disappeared.
	ctx := t.Context()
	dirs := NewMockProjectDirResolver(gomock.NewController(t))
	svc := New(nil, nil, dirs, nil, nil, nil, nil)
	svc.managed.handles = make(map[string]*chatActor)
	actor := checkoutChatActor(svc, "target", nil)
	record := actor.record
	record.CWD = "/missing"
	dirs.EXPECT().ResolveWorkingDirectory(record.CWD).Return("", fs.ErrNotExist)

	// Act and assert the failure is a workspace transition, not driver startup failure.
	handle, err := actor.open(ctx, record)
	require.ErrorIs(t, err, workspace.ErrWorktreeRemoved)
	require.Nil(t, handle)

	// Arrange a replacement at the same physical path as a previously bound worktree.
	inspector := NewMockCheckoutInspector(gomock.NewController(t))
	svc.ConfigureCheckoutInspector(inspector)
	record.CWD, record.WorktreePath = "/reused", "/reused"
	record.WorktreeID, record.GitCommonDir = mo.Some("wt"), mo.Some("/root/.git")
	dirs.EXPECT().ResolveWorkingDirectory(record.CWD).Return(record.CWD, nil)
	inspector.EXPECT().InspectCheckout(ctx, record.CWD).Return(workspace.CheckoutInfo{}, nil)

	// Act and assert the unchanged path is not sufficient to reopen a bound task.
	handle, err = actor.open(ctx, record)
	require.ErrorIs(t, err, workspace.ErrWorktreeRemoved)
	require.Nil(t, handle)

	// Act on a durable removal. Assert it wins even when the path need not be inspected.
	record.WorktreeRemoved = true
	handle, err = actor.open(ctx, record)
	require.ErrorIs(t, err, workspace.ErrWorktreeRemoved)
	require.Nil(t, handle)
}

// TestIdleRecoveryAfterCheckoutLoss leaves a removed idle chat untouched when no work needs settlement.
func TestIdleRecoveryAfterCheckoutLoss(t *testing.T) {
	t.Parallel()
	// Arrange a recovered Ready chat whose previous turn was already settled.
	var record ManagedRecord
	record.State.ID, record.State.Status, record.State.Delivery = "idle", chat.Ready, execution.Acknowledged
	record.State.Outcome = mo.Some(execution.Completed)
	var runtime managedRuntime

	// Act by reconciling its removed checkout.
	result, err := runtime.recoverChat(record, workspace.ErrWorktreeRemoved)
	// Assert recovery requests no writer transition on its settled reply.
	require.NoError(t, err)
	require.Empty(t, result.Record.State.ID)
}

// TestStopBeforeCheckoutLoss keeps an already fenced, definitely unsent input canceled during recovery.
func TestStopBeforeCheckoutLoss(t *testing.T) {
	t.Parallel()
	// Arrange a first Send reserved on an opening actor before the checkout disappeared.
	var record ManagedRecord
	record.State.ID, record.State.Status, record.State.Delivery = "opening", chat.Starting, execution.Preparing
	record.State.Version.AttemptID, record.State.Stopping = 1, true
	var runtime managedRuntime

	// Act by reconciling the recorded Stop and checkout loss.
	result, err := runtime.recoverChat(record, workspace.ErrWorktreeRemoved)
	// Assert the dispatch never happened and the original checkout cause is still available.
	require.NoError(t, err)
	require.Equal(t, execution.Canceled, result.Record.State.Delivery)
	require.Equal(t, workspace.ErrWorktreeRemoved.Error(), result.Record.State.Diagnostic)
}

// TestQueuedDispatchAfterCheckoutLoss preserves the settled answer and returns the unsent claim to the held queue.
func TestQueuedDispatchAfterCheckoutLoss(t *testing.T) {
	t.Parallel()
	// Arrange a successful predecessor and its automatically claimed pending message.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	dirs, store := NewMockProjectDirResolver(ctrl), NewMockManagedRepository(ctrl)
	svc := New(nil, nil, dirs, nil, nil, newPublisher(t), nil)
	svc.managed.services.Store = store
	svc.managed.handles = make(map[string]*chatActor)
	a := checkoutChatActor(svc, "target", NewMockAgentHandle(ctrl))
	a.record.CWD = "/lost"
	a.record.State.Status = chat.Working
	a.record.State.Version.AttemptID = 1
	a.record.State.Delivery = execution.Acknowledged
	pending := chat.Message{
		ID:       2,
		Revision: 0,
		Text:     "pending",
		Images:   nil,
		Binding:  mo.None[chat.PromptBinding](),
	}
	a.record.State.Queue = []chat.Message{pending}
	settled, err := settlementChange(a.record, NewSettlementEvent(1, execution.Settlement{
		Response:     "first answer",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	}))
	require.NoError(t, err)
	require.Equal(t, "first answer", settled.Item.Text)
	claimed := settled.Following.MustGet()
	dirs.EXPECT().ResolveWorkingDirectory(claimed.CWD).Return("", fs.ErrNotExist)
	var held ManagedChange
	store.EXPECT().ChangeChat(ctx, a.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			var err error
			held, err = decide(claimed)
			return decidedResult(claimed, held, chat.Receipt{}), err
		},
	)

	// Act on the queued dispatch after the current working directory disappears.
	err = a.submit(ctx, claimed, a.handle, chat.Selection{})
	require.ErrorIs(t, err, workspace.ErrWorktreeRemoved)
	keep := a.finishJob(ctx, chatJob{
		handle:   nil,
		model:    "",
		attempt:  2,
		compact:  "",
		action:   "",
		settings: 0,
		refresh:  false,
		err:      err,
	})

	// Assert the handle retires and only the unsubmitted claim goes back to a held queue.
	require.False(t, keep)
	require.Equal(t, chat.Released, held.Record.State.Status)
	require.Len(t, held.Record.State.Queue, 1)
	require.Equal(t, pending.ID, held.Record.State.Queue[0].ID)
	require.Equal(t, pending.Text, held.Record.State.Queue[0].Text)
	require.True(t, held.Record.State.Controls.Held())
	require.Empty(t, held.Event)
}

// TestDelegatedCheckoutRejectionDoesNotFault keeps a warm actor usable after a reversible guard declines the send.
func TestDelegatedCheckoutRejectionDoesNotFault(t *testing.T) {
	t.Parallel()
	for _, rejection := range []error{workspace.ErrWorktreeBusy, workspace.ErrWorktreeRemoved} {
		// Arrange a warm delegated session whose writer rejects the next attempt.
		state := execution.Reserve("session").BeginTurn().Settle(execution.Settlement{
			Response:     "prior",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		})
		view := checkoutDelegatedView(state, "")
		a, repo, _ := newFaultActor(t, view)
		a.handle = NewMockAgentHandle(gomock.NewController(t))
		repo.EXPECT().AdmitAttempt(t.Context(), state.Admit(), int64(2), mo.None[string]()).Return(rejection)
		repo.EXPECT().AdmitAttempt(t.Context(), state.Admit(), int64(2), mo.None[string]()).Return(nil)
		jobs := make(chan func() workerResult, 1)
		cmd := newCommand(sendCommand, "new")

		// Act and assert refusal occurs without scheduling work, closing the handle, or replacing settled state.
		a.submit(t.Context(), jobs, cmd)
		require.ErrorIs(t, (<-cmd.reply).err, rejection)
		require.Empty(t, jobs)
		require.Nil(t, a.release)
		require.NotNil(t, a.handle)
		require.Equal(t, state, a.view.State)

		// Act and assert the unchanged warm actor can admit a retry after the guard clears.
		a.submit(t.Context(), jobs, newCommand(sendCommand, "retry"))
		require.Len(t, jobs, 1)
		require.Equal(t, state.Admit(), a.view.State)
	}
}

// TestDelegatedSendAfterCheckoutLoss refuses warm follow-ups before creating a new attempt.
func TestDelegatedSendAfterCheckoutLoss(t *testing.T) {
	t.Parallel()
	// Arrange a warm idle handle whose physical working directory no longer exists.
	state := execution.Reserve("session").BeginTurn().Settle(execution.Settlement{
		Response:     "prior",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	})
	view := checkoutDelegatedView(state, "")
	a, _, _ := newFaultActor(t, view)
	dirs := NewMockProjectDirResolver(gomock.NewController(t))
	a.manager.dirs = dirs
	a.saved.Request.PhysicalCWD = "/lost"
	dirs.EXPECT().ResolveWorkingDirectory("/lost").Return("", fs.ErrNotExist)
	a.handle = NewMockAgentHandle(gomock.NewController(t))
	jobs := make(chan func() workerResult, 1)
	cmd := newCommand(sendCommand, "new")

	// Act and assert the send is declined and the handle is scheduled for retirement.
	a.submit(t.Context(), jobs, cmd)
	require.ErrorIs(t, (<-cmd.reply).err, workspace.ErrWorktreeRemoved)
	require.NotNil(t, a.release)
	require.Empty(t, jobs)
	require.Equal(t, state, a.view.State)
}

// TestDelegatedFollowUpGitIdentity checks saved identity on warm and cold follow-ups.
func TestDelegatedFollowUpGitIdentity(t *testing.T) {
	t.Parallel()
	const path, common = "/checkout/subdir", "/main/.git"
	for _, tc := range []struct {
		name string
		warm bool
		live mo.Option[string]
		want bool
	}{
		{"warm replacement", true, mo.Some("/foreign/.git"), false},
		{"cold missing metadata", false, mo.None[string](), false},
		{"same repository, different branch", true, mo.Some(common), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a follow-up at the original physical directory but with live Git facts.
			state := execution.Reserve("session").BeginTurn().Settle(execution.Settlement{})
			view := checkoutDelegatedView(state, "")
			a, repo, _ := newFaultActor(t, view)
			dirs := NewMockProjectDirResolver(gomock.NewController(t))
			a.manager.dirs = dirs
			a.saved.Request.PhysicalCWD = path
			a.saved.GitCommonDir = mo.Some(common)
			if tc.warm {
				a.handle = NewMockAgentHandle(gomock.NewController(t))
			}
			dirs.EXPECT().ResolveWorkingDirectory(path).Return(path, nil)
			dirs.EXPECT().ResolveGitCommonDir(t.Context(), path).Return(tc.live, nil)
			if tc.want {
				repo.EXPECT().AdmitAttempt(t.Context(), state.Admit(), int64(2), mo.None[string]()).Return(nil)
			}
			jobs := make(chan func() workerResult, 1)
			cmd := newCommand(sendCommand, "follow up")

			// Act by attempting a follow-up after the checkout may have changed.
			a.submit(t.Context(), jobs, cmd)

			// Assert only the same Git identity admits input and schedules driver work.
			if tc.want {
				require.Len(t, jobs, 1)
				require.Equal(t, state.Admit(), a.view.State)
			} else {
				require.ErrorIs(t, (<-cmd.reply).err, workspace.ErrWorktreeRemoved)
				require.Empty(t, jobs)
				require.Equal(t, state, a.view.State)
			}
		})
	}
}

// TestDelegatedSteerAfterCheckoutLoss leaves the accepted turn able to deliver its own result.
func TestDelegatedSteerAfterCheckoutLoss(t *testing.T) {
	t.Parallel()
	// Arrange a running, acknowledged turn whose working directory has been removed.
	ctx := t.Context()
	view := checkoutDelegatedView(execution.Reserve("session").BeginTurn(), "")
	a, repo, _ := newFaultActor(t, view)
	dirs := NewMockProjectDirResolver(gomock.NewController(t))
	a.manager.dirs = dirs
	a.saved.Request.PhysicalCWD = "/lost"
	a.saved.Request.BackendID = "backend"
	a.handle = NewMockAgentHandle(gomock.NewController(t))
	dirs.EXPECT().ResolveWorkingDirectory("/lost").Return("", fs.ErrNotExist)
	jobs := make(chan func() workerResult, 1)
	cmd := newCommand(sendCommand, "refused steer")

	// Act on the follow-up and assert that it has no effect on the existing turn.
	a.submit(ctx, jobs, cmd)
	require.ErrorIs(t, (<-cmd.reply).err, workspace.ErrWorktreeRemoved)
	require.Empty(t, jobs)
	require.Nil(t, a.release)
	require.Equal(t, view.State, a.view.State)

	// Act on the original turn's settlement through its existing handle epoch.
	repo.EXPECT().CommitTurn(ctx, gomock.Cond(func(u TurnUpdate) bool {
		return u.Event == execution.TurnFinished && u.View.Response.OrEmpty() == "original answer"
	})).Return(int64(1), nil)
	a.applyEvent(ctx, NewSettlementEvent(a.epoch, execution.Settlement{
		Response:     "original answer",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	}))

	// Assert the original result remains available to the caller.
	require.True(t, a.view.DeliverableForWait())
	require.Equal(t, "original answer", a.view.Response.OrEmpty())
}

// TestManagedSteerAfterCheckoutLoss refuses only the steer, preserving the original turn.
func TestManagedSteerAfterCheckoutLoss(t *testing.T) {
	t.Parallel()
	// Arrange an acknowledged managed turn and a steer admitted just before checkout loss.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	dirs, store := NewMockProjectDirResolver(ctrl), NewMockManagedRepository(ctrl)
	svc := New(nil, nil, dirs, nil, nil, newPublisher(t), nil)
	svc.managed.services.Store = store
	svc.managed.handles = make(map[string]*chatActor)
	a := checkoutChatActor(svc, "target", NewMockAgentHandle(ctrl))
	a.record.CWD = "/lost"
	a.record.State.Status = chat.Working
	a.record.State.Version.AttemptID = 1
	a.record.State.Delivery = execution.Acknowledged
	const steerID = "steer"
	a.epoch, a.record.State.Epoch = 1, 1
	steer := chat.Action{
		ID:                 steerID,
		Kind:               chat.Steer,
		AttemptID:          1,
		Text:               "steer",
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		CapabilityRevision: 1,
	}
	head := chat.Correction{
		Action:          steer,
		EditOwner:       "",
		EditRevision:    0,
		WriteAuthorized: false,
		Disposition:     chat.Admitted,
		Diagnostic:      "",
	}
	a.record.State.Active, a.record.HeadCorrection = mo.Some(steer), mo.Some(head)
	a.record.State.Controls.Capabilities.Revision = 1
	a.record.State.Controls.Capabilities.Steer = true
	a.steering = steeringJob{
		operationID:        steerID,
		epoch:              a.epoch,
		attemptID:          1,
		editRevision:       0,
		capabilityRevision: 1,
	}
	dirs.EXPECT().ResolveWorkingDirectory("/lost").Return("", fs.ErrNotExist)
	var changed ManagedChange
	store.EXPECT().ChangeChat(ctx, a.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			var err error
			changed, err = decide(a.record)
			return decidedResult(a.record, changed, chat.Receipt{}), err
		},
	)

	// Act on the steer after the directory disappears.
	err := a.runSteering(ctx, a.record, a.handle, head)
	require.ErrorIs(t, err, workspace.ErrWorktreeRemoved)
	keep := a.finishJob(ctx, chatJob{
		handle:   nil,
		model:    "",
		attempt:  0,
		compact:  "",
		action:   steerID,
		settings: 0,
		refresh:  false,
		err:      err,
	})

	// Assert only the steer receipt is refused and no turn event is fabricated.
	require.True(t, keep)
	require.Equal(t, chat.Failed, changed.ActionResult)
	require.Equal(t, chat.Working, changed.Record.State.Status)
	require.Equal(t, execution.Acknowledged, changed.Record.State.Delivery)
	require.Empty(t, changed.FinishInput)
	require.Empty(t, changed.Event)
	finished, err := settlementChange(changed.Record, NewSettlementEvent(1, execution.Settlement{
		Response:     "original answer",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	}))
	require.NoError(t, err)
	require.Equal(t, chat.Done, finished.FinishInput)
	require.Equal(t, "original answer", finished.Item.Text)
}

// TestReleaseCheckoutClosesOnlyAdmittedHandle preserves an idle sibling in another checkout.
func TestReleaseCheckoutClosesOnlyAdmittedHandle(t *testing.T) {
	t.Parallel()
	// Arrange two idle actor handles and a store that only allows release of the first.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	publisher := NewMockLivePublisher(ctrl)
	svc := New(nil, nil, nil, nil, nil, publisher, nil)
	svc.managed.services.Store = store
	svc.managed.handles = make(map[string]*chatActor)
	owned := checkoutChatActor(svc, "target", NewMockAgentHandle(ctrl))
	sibling := checkoutChatActor(svc, "sibling", NewMockAgentHandle(ctrl))
	state := owned.record
	owned.handle.(*MockAgentHandle).EXPECT().Close().Return(nil)
	publisher.EXPECT().ExecutionCommitted(owned.id)
	store.EXPECT().
		ChangeChat(gomock.Any(), owned.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		DoAndReturn(
			func(
				_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
			) (ChangeResult, error) {
				c, err := decide(state)
				if c.Record.State.ID != "" {
					state = c.Record
				}
				return decidedResult(state, c, chat.Receipt{}), err
			},
		).
		Times(4)
	go func() {
		defer close(owned.done)
		timer := time.NewTimer(time.Hour)
		defer timer.Stop()
		if _, running := owned.pumpStep(ctx, ctx, nil, nil, timer, nil); !running {
			owned.release(ctx)
		}
	}()

	// Act with checkout-local membership from admission.
	err := svc.ReleaseCheckout(ctx, ws.CheckoutDrain{
		TaskIDs:  []string{owned.id},
		Sessions: nil,
	})
	// Assert the selected actor closed and persisted its release without stopping the sibling.
	require.NoError(t, err)
	require.Equal(t, chat.Released, state.State.Status)
	require.Equal(t, chat.Ready, sibling.record.State.Status)
}

// TestCheckoutReleaseRejectsActiveChat refuses a checkout release when the selected chat is no longer idle.
func TestCheckoutReleaseRejectsActiveChat(t *testing.T) {
	t.Parallel()
	// Arrange a live actor whose work advanced after admission.
	ctx := t.Context()
	svc := New(nil, nil, nil, nil, nil, nil, nil)
	svc.managed.handles = make(map[string]*chatActor)
	actor := checkoutChatActor(svc, "active", NewMockAgentHandle(gomock.NewController(t)))
	actor.record.State.Status = chat.Working
	pumped := make(chan bool, 1)
	go func() {
		timer := time.NewTimer(time.Hour)
		defer timer.Stop()
		_, running := actor.pumpStep(ctx, ctx, nil, nil, timer, nil)
		pumped <- running
	}()

	// Act and assert that the actor rejects the release without retiring its handle.
	err := svc.ReleaseCheckout(ctx, ws.CheckoutDrain{
		TaskIDs:  []string{actor.id},
		Sessions: nil,
	})
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)
	require.True(t, <-pumped)
}

// TestCheckoutReleaseKeepsFailedCloseFenced refuses a retry even when the actor already retired.
func TestCheckoutReleaseKeepsFailedCloseFenced(t *testing.T) {
	t.Parallel()
	// Arrange the process-local fence left by a failed close and its writer-admitted retry.
	svc := New(nil, nil, nil, nil, nil, nil, nil)
	const id = "failed-close"
	svc.managed.closeFailure = map[string]error{id: fs.ErrPermission}
	drain := ws.CheckoutDrain{
		TaskIDs:  []string{id},
		Sessions: nil,
	}

	// Act and assert neither the first retry nor subsequent attempts treat the unresolved close as idle.
	for range 2 {
		require.ErrorIs(t, svc.ReleaseCheckout(t.Context(), drain), fs.ErrPermission)
	}
}

// TestCheckoutReleaseDuringRetirement finishes even when a buffered request has no receiver.
func TestCheckoutReleaseDuringRetirement(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange an idle actor that has stopped receiving requests but has not finished closing.
		svc := New(nil, nil, nil, nil, nil, nil, nil)
		svc.managed.handles = make(map[string]*chatActor)
		a := checkoutChatActor(svc, "target", nil)
		a.stop = make(chan stopRequest, 1)
		closeErr := fs.ErrPermission
		result := make(chan error, 1)

		// Act by completing retirement after the release request is buffered.
		go func() { result <- svc.releaseCheckoutChat(t.Context(), a.id) }()
		stop := <-a.stop
		defer func() { stop.idleReply <- closeErr }()
		a.stopErr = closeErr
		close(a.done)
		synctest.Wait()

		// Assert the caller observes the retirement error without an idle reply.
		select {
		case err := <-result:
			require.ErrorIs(t, err, closeErr)
		default:
			t.Error("release remained blocked after the actor retired")
		}
	})
}

// checkoutChatActor supplies an existing in-memory actor without opening a native process.
func checkoutChatActor(svc *Service, id string, handle AgentHandle) *chatActor {
	var a chatActor
	a.manager, a.id, a.handle = svc, id, handle
	a.stop, a.done = make(chan stopRequest), make(chan struct{})
	a.proof.Retire = func() {}
	a.record.State.ID, a.record.State.Status = id, chat.Ready
	svc.managed.handles[id] = &a
	return &a
}

// TestReleaseCheckoutClearsColdRetention finalizes only the selected delegated session's verified release.
func TestReleaseCheckoutClearsColdRetention(t *testing.T) {
	t.Parallel()
	// Arrange an inactive session whose persisted runtime is already gone but may still have a retained stop.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	views, stops := NewMockViewReader(ctrl), NewMockStopRepository(ctrl)
	svc := New(nil, views, nil, nil, nil, nil, nil)
	svc.managed.services.Stops = stops
	const owner, local, id = "target-owner", "local-id", "global-id"
	view := checkoutDelegatedView(execution.State{
		ID:            id,
		Status:        execution.Suspended,
		Outcome:       mo.Some(execution.Stopped),
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		Version:       execution.Version{},
		Attempt:       "",
		LastSeq:       0,
		HasRuntime:    false,
		Response:      mo.None[string](),
		Failure:       mo.None[execution.FailureError](),
		ContextUsage:  mo.None[execution.ContextUsage](),
		SessionUsage:  mo.None[execution.SessionUsage](),
	}, local)
	views.EXPECT().ReadSessions(ctx, owner, local).Return([]delegation.View{view}, nil).Times(3)
	stops.EXPECT().FinishStopMember(ctx, gomock.Cond(func(n branch.Node) bool { return n.ID == id }),
		gomock.Cond(func(r branch.Result) bool { return !r.Retained }), gomock.Any()).Return(nil)

	// Act and assert the selected retention is verified without launching or addressing any sibling.
	require.NoError(t, svc.ReleaseCheckout(ctx, ws.CheckoutDrain{
		TaskIDs:  nil,
		Sessions: []ws.CheckoutSession{{ID: id, Owner: owner, LocalID: local}},
	}))
}

// checkoutDelegatedView supplies the session state and address used by checkout scenarios.
func checkoutDelegatedView(state execution.State, local string) delegation.View {
	return delegation.View{
		State:              state,
		ResultAttempt:      mo.None[int64](),
		Delivered:          false,
		CandidateDelivered: false,
		LocalID:            local,
		Agent:              "",
		Description:        "",
	}
}
