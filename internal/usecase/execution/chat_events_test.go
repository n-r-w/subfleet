//go:build !integration

package execution

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// decidedResult models the writer's revision and successor choice for actor tests.
func decidedResult(before ManagedRecord, c ManagedChange, receipt chat.Receipt) ChangeResult {
	state := before.State
	if c.Record.State.ID != "" {
		state = c.Following.OrElse(c.Record).State
		state.Version.Revision++
	}
	return ChangeResult{
		State:    state,
		Receipt:  receipt,
		Replayed: false,
	}
}

// TestChatFaultVersion ties failed reads to the last committed open or actor change.
func TestChatFaultVersion(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"initial read", "after commit"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange an open conversation and a repository that fails its next observation.
			ctrl := gomock.NewController(t)
			store := NewMockManagedRepository(ctrl)
			signals := NewMockChatSignals(ctrl)
			svc := New(nil, nil, nil, nil, nil, newPublisher(t), nil)
			var services ManagedServices
			services.Store, services.Signals = store, signals
			svc.ConfigureManaged(services)
			var current ManagedRecord
			current.State.ID, current.State.Epoch = "chat", 2
			current.State.Version.Revision, current.State.Version.AttemptID = 8, 3
			current.State.Status = chat.Starting
			expected := current.State
			var fault chat.Fault
			signals.EXPECT().PublishChatFault(gomock.Any()).Do(func(f chat.Fault) { fault = f })
			failure := errors.New("read failed")
			if scenario == "after commit" {
				store.EXPECT().
					ChangeChat(gomock.Any(), current.State.ID, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
					DoAndReturn(
						func(
							_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
						) (ChangeResult, error) {
							c, err := decide(current)
							result := decidedResult(current, c, chat.Receipt{})
							expected = result.State
							return result, err
						})
			}
			store.EXPECT().
				ChangeChat(gomock.Any(), current.State.ID, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
				Return(ChangeResult{}, failure)

			// Act through the initial actor observation or the first observation after a write.
			if scenario == "initial read" {
				var proof ManagedProof
				proof.Retire = func() {}
				svc.startChat(t.Context(), current.State, proof, 0)
				svc.actors.Wait()
			} else {
				var actor chatActor
				actor.manager, actor.id, actor.epoch = svc, current.State.ID, current.State.Epoch
				require.NoError(t, actor.apply(t.Context(), actor.readyChat))
				require.ErrorIs(t, actor.apply(t.Context(), observeChat), failure)
			}
			// Assert the published fault belongs to the committed conversation version.
			require.Equal(t, expected.ID, fault.ID)
			require.Equal(t, expected.Version, fault.Version)
		})
	}
}

// TestManagedStartupStatus verifies that only an active Starting handle publishes and retires startup status.
func TestManagedStartupStatus(t *testing.T) {
	t.Parallel()

	// Arrange a starting managed chat on epoch 2.
	ctrl := gomock.NewController(t)
	var actor chatActor
	actor.id, actor.epoch = "chat", 2
	actor.record.State.ID, actor.record.State.Epoch = actor.id, actor.epoch
	actor.record.State.Status = chat.Starting
	actor.manager = &Service{}
	signals := NewMockChatSignals(ctrl)
	store := NewMockManagedRepository(ctrl)
	publisher := NewMockLivePublisher(ctrl)
	actor.manager.managed.services.Signals = signals
	actor.manager.managed.services.Store = store
	actor.manager.live = publisher
	ctx := t.Context()
	const msg = "Retrying startup (2/4 in 2s) · model catalog unavailable: TLS handshake timeout"

	// Act and assert stale epoch or stopping fence rejects StartupStatusChanged.
	require.ErrorIs(t, actor.event(ctx, NewStartupStatusEvent(1, msg)), ErrStaleHandle)
	actor.record.State.Stopping = true
	require.ErrorIs(t, actor.event(ctx, NewStartupStatusEvent(2, msg)), ErrStaleHandle)
	actor.record.State.Stopping = false

	// Act and assert matching starting handle publishes ephemeral status and blank clears it without writing to store.
	signals.EXPECT().PublishStartupStatus(actor.id, int64(2), msg)
	require.NoError(t, actor.event(ctx, NewStartupStatusEvent(2, msg)))
	signals.EXPECT().ClearStartupStatus(actor.id, int64(2))
	require.NoError(t, actor.event(ctx, NewStartupStatusEvent(2, "  ")))
	signals.EXPECT().PublishStartupStatus(actor.id, int64(2), msg)
	require.NoError(t, actor.event(ctx, NewStartupStatusEvent(2, msg)))

	// Act and assert transitioning to Ready clears startup status and rejects subsequent updates.
	store.EXPECT().ChangeChat(ctx, actor.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			c, err := decide(actor.record)
			return decidedResult(actor.record, c, chat.Receipt{}), err
		},
	)
	publisher.EXPECT().ExecutionCommitted(actor.id)
	signals.EXPECT().ClearStartupStatus(actor.id, int64(2))
	require.NoError(t, actor.checkReady(ctx, nil))
	require.Equal(t, chat.Ready, actor.record.State.Status)
	require.ErrorIs(t, actor.event(ctx, NewStartupStatusEvent(2, msg)), ErrStaleHandle)
}

// TestCheckReadySkipsStoppingChat verifies checkReady does not run ready side effects when Stop won first.
func TestCheckReadySkipsStoppingChat(t *testing.T) {
	t.Parallel()

	// Arrange a starting managed chat whose durable record already has Stopping set.
	ctrl := gomock.NewController(t)
	var actor chatActor
	actor.id, actor.epoch = "chat-stopping", 3
	actor.record.State.ID, actor.record.State.Epoch = actor.id, actor.epoch
	actor.record.State.Status = chat.Starting
	actor.record.State.Stopping = true
	actor.openStartedAt = time.Now().Add(-time.Second)
	actor.pendingCaps = mo.Some(chat.Capabilities{
		Compact:         true,
		Steer:           true,
		SteerImages:     false,
		Revision:        1,
		Effective:       mo.None[chat.Selection](),
		CommandsPending: false,
		Commands:        nil,
		Images:          nil,
		Models:          nil,
		Provisional:     false,
		ImageKnown:      true,
	})
	actor.manager = &Service{}
	store := NewMockManagedRepository(ctrl)
	actor.manager.managed.services.Store = store
	ctx := t.Context()

	store.EXPECT().ChangeChat(ctx, actor.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			c, err := decide(actor.record)
			return decidedResult(actor.record, c, chat.Receipt{}), err
		},
	)

	// Act by running checkReady after open and tool listing complete while Stopping is set.
	require.NoError(t, actor.checkReady(ctx, nil))

	// Assert the chat remained Starting and did not clear pendingCaps or mark readiness complete.
	require.Equal(t, chat.Starting, actor.record.State.Status)
	require.True(t, actor.pendingCaps.IsSome())
	require.False(t, actor.openStartedAt.IsZero())
}

