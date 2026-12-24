//go:build !integration

package execution

import (
	"context"
	"io/fs"
	"testing"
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

	// Act on a durable removal. Assert it wins even when the path need not be inspected.
	record.WorktreeRemoved = true
	handle, err = actor.open(ctx, record)
	require.ErrorIs(t, err, workspace.ErrWorktreeRemoved)
	require.Nil(t, handle)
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
	store.EXPECT().ChangeChat(gomock.Any(), owned.id, mo.None[chat.Intent](), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ mo.Option[chat.Intent], decide ChatDecision) (chat.Receipt, bool, error) {
			c, err := decide(state)
			if c.Record.State.ID != "" {
				state = c.Record
			}
			return chat.Receipt{}, false, err
		},
	).Times(4)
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
	var view delegation.View
	view.ID, view.LocalID, view.Status, view.Outcome = id, local, execution.Suspended, mo.Some(execution.Stopped)
	views.EXPECT().ReadSessions(ctx, owner, local).Return([]delegation.View{view}, nil).Times(3)
	stops.EXPECT().FinishMember(ctx, gomock.Cond(func(n branch.Node) bool { return n.ID == id }),
		gomock.Cond(func(r branch.Result) bool { return !r.Retained })).Return(nil)

	// Act and assert the selected retention is verified without launching or addressing any sibling.
	require.NoError(t, svc.ReleaseCheckout(ctx, ws.CheckoutDrain{
		TaskIDs:  nil,
		Sessions: []ws.CheckoutSession{{ID: id, Owner: owner, LocalID: local}},
	}))
}