// TestManagedBackgroundProgress verifies that only matching active attempts publish live work.
func TestManagedBackgroundProgress(t *testing.T) {
	t.Parallel()
	// Arrange a matching working chat with a dispatch still awaiting acknowledgment.
	var actor chatActor
	actor.id, actor.epoch = "chat", 2
	actor.record.State.ID, actor.record.State.Epoch = actor.id, actor.epoch
	actor.record.State.Status = chat.Working
	actor.record.State.Delivery = execution.Dispatching
	actor.record.State.Version.AttemptID = 3
	actor.manager = &Service{}
	ctrl := gomock.NewController(t)
	signals := NewMockChatSignals(ctrl)
	store := NewMockManagedRepository(ctrl)
	publisher := NewMockLivePublisher(ctrl)
	actor.manager.managed.services.Signals = signals
	actor.manager.managed.services.Store = store
	actor.manager.live = publisher
	progress := chat.BackgroundProgress{
		Waiting:   true,
		Subagents: 1,
		Commands:  2,
	}

	// Act and assert that stale or inactive notifications cannot publish or prove acceptance.
	ctx := t.Context()
	require.ErrorIs(t, actor.event(ctx, NewBackgroundProgressEvent(1, 3, progress)), ErrStaleHandle)
	require.ErrorIs(t, actor.event(ctx, NewBackgroundProgressEvent(2, 1, progress)), ErrStaleHandle)
	actor.record.State.ID = "other"
	require.ErrorIs(t, actor.event(ctx, NewBackgroundProgressEvent(2, 3, progress)), ErrStaleHandle)
	actor.record.State.ID = actor.id

	// Act and assert that valid telemetry publishes without advancing delivery.
	signals.EXPECT().PublishBackgroundProgress(actor.id, int64(2), int64(3), progress)
	require.NoError(t, actor.event(ctx, NewBackgroundProgressEvent(2, 3, progress)))
	require.Equal(t, execution.Dispatching, actor.record.State.Delivery)

	// Act and assert that a stop fence rejects further updates without allowing the driver to reopen the scope.
	actor.record.State.Stopping = true
	require.ErrorIs(t, actor.event(ctx, NewBackgroundProgressEvent(2, 3, progress)), ErrStaleHandle)
	actor.record.State.Stopping = false

	// Arrange the next native steer delivery and settlement on the same attempt.
	var steer chat.Action
	steer.Kind, steer.ID, steer.AttemptID = chat.Steer, "steer", 3
	actor.record.State.Delivery = execution.Acknowledged
	actor.record.State.Active = mo.Some(steer)
	actor.record.HeadCorrection = mo.Some(chat.Correction{
		Action:          steer,
		EditOwner:       "",
		EditRevision:    0,
		WriteAuthorized: true,
		Disposition:     chat.Admitted,
		Diagnostic:      "",
	})
	store.EXPECT().ChangeChat(ctx, actor.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			c, err := decide(actor.record)
			return decidedResult(actor.record, c, chat.Receipt{}), err
		},
	).
		Times(2)
	publisher.EXPECT().ExecutionCommitted(actor.id).Times(2)

	// Act by observing the steer delivery and assert it leaves the existing snapshot scoped to the same attempt.
	delivered := NewBarrierEvent(SteeringDelivered, 2).ForAttempt(3)
	delivered.ItemID = steer.ID
	require.NoError(t, actor.event(ctx, delivered))
	require.Equal(t, int64(3), actor.record.State.Version.AttemptID)

	// Act by settling and assert the live snapshot is cleared and no late progress is accepted.
	signals.EXPECT().ClearBackgroundProgress(actor.id, int64(2))
	settlement := execution.Settlement{
		Response:     "Done",
		Failure:      nil,
		Stopped:      false,
		NonResumable: false,
	}
	require.NoError(t, actor.event(ctx, NewSettlementEvent(2, settlement).ForAttempt(3)))
	require.ErrorIs(t, actor.event(ctx, NewBackgroundProgressEvent(2, 3, progress)), ErrStaleHandle)
}

// TestBackgroundProgressRetirement checks Stop, observation loss, and handle replacement clear live telemetry.
func TestBackgroundProgressRetirement(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"stop", "loss", "replace"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			// Arrange a live attempt that has published progress.
			ctrl := gomock.NewController(t)
			var actor chatActor
			actor.id, actor.epoch = "chat", 1
			actor.record.State.ID, actor.record.State.Epoch = actor.id, actor.epoch
			actor.record.State.Status = chat.Working
			actor.record.State.Delivery = execution.Acknowledged
			actor.record.State.Version.AttemptID = 2
			actor.manager = &Service{}
			signals := NewMockChatSignals(ctrl)
			store := NewMockManagedRepository(ctrl)
			publisher := NewMockLivePublisher(ctrl)
			actor.manager.managed.services.Signals = signals
			actor.manager.managed.services.Store = store
			actor.manager.live = publisher
			ctx := t.Context()
			progress := chat.BackgroundProgress{
				Waiting:   true,
				Subagents: 1,
				Commands:  0,
			}
			signals.EXPECT().PublishBackgroundProgress(actor.id, int64(1), int64(2), progress)
			require.NoError(t, actor.event(ctx, NewBackgroundProgressEvent(1, 2, progress)))
			if reason != "replace" {
				reads := 1
				if reason == "stop" {
					reads = 2
					actor.record.State.Stopping = true
				}
				apply := func(
					_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
				) (ChangeResult, error) {
					c, err := decide(actor.record)
					return decidedResult(actor.record, c, chat.Receipt{}), err
				}
				store.EXPECT().ChangeChat(ctx, actor.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
					DoAndReturn(apply).Times(reads)
				publisher.EXPECT().ExecutionCommitted(actor.id)
			}
			// Assert each lifecycle path withdraws the snapshot exactly once.
			signals.EXPECT().ClearBackgroundProgress(actor.id, int64(1))
			// Act by processing the handle transition through its normal actor entry point.
			switch reason {
			case "stop":
				actor.handleStop(ctx, stopRequest{})
				require.Equal(t, chat.Released, actor.record.State.Status)
			case "loss":
				require.NoError(t, actor.event(ctx, NewObservationLostEvent(1, errors.New("lost handle"))))
				require.Equal(t, chat.Failed, actor.record.State.Status)
			case "replace":
				h := NewMockAgentHandle(ctrl)
				require.True(t, actor.finishJob(ctx, chatJob{
					handle:   h,
					model:    "",
					action:   "",
					compact:  "",
					attempt:  0,
					settings: 0,
					refresh:  false,
					err:      nil,
				}))
				require.Same(t, h, actor.handle)
			}
		})
	}
}

// TestUsageObservations accepts a valid zero, deduplicates it and preserves capacity on post-compaction clear.
func TestUsageObservations(t *testing.T) {
	t.Parallel()
	// Arrange an idle handle without prior telemetry.
	var r ManagedRecord
	r.State.ID, r.State.Status = "chat", chat.Ready
	// Act and assert invalidation before any usage leaves the chat without a snapshot.
	initialClear, err := handleEvent(r, NewContextUsageEvent(1, mo.None[execution.ContextUsage]()))
	require.NoError(t, err)
	require.Empty(t, initialClear.Record.State.ID)

	usage := mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 100,
	})
	// Act on the first observation.
	e := NewContextUsageEvent(1, usage)
	c, err := handleEvent(r, e)
	// Assert usage is a metadata transition with no timeline entry.
	require.False(t, c.OutputOnly)
	require.NoError(t, err)
	require.Nil(t, e.Ack)
	require.True(t, e.drainable())
	require.Equal(t, usage, c.Record.State.ContextUsage)
	require.Empty(t, c.Event)
	// Act and assert duplicate and invalid snapshots cause no write.
	for _, snapshot := range []mo.Option[execution.ContextUsage]{usage, mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(-1)),
		LimitTokens: 1,
	}), mo.Some(execution.ContextUsage{
		UsedTokens:  mo.None[int64](),
		LimitTokens: 0,
	})} {
		duplicate, observeErr := handleEvent(c.Record, NewContextUsageEvent(1, snapshot))
		require.NoError(t, observeErr)
		require.Empty(t, duplicate.Record.State.ID)
	}
	// Act on an explicit invalidation after compaction.
	cleared, err := handleEvent(c.Record, NewContextUsageEvent(1, mo.None[execution.ContextUsage]()))
	// Assert the token count clears while the known window limit remains persisted.
	require.NoError(t, err)
	expectedCleared := mo.Some(execution.ContextUsage{
		UsedTokens:  mo.None[int64](),
		LimitTokens: 100,
	})
	require.Equal(t, expectedCleared, cleared.Record.State.ContextUsage)
	// Act and assert repeating invalidation causes no redundant write.
	duplicateClear, err := handleEvent(cleared.Record, NewContextUsageEvent(1, mo.None[execution.ContextUsage]()))
	require.NoError(t, err)
	require.Empty(t, duplicateClear.Record.State.ID)
}

// TestManagedSessionUsageObservations checks cumulative acceptance, dedup, retirement, and compaction.
func TestManagedSessionUsageObservations(t *testing.T) {
	t.Parallel()
	// Arrange an active managed record with known context usage.
	var r ManagedRecord
	r.State.ID, r.State.Status = "chat", chat.Ready
	r.State.ContextUsage = mo.Some(execution.ContextUsage{
		UsedTokens:  mo.Some(int64(40000)),
		LimitTokens: 100000,
	})
	snapshot := execution.SessionUsage{
		TotalTokens:       mo.Some(int64(8000)),
		InputTokens:       mo.Some(int64(6000)),
		OutputTokens:      mo.Some(int64(2000)),
		CachedInputTokens: mo.Some(int64(3000)),
		Cost: mo.Some(execution.SessionCost{
			Amount:   0.12,
			Currency: "USD",
		}),
	}

	// Act on a valid cumulative usage event.
	ev := NewSessionUsageEvent(1, snapshot)
	changed, err := handleEvent(r, ev)

	// Assert cumulative usage commits as metadata without timeline entries and is drainable.
	require.NoError(t, err)
	require.True(t, ev.handleEvent())
	require.True(t, ev.drainable())
	require.Nil(t, ev.Ack)
	require.False(t, changed.OutputOnly)
	require.Empty(t, changed.Event)
	require.Equal(t, mo.Some(snapshot), changed.Record.State.SessionUsage)

	// Act with duplicate, absent, and invalid snapshots; assert no redundant commit occurs.
	for _, ignored := range []DriverEvent{
		NewSessionUsageEvent(1, snapshot),
		newObservation(SessionUsageUpdated, 1),
		NewSessionUsageEvent(1, execution.SessionUsage{
			TotalTokens:       mo.Some(int64(-5)),
			InputTokens:       mo.None[int64](),
			OutputTokens:      mo.None[int64](),
			CachedInputTokens: mo.None[int64](),
			Cost:              mo.None[execution.SessionCost](),
		}),
	} {
		noop, noopErr := handleEvent(changed.Record, ignored)
		require.NoError(t, noopErr)
		require.Empty(t, noop.Record.State.ID)
	}

	// Act with a post-compaction context clear; assert cumulative SessionUsage remains intact.
	cleared, err := handleEvent(changed.Record, NewContextUsageEvent(1, mo.None[execution.ContextUsage]()))
	require.NoError(t, err)
	require.Equal(t, mo.Some(snapshot), cleared.Record.State.SessionUsage)
	require.True(t, cleared.Record.State.ContextUsage.MustGet().UsedTokens.IsNone())

	// Act on a retired handle status; assert ErrStaleHandle is returned.
	retired := changed.Record
	retired.State.Status = chat.Released
	_, err = handleEvent(retired, NewSessionUsageEvent(1, execution.SessionUsage{
		TotalTokens:       mo.Some(int64(9000)),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost:              mo.None[execution.SessionCost](),
	}))
	require.ErrorIs(t, err, ErrStaleHandle)
}

// TestReopenedCapabilities publishes only the latest supported capabilities from the new handle.
func TestReopenedCapabilities(t *testing.T) {
	t.Parallel()
	// Arrange a previously active handle with a higher discovery revision.
	var r ManagedRecord
	r.State.Controls.Capabilities.Revision = 8
	r.State.Controls.Capabilities.Images = map[string]chat.ImageLimits{
		"": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.Some[int32](100)},
	}
	released := releaseChat(r).Record
	require.Equal(t, r.State.Controls.Capabilities, released.State.Controls.Capabilities)
	released.State.Status = chat.Starting

	// Act without a new discovery event.
	ready, err := (&chatActor{}).readyChat(released)
	// Assert the old image budget cannot authorize dispatch.
	require.NoError(t, err)
	require.Empty(t, ready.Record.State.Controls.Capabilities)

	// Arrange a new epoch with a lower revision than the previous handle.
	a := &chatActor{}
	var caps chat.Capabilities
	caps.Images = map[string]chat.ImageLimits{
		"": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.Some[int32](50)},
	}
	caps.Steer = true
	caps.Models = []chat.Model{{Name: "vision", Thinking: nil, ModelOnly: true}}
	caps.Commands = []chat.Command{
		{Name: "/stop", Source: "peer", Kind: chat.PromptBound, Description: ""},
		{Name: "/native", Source: "peer", Kind: chat.Standalone, Description: ""},
		{Name: "/skill", Source: "peer", Kind: chat.PromptBound, Description: ""},
	}
	// Act with a revision-zero announcement.
	zero, err := a.replaceCapabilities(released, caps)
	require.NoError(t, err)
	ready, err = a.readyChat(released)
	// Assert an announcement without a revision is not a real snapshot.
	require.NoError(t, err)
	require.Empty(t, zero)
	require.Empty(t, ready.Record.State.Controls.Capabilities)

	// Act with a valid announcement, then stale and duplicate revisions.
	for _, rev := range []int64{2, 1, 2, 0} {
		caps.Revision = rev
		changed, replaceErr := a.replaceCapabilities(released, caps)
		// Assert no announcement is published during startup.
		require.NoError(t, replaceErr)
		require.Empty(t, changed)
		if rev == 2 {
			caps.Images = map[string]chat.ImageLimits{
				"": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.Some[int32](10)},
			}
		}
	}
	ready, err = a.readyChat(released)
	// Assert readiness uses the latest accepted snapshot filtered against the live interfaces.
	require.NoError(t, err)
	require.False(t, ready.OutputOnly)
	current := ready.Record.State.Controls.Capabilities
	require.EqualValues(t, 2, current.Revision)
	require.EqualValues(t, 50, current.Images[""].MaxPerRequest.OrEmpty())
	require.False(t, current.Steer)
	require.Empty(t, current.Models)
	require.Equal(t, []chat.Command{caps.Commands[0], caps.Commands[2]}, current.Commands)

	// Arrange an edit completed while reopening the idle session.
	pending := released
	item := pending.State.NewMessage("waiting", nil)
	pending.State.Queue = []chat.Message{item}
	// Act once the new handle becomes ready.
	ready, err = a.readyChat(pending)
	// Assert the unheld message starts without a second operator action.
	require.NoError(t, err)
	require.Equal(t, []chat.Message{item}, ready.Record.Messages)
	require.Equal(t, execution.Preparing, ready.Record.State.Delivery)
}

// TestFaultConflict retains a same-version Stop hold in the command conflict.
func TestFaultConflict(t *testing.T) {
	t.Parallel()
	// Arrange
	var r ManagedRecord
	r.State.ID, r.State.Controls.Paused, r.State.Controls.SteeringRevision = "task", true, 5
	r.State.Version.Revision = 3
	ctrl := gomock.NewController(t)
	svc := New(nil, nil, nil, nil, nil, newPublisher(t), nil)
	store := NewMockManagedRepository(ctrl)
	signals := NewMockChatSignals(ctrl)
	svc.managed.services.Signals = signals
	svc.managed.services.Store = store
	store.EXPECT().ChangeChat(t.Context(), r.State.ID, gomock.Any(), mo.None[string](), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			_, err := decide(r)
			return ChangeResult{}, err
		})
	signals.EXPECT().
		ChatFaults().
		Return(map[string]chat.Fault{"task": {ID: "task", Version: r.State.Version, Diagnostic: "storage"}})
	var intent chat.Intent
	intent.Kind, intent.Target = chat.Send, r.State.ID
	// Act
	_, err := svc.CommandChat(t.Context(), intent, chat.Request{})
	// Assert
	var conflict workbench.ConflictError
	require.ErrorAs(t, err, &conflict)
	current := conflict.Current.MustGet()
	require.True(t, current.Controls.Paused)
	require.True(t, current.Blocked)
	require.Equal(t, r.State.Controls, current.Controls)
}

// TestStartingSend reserves one attempt on the opening actor without allowing an early native write.
func TestStartingSend(t *testing.T) {
	t.Parallel()
	// Arrange an already opening actor with no discovered capabilities.
	var r ManagedRecord
	var a chatActor
	a.epoch, r.State.Epoch = 2, 2
	r.State.ID, r.State.Status = "task", chat.Starting
	var runtime managedRuntime
	signals := NewMockChatSignals(gomock.NewController(t))
	runtime.services.Signals = signals
	signals.EXPECT().ChatFaults().Return(nil).Times(2)
	var proof ManagedProof
	intent := chat.Intent{
		ID:     "send",
		Kind:   chat.Send,
		Target: r.State.ID,
		Digest: "draft",
	}
	var req chat.Request
	req.Text = "first prompt"

	// Act during startup and before the actor has published readiness.
	admitted, err := runtime.admit(r, &a, intent, req, &proof)
	// Assert the same epoch and status remain in place with a single frozen input and no new proof.
	require.NoError(t, err)
	require.Equal(t, chat.Starting, admitted.Record.State.Status)
	require.Equal(t, execution.Preparing, admitted.Record.State.Delivery)
	require.Equal(t, r.State.Epoch, admitted.Record.State.Epoch)
	require.Len(t, admitted.Record.Messages, 1)
	require.Empty(t, admitted.Bind)
	intent.ID = "competing"
	_, err = runtime.admit(admitted.Record, &a, intent, req, &proof)
	require.ErrorIs(t, err, chat.ErrUnavailable)
	effect := NewBarrierEvent(GuidedInputSent, uint64(a.epoch)).ForAttempt(admitted.Record.State.Version.AttemptID)
	_, err = a.eventChange(admitted.Record, effect)
	require.ErrorIs(t, err, ErrStaleHandle)

	// Act by completing readiness before attempting the same write barrier.
	ready, err := a.readyChat(admitted.Record)
	require.NoError(t, err)
	sent, err := a.eventChange(ready.Record, effect)
	// Assert only the reserved attempt can advance to dispatch after readiness.
	require.NoError(t, err)
	require.Equal(t, execution.Dispatching, sent.Record.State.Delivery)
	require.Equal(t, admitted.Record.State.Version.AttemptID, sent.Record.State.Version.AttemptID)
}

// TestReadinessQueueOverflow pauses the intact FIFO head even when it cannot be claimed.
func TestReadinessQueueOverflow(t *testing.T) {
	t.Parallel()
	for _, editing := range []bool{false, true} {
		// Arrange either an admitted first turn or an editor holding the head during startup.
		var r ManagedRecord
		if editing {
			r.State.Controls.EditOwner = "tab"
		} else {
			r = begin(r, []chat.Message{r.State.NewMessage("first", nil)}, false)
		}
		r.State.Status = chat.Starting
		head := r.State.NewMessage("head", []chat.Image{
			{ID: "image", MediaType: "image/png", Size: 1, Width: 1, Height: 1},
		})
		tail := r.State.NewMessage("tail", nil)
		r.State.Queue = []chat.Message{head, tail}
		if editing {
			r.State.Controls.EditItemID = head.ID
		}
		a := &chatActor{}
		var caps chat.Capabilities
		caps.Revision = 1
		_, err := a.replaceCapabilities(r, caps)
		require.NoError(t, err)
		require.Empty(t, r.State.Overflow())

		// Act when the handle is ready with no image support.
		result, err := a.readyChat(r)
		// Assert the budget covers only the eligible prefix without consuming any Queue items.
		require.NoError(t, err)
		s := result.Record.State
		require.Equal(t, !editing, s.Controls.Paused)
		require.Equal(t, r.State.Controls.EditOwner, s.Controls.EditOwner)
		require.Equal(t, r.State.Queue, s.Queue)
		require.False(t, s.CanResume())
		if !editing {
			require.Equal(t, r.State.Controls.QueueRevision+1, s.Controls.QueueRevision)
			require.NotEmpty(t, s.Overflow())
			require.Equal(t, chat.Working, s.Status)
			require.Equal(t, r.Messages, result.Record.Messages)
			continue
		}

		// Act by removing the incompatible image from the held head.
		var edit chat.Request
		edit.ItemID, edit.Revision, edit.EditOwner, edit.Text = head.ID, head.Revision, "tab", "corrected"
		mutated, ok := s.MutateQueue(chat.Edit, edit, nil)
		// Assert both members now claim together, without a recovery pause for the previously held prefix.
		require.True(t, ok)
		require.Equal(t, []chat.Message{mutated.Item, tail}, mutated.Claimed)
		require.False(t, s.Controls.Paused)
	}
}

// TestReopenedEncodedOverflow keeps evidence only for the same effective queue model.
func TestReopenedEncodedOverflow(t *testing.T) {
	t.Parallel()
	for _, model := range []string{"", "vision"} {
		for _, next := range []string{model, "different"} {
			// Arrange pre-write evidence on the prior handle.
			var r ManagedRecord
			r.State.Controls.Capabilities.Effective = mo.Some(chat.Selection{
				Model:    model,
				Thinking: "",
			})
			item := r.State.NewMessage("head", nil)
			r.State.Queue = []chat.Message{item}
			r.State.RecordOverflow(model, "encoded overflow")
			require.Equal(t, model, r.State.Controls.EncodedOverflowModel)
			r.State.Status = chat.Starting
			r.State.Controls.Capabilities = chat.Capabilities{}
			a := &chatActor{}
			var caps chat.Capabilities
			caps.Revision = 1
			caps.Effective = mo.Some(chat.Selection{
				Model:    next,
				Thinking: "",
			})
			_, err := a.replaceCapabilities(r, caps)
			require.NoError(t, err)

			// Act at readiness after rediscovery.
			ready, err := a.readyChat(r)
			// Assert whether the queue stays paused or dispatches on the new model.
			require.NoError(t, err)
			s := ready.Record.State
			require.Equal(t, next == model, s.Controls.Paused)
			if next != model {
				require.Empty(t, s.Overflow())
				require.Empty(t, s.Controls.EncodedOverflowModel)
				require.Equal(t, []chat.Message{item}, ready.Record.Messages)
				continue
			}
			require.Equal(t, "encoded overflow", s.Overflow())
			require.Equal(t, []chat.Message{item}, s.Queue)

			// Act by withdrawing the original head.
			var edit chat.Request
			edit.ItemID, edit.Revision = item.ID, item.Revision
			_, ok := s.MutateQueue(chat.Withdraw, edit, nil)
			// Assert evidence does not survive a changed head.
			require.True(t, ok)
			require.Empty(t, s.Overflow())
			require.Empty(t, s.Controls.EncodedOverflowModel)
		}
	}
}

// TestReadinessPausesQueuedImagesWithoutDiscovery ensures missing capability discovery still pauses queued images.
func TestReadinessPausesQueuedImagesWithoutDiscovery(t *testing.T) {
	t.Parallel()
	// Arrange a starting chat with a pending direct turn and a queued image, with no capability event buffered.
	var r ManagedRecord
	r.State.Status = chat.Starting
	r.State.Delivery = execution.Preparing
	r.State.Queue = []chat.Message{
		r.State.NewMessage("queued shot", []chat.Image{
			{
				ID:        "img-1",
				MediaType: "image/png",
				Size:      100,
				Width:     10,
				Height:    10,
			},
		}),
	}
	a := &chatActor{}

	// Act at readiness with no capability snapshot announced by the handle.
	ready, err := a.readyChat(r)
	// Assert strict zero image budget applies once Ready, establishing a persisted recovery pause.
	require.NoError(t, err)
	require.Equal(t, chat.Working, ready.Record.State.Status)
	require.True(t, ready.Record.State.Controls.Paused)
	require.NotEmpty(t, ready.Record.State.Overflow())
}

// TestStopAfterDispatchKeepsProvisionalChatResumable verifies stopping after dispatch
// without a durable native ID keeps the chat resumable and preserves ProvisionalID.
func TestStopAfterDispatchKeepsProvisionalChatResumable(t *testing.T) {
	t.Parallel()

	// Arrange a first send past the barrier with a provisional target and no durable native ID.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("provisional-1"))
	require.NoError(t, err)
	require.Equal(t, execution.Dispatching, sent.Record.State.Delivery)

	// Act before acknowledgment.
	stopped := stopChat(sent.Record, nil, mo.None[string]()).Record

	// Assert possible delivery is uncertain while the provisional chat stays openable and sendable.
	require.Equal(t, mo.Some("user"), stopped.State.StoppedBy)
	require.True(t, begin(stopped, []chat.Message{{}}, false).State.StoppedBy.IsNone())
	require.Equal(t, execution.Uncertain, stopped.State.Delivery)
	require.False(t, stopped.State.Blocked)
	require.True(t, stopped.State.CanOpen())
	require.True(t, stopped.State.CanSend())
	require.Equal(t, mo.Some("provisional-1"), stopped.ProvisionalID)
	require.Empty(t, stopped.NativeID)
}

// TestNonResumableSettlementKeepsChatOpenable verifies a NonResumable settlement revokes
// the broken handle without permanently blocking or rewriting the diagnostic.
func TestNonResumableSettlementKeepsChatOpenable(t *testing.T) {
	t.Parallel()

	// Arrange an acknowledged turn with a durable native conversation.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("native-1"))
	require.NoError(t, err)
	sent.Record.acknowledge()
	cause := errors.New("poisoned session")
	event := NewSettlementEvent(1, execution.Settlement{
		Failure:      cause,
		Response:     "",
		Stopped:      false,
		NonResumable: true,
	}).ForAttempt(sent.Record.State.Version.AttemptID)

	// Act by applying the non-resumable settlement.
	changed, err := settlementChange(sent.Record, event)

	// Assert the handle is revoked and marked failed while remaining resumable with the exact cause.
	require.NoError(t, err)
	require.False(t, changed.OutputOnly)
	require.True(t, changed.Revoke)
	require.Equal(t, chat.Failed, changed.Record.State.Status)
	require.False(t, changed.Record.State.Blocked)
	require.True(t, changed.Record.State.CanOpen())
	require.Equal(t, cause.Error(), changed.Record.State.Diagnostic)
	require.Equal(t, cause.Error(), changed.Item.Diagnostic)
}

// TestHandleCloseFailureKeepsChatResumable verifies a cleanup failure reports the cause
// without permanently locking the chat.
func TestHandleCloseFailureKeepsChatResumable(t *testing.T) {
	t.Parallel()

	// Arrange an idle chat with a durable native conversation.
	var r ManagedRecord
	r.NativeID = "native-1"
	r.State.Status = chat.Ready
	cause := errors.New("close failed")

	// Act by failing the chat on handle close.
	changed := failChat(r, cause)

	// Assert the fault remains a metadata transition and leaves the chat openable.
	require.False(t, changed.OutputOnly)
	require.True(t, changed.Revoke)
	require.Equal(t, chat.Failed, changed.Record.State.Status)
	require.False(t, changed.Record.State.Blocked)
	require.True(t, changed.Record.State.CanOpen())
	require.Equal(t, cause.Error(), changed.Record.State.Diagnostic)
	require.Equal(t, cause.Error(), changed.Item.Diagnostic)
}

// TestBackendSessionBoundIdempotentClearsProvisional verifies binding a matching native ID
// is a no-op and binding an unbound record promotes NativeID and clears ProvisionalID.
func TestBackendSessionBoundIdempotentClearsProvisional(t *testing.T) {
	t.Parallel()

	// Arrange a starting record with a provisional ID and no confirmed native ID.
	var r ManagedRecord
	r.State.Status = chat.Starting
	r.ProvisionalID = mo.Some("native-1")

	// Act by binding the provisional ID.
	bound, err := handleEvent(r, NewBackendBoundEvent(1, "native-1"))

	// Assert NativeID is set and ProvisionalID is cleared.
	require.NoError(t, err)
	require.Equal(t, "native-1", bound.Record.NativeID)
	require.True(t, bound.Record.ProvisionalID.IsAbsent())

	// Act again with the same native ID.
	repeat, err := handleEvent(bound.Record, NewBackendBoundEvent(1, "native-1"))

	// Assert the duplicate bind is an idempotent no-op.
	require.NoError(t, err)
	require.Empty(t, repeat.Event)
}

// TestStoppedSettlementReleasesChat verifies a canceled result during Stop revokes the handle
// without forgetting the native session or emitting a duplicate turn result.
func TestStoppedSettlementReleasesChat(t *testing.T) {
	t.Parallel()

	// Arrange an acknowledged turn with a stop fence and a canceled driver result.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("native-1"))
	require.NoError(t, err)
	sent.Record.acknowledge()
	sent.Record.State.Stopping = true
	event := NewSettlementEvent(1, execution.Settlement{
		Failure:      context.Canceled,
		Response:     "",
		Stopped:      true,
		NonResumable: false,
	}).ForAttempt(sent.Record.State.Version.AttemptID)
	event.InterruptedAnswerID = mo.Some("partial-answer")

	// Act and assert the same observation without a Stop is a managed failure.
	unsolicited := sent.Record
	unsolicited.State.Stopping = false
	failed, err := settlementChange(unsolicited, event)
	require.NoError(t, err)
	require.Equal(t, mo.Some(execution.Failed), failed.Record.State.Outcome)

	// Act by observing the provider's cancellation during the drain.
	stopped, err := settlementChange(sent.Record, event)

	// Assert the binding is revoked and the saved session and partial answer are preserved.
	require.NoError(t, err)
	require.False(t, stopped.OutputOnly)
	require.True(t, stopped.Revoke)
	require.Equal(t, chat.Released, stopped.Record.State.Status)
	require.Equal(t, "native-1", stopped.Record.NativeID)
	require.Equal(t, mo.Some(execution.Stopped), stopped.Record.State.Outcome)
	require.Equal(t, execution.TurnFinished, stopped.Event)
	require.Equal(t, event.InterruptedAnswerID, stopped.Item.InterruptedAnswerID)

	// Act by finishing Stop after the result has already settled.
	finished := stopChat(stopped.Record, nil, mo.None[string]())

	// Assert finishing Stop does not emit a second turn result or change the outcome.
	require.Empty(t, finished.Event)
	require.Equal(t, mo.Some(execution.Stopped), finished.Record.State.Outcome)
}

// TestShutdownAfterStopAdmission preserves the user outcome if shutdown reaches the actor before the stop request.
func TestShutdownAfterStopAdmission(t *testing.T) {
	t.Parallel()
	// Arrange a dispatched turn with a durable stop fence.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("native-1"))
	require.NoError(t, err)
	sent.Record.acknowledge()
	sent.Record.State.Stopping = true
	// Act
	settled, err := shutdownChat(sent.Record)
	// Assert the daemon did not classify an admitted intentional stop as a provider failure.
	require.NoError(t, err)
	require.Equal(t, mo.Some(execution.Stopped), settled.Record.State.Outcome)
}

// TestNativeEditRelease completes a command after the owning editor canceled while it ran.
func TestNativeEditRelease(t *testing.T) {
	t.Parallel()
	for _, disposition := range []string{chat.Done, chat.Failed, chat.Uncertain} {
		// Arrange a pending item held for editing and a separate native command.
		var r ManagedRecord
		r.State.Status = chat.Ready
		item := r.State.NewMessage("waiting", nil)
		r.State.Queue = []chat.Message{item}
		var edit chat.Request
		edit.ItemID, edit.Revision, edit.EditOwner = item.ID, item.Revision, "tab"
		held, ok := r.State.MutateQueue(chat.Pause, edit, nil)
		require.True(t, ok)
		item, edit.Revision = held.Item, held.Item.Revision
		var command chat.Request
		command.Text, command.Command = "/fixture args", "/fixture"
		r.State.Controls.Capabilities.Commands = []chat.Command{
			{Name: command.Command, Kind: chat.Standalone, Description: "", Source: "extension"},
		}
		var intent chat.Intent
		intent.ID, intent.Kind = "command", chat.Native
		active, err := admitAction(r, intent, command, nil)
		require.NoError(t, err)
		intent.Kind = chat.CancelEdit
		canceled, err := queueCommand(active.Record, intent, edit, nil)
		require.NoError(t, err)
		require.False(t, canceled.OutputOnly)
		require.False(t, canceled.Record.State.Controls.Held())
		require.Len(t, canceled.Record.State.Queue, 1)
		// Act after the ownership check has succeeded but dispatch was busy.
		completed := finishAction(canceled.Record, disposition, "")
		// Assert only successful commands start the queued work.
		require.True(t, completed.Record.State.Active.IsNone())
		if disposition == chat.Done {
			require.Equal(t, execution.Preparing, completed.Record.State.Delivery)
			require.EqualValues(t, 1, completed.Record.State.Version.AttemptID)
			require.Equal(t, []chat.Message{item}, completed.Record.Messages)
			require.Empty(t, completed.Record.State.Queue)
		} else {
			require.Equal(t, []chat.Message{item}, completed.Record.State.Queue)
			require.True(t, completed.Record.State.CanResume())
		}
	}
}

// TestSkillDiscovery distinguishes pending discovery from an authoritative removal.
func TestSkillDiscovery(t *testing.T) {
	t.Parallel()
	// Arrange a resumed turn before the first catalog arrives.
	a := &chatActor{}
	r := &a.record
	r.State.Status = chat.Working
	r.State.Delivery = execution.Preparing
	r.State.Controls.Capabilities.CommandsPending = true
	r.Messages = []chat.Message{{}}
	// Act and assert ordinary input needs no command inventory.
	require.False(t, a.waitForSkills())

	// Act by preparing a previously bound skill instead.
	r.Messages[0].Text = "/review"
	r.Messages[0].Binding = mo.Some(chat.PromptBinding{
		Token:              "/review",
		Kind:               chat.PromptBound,
		Epoch:              1,
		CapabilityRevision: 1,
	})
	// Assert discovery defers dispatch, but a confirmed empty inventory refuses it.
	require.True(t, a.waitForSkills())
	r.State.Controls.Capabilities.CommandsPending = false
	require.False(t, a.waitForSkills())
	require.ErrorIs(t, r.State.CheckPrompts(r.Messages), chat.ErrStalePrompt)
}

// TestSkillTimeout keeps a reopened chat usable after a missing inventory.
func TestSkillTimeout(t *testing.T) {
	t.Parallel()
	// Arrange a frozen queue claim waiting for its catalog.
	var r ManagedRecord
	r.State.Status = chat.Ready
	r.State.Controls.Capabilities.CommandsPending = true
	msg := r.State.NewMessage("/review", nil)
	msg.Binding = mo.Some(chat.PromptBinding{
		Token:              "/review",
		Kind:               chat.PromptBound,
		Epoch:              1,
		CapabilityRevision: 1,
	})
	r = begin(r, []chat.Message{msg}, true)
	// Act when the discovery deadline expires.
	c, err := skillTimeout(r)
	// Assert no delivery occurred and the queue is recoverable.
	require.NoError(t, err)
	require.Equal(t, chat.Ready, c.Record.State.Status)
	require.Equal(t, execution.Refused, c.Record.State.Delivery)
	require.Len(t, c.Record.State.Queue, 1)
	require.Equal(t, msg.Binding, c.Record.State.Queue[0].Binding)
	require.True(t, c.Record.State.Controls.Paused)
}

// TestPromptAdmission keeps skills on prompt-only handles and fences a last-moment removal.
func TestPromptAdmission(t *testing.T) {
	t.Parallel()
	// Arrange an idle handle without standalone operations.
	var r ManagedRecord
	r.State.Status = chat.Ready
	caps := &r.State.Controls.Capabilities
	caps.Revision = 2
	caps.Commands = []chat.Command{
		{Name: "/run", Source: "peer", Kind: chat.Standalone, Description: "Run"},
		{Name: "/review", Source: "peer", Kind: chat.PromptBound, Description: "Review"},
	}
	*caps = (&chatActor{}).available(*caps)
	require.Len(t, caps.Commands, 1)
	var i chat.Intent
	i.Kind = chat.Send
	var req chat.Request
	req.Text = "/review task"
	// Act by typing the invocation without a client binding.
	runtime := &managedRuntime{}
	admitted, err := runtime.admitControl(r, i, req, nil)
	require.NoError(t, err)
	// Assert direct Send carries the original guard, including through the final barrier.
	req.Binding = admitted.Record.Messages[0].Binding
	require.True(t, req.Binding.IsSome())
	// Act across a reopen and a settings refresh without changing the skill.
	state := &admitted.Record.State
	state.Epoch++
	state.Controls.Capabilities.Revision++
	// Assert the frozen skill still passes, but ordinary text cannot become a skill.
	require.NoError(t, state.CheckPrompts(admitted.Record.Messages))
	ordinary := admitted.Record.Messages[0]
	ordinary.Binding = mo.None[chat.PromptBinding]()
	require.ErrorIs(t, state.CheckPrompts([]chat.Message{ordinary}), chat.ErrStalePrompt)

	// Act with a changed kind, then remove the skill before the final barrier.
	state.Controls.Capabilities.Commands = []chat.Command{
		{Name: "/review", Source: "peer", Kind: chat.Standalone, Description: "Review"},
	}
	require.ErrorIs(t, state.CheckPrompts(admitted.Record.Messages), chat.ErrStalePrompt)
	state.Controls.Capabilities.Commands = nil
	_, err = inputBarrier(admitted.Record, mo.None[string]())
	require.ErrorIs(t, err, chat.ErrStalePrompt)
	// Arrange the store returning the final decision rejection to the actor.
	ctrl := gomock.NewController(t)
	store := NewMockManagedRepository(ctrl)
	signals := NewMockChatSignals(ctrl)
	var actor chatActor
	actor.manager = &Service{}
	actor.manager.managed.services.Store = store
	actor.manager.managed.services.Signals = signals
	actor.epoch = 1
	store.EXPECT().
		ChangeChat(t.Context(), actor.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).
		Return(ChangeResult{
			State:    chat.State{},
			Receipt:  chat.Receipt{},
			Replayed: false,
		}, err)
	barrier := NewBarrierEvent(GuidedInputSent, 1).ForAttempt(1)
	// Act through the same acknowledgement channel used by the waiting driver.
	actor.respond(t.Context(), barrier)
	// Assert the rejection reaches the job without publishing a fault or stopping the pump.
	require.ErrorIs(t, <-barrier.Ack, chat.ErrStalePrompt)
	require.NoError(t, actor.fault)
	// Act after a non-catalog capability bump (for example, changing settings)
	// and assert the skill still admits with refreshed guards.
	caps.Revision++
	refreshed, err := runtime.admitControl(r, i, req, nil)
	require.NoError(t, err)
	require.Equal(t, mo.Some(chat.PromptBinding{
		Token:              "/review",
		Kind:               chat.PromptBound,
		Epoch:              r.State.Epoch,
		CapabilityRevision: caps.Revision,
	}), refreshed.Record.Messages[0].Binding)

	// Act after the skill changes kind or disappears and assert even a selected request is rejected.
	caps.Commands = []chat.Command{
		{Name: "/review", Source: "peer", Kind: chat.Standalone, Description: "Review"},
	}
	_, err = runtime.admitControl(r, i, req, nil)
	require.ErrorIs(t, err, chat.ErrStalePrompt)
	caps.Commands = nil
	_, err = runtime.admitControl(r, i, req, nil)
	require.ErrorIs(t, err, chat.ErrStalePrompt)
}

// TestLateModelOverflow binds a pre-write rejection to the actual submission model.
func TestLateModelOverflow(t *testing.T) {
	t.Parallel()
	for _, explicit := range []bool{false, true} {
		for _, switched := range []bool{true, false} {
			// Arrange a queued turn preparing on A with or without a desired override.
			var r ManagedRecord
			var choice chat.Selection
			choice.Model = "A"
			r.State.Controls.Capabilities.Effective = mo.Some(choice)
			r.State.Controls.Desired = mo.TupleToOption(choice, explicit)
			r.State.Controls.Capabilities.Models = []chat.Model{{Name: "B", Thinking: nil, ModelOnly: true}}
			group := []chat.Message{r.State.NewMessage("one", nil), r.State.NewMessage("two", nil)}
			r = begin(r, group, true)
			var job chatJob
			job.attempt = r.State.Version.AttemptID
			job.model = choice.Model
			job.err = OverflowError{Cause: errors.New("A rejected")}
			if switched {
				var request chat.Request
				request.Choice.Model = "B"
				require.True(t, r.State.Select(request))
			}
			// Act when A's pre-write rejection arrives after the optional model switch.
			failed, err := job.failedSubmission(r)
			// Assert the intact group remains held without failing the chat, and B can resume without another change.
			require.NoError(t, err)
			require.True(t, failed.ReturnedAttempt)
			require.Empty(t, failed.Event)
			require.Equal(t, chat.Done, failed.FinishInput)
			state := failed.Record.State
			require.True(t, state.Controls.Held())
			require.Empty(t, state.Diagnostic)
			hold := state.Controls.Hold.MustGet()
			require.Equal(t, chat.HoldImageLimit, hold.Kind)
			require.Equal(t, job.err.Error(), hold.Reason)
			require.Equal(t, group[0].ID, hold.ItemID)
			require.Len(t, state.Queue, 2)
			for i, m := range group {
				require.Equal(t, m.ID, state.Queue[i].ID)
			}
			require.Equal(t, switched, state.CanResume())
			require.Equal(t, !switched, state.Overflow() != "")
		}
	}
}

// TestCompactionTurnSettlement verifies pending compaction fences queue dispatch and does not survive Stop.
func TestCompactionTurnSettlement(t *testing.T) {
	t.Parallel()
	for _, stopping := range []bool{false, true} {
		// Arrange a successful reply with compaction admitted while working.
		var r ManagedRecord
		r.State.Status = chat.Working
		r.State.Stopping = stopping
		r.State.Compaction = mo.Some("compact")
		r.State.Queue = []chat.Message{r.State.NewMessage("follow-up", nil)}
		var event DriverEvent
		var result execution.Settlement
		result.Response = "preserved reply"
		event.Result = mo.Some(result)

		// Act by settling the reply.
		c, err := settlementChange(r, event)

		// Assert the reply is preserved and the queue is not claimed before compaction.
		require.NoError(t, err)
		require.Equal(t, "preserved reply", c.Item.Text)
		require.True(t, c.Following.IsNone())
		require.Len(t, c.Record.State.Queue, 1)
		if stopping {
			require.True(t, c.Record.State.Compaction.IsNone())
			require.Equal(t, chat.Failed, c.CompactionResult)
			require.True(t, c.Record.State.Controls.Held())
		} else {
			require.True(t, c.Record.State.ReadyForCompaction())
		}
	}
}

// TestManagedEvidenceBarrier acknowledges only observed tool effects on the active attempt.
func TestManagedEvidenceBarrier(t *testing.T) {
	t.Parallel()
	// Arrange an input awaiting evidence.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("native"))
	require.NoError(t, err)
	a := chatActor{}
	id := r.State.Version.AttemptID
	refresh := NewBarrierEvent(RefreshEvidence, 1).ForAttempt(id)
	// Act and assert silence cannot authorize replay or acknowledge the input.
	_, err = a.eventChange(sent.Record, NewBarrierEvent(RetryInput, 1).ForAttempt(id))
	require.ErrorIs(t, err, ErrStaleHandle)
	silent, err := a.eventChange(sent.Record, refresh)
	require.NoError(t, err)
	require.Empty(t, silent)
	// Act after durable tool evidence arrives.
	sent.Record.Evidence = true
	_, err = a.eventChange(sent.Record, refresh.ForAttempt(id+1))
	require.ErrorIs(t, err, ErrStaleHandle)
	accepted, err := a.eventChange(sent.Record, refresh)
	// Assert the matching attempt is acknowledged.
	require.NoError(t, err)
	require.Equal(t, execution.Acknowledged, accepted.Record.State.Delivery)
}

// TestSettlementBeforeEvidenceWake keeps a resumable handle when tool evidence precedes its notification.
func TestSettlementBeforeEvidenceWake(t *testing.T) {
	t.Parallel()

	// Arrange a committed tool effect while the input is still dispatching.
	r := begin(ManagedRecord{}, []chat.Message{{}}, false)
	sent, err := inputBarrier(r, mo.Some("native"))
	require.NoError(t, err)
	sent.Record.Evidence = true
	require.Equal(t, execution.Dispatching, sent.Record.State.Delivery)
	failure := NewSettlementEvent(1, execution.Settlement{
		Failure:      errors.New("resumable failure"),
		Response:     "",
		Stopped:      false,
		NonResumable: false,
	}).ForAttempt(r.State.Version.AttemptID)

	failure.InterruptedAnswerID = mo.Some("answer")
	// Act before the actor receives the evidence wake.
	change, err := settlementChange(sent.Record, failure)

	// Assert the failed instruction was accepted and the same handle remains usable.
	require.NoError(t, err)
	require.Equal(t, execution.Acknowledged, change.Record.State.Delivery)
	require.Equal(t, execution.Failed, change.Record.State.Outcome.MustGet())
	require.Equal(t, failure.InterruptedAnswerID, change.Item.InterruptedAnswerID)
	require.Empty(t, change.Item.ID)
	require.Equal(t, chat.Ready, change.Record.State.Status)
	require.False(t, change.Revoke)
}

// TestCombinedGuidance verifies that separators occur only between populated sections.
func TestCombinedGuidance(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ frozen, dynamic, want string }{
		{"", "", ""}, {"role", "", "role"}, {"", "live", "live"}, {"role", "live", "role\n\nlive"},
	} {
		// Arrange a managed input.
		in := Input{
			Frozen:    tc.frozen,
			Context:   tc.dynamic,
			Text:      "",
			Images:    nil,
			Trailing:  nil,
			AttemptID: 1,
		}
		// Act and assert both delivery forms.
		require.Equal(t, tc.want, ComposeGuidance(tc.frozen, tc.dynamic))
		require.Equal(t, tc.want, in.CombinedGuidance())
	}
}
