//go:build integration

package app

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// checkReleasedEdit keeps pending images editable across Stop, a reduced count and a text-only model.
func checkReleasedEdit(
	t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id string,
	open fixtureOpen, snapshot func() *operator.WebTaskResponse, connect func() fixtureOpen, watch func(int64, string),
) {
	t.Helper()
	// Arrange three pending images on a capable handle, then release the handle.
	publishModel(t, ctx, open, 1, "vision", -1)
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	queued, err := upload.QueueMessage(ctx, t, c, id, operator.WebQueuedMessage{
		Binding:     nil,
		OperationId: "queue",
		Text:        "later",
	}, data.Bytes(), data.Bytes(), data.Bytes())
	require.NoError(t, err)
	require.NotNil(t, queued.JSON202, string(queued.Body))
	item := snapshot().Chat.Controls.Queue[0]
	require.Len(t, item.Images, 3)
	publishModel(t, ctx, open, 2, "vision", 1)
	scope, err := c.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
	require.NoError(t, err)
	confirmStop(t, ctx, c, operator.WebStop{
		OperationId: "stop",
		TaskId:      id,
		SessionId:   nil,
		ScopeToken:  scope.JSON200.ScopeToken,
	}, false)

	// Act with an upload exceeding the last advertised limit.
	released := snapshot().Chat
	require.True(t, released.CanSend)
	require.False(t, released.Controls.CanResume)
	require.NotNil(t, released.Controls.Overflow)
	require.Equal(t, &operator.WebImageLimits{
		MaxPerMessage: new(int32(1)),
		MaxPerRequest: nil,
	}, released.Controls.Images)
	sent, err := upload.SendMessage(ctx, t, c, id, operator.WebMessage{
		Binding:            nil,
		OperationId:        "image-send",
		Text:               "look",
		SteerAttempt:       nil,
		Command:            nil,
		Epoch:              nil,
		CapabilityRevision: nil,
	}, data.Bytes(), data.Bytes())
	// Assert rejection leaves the released epoch available for a queue resume.
	require.NoError(t, err)
	require.NotNil(t, sent.JSON409)
	require.Equal(t, released, snapshot().Chat)

	// Act by confirming the edit hold without a live handle.
	paused, err := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "released-hold",
		ItemId:      item.Id,
		Revision:    item.Revision,
	})
	// Assert the released item can still be held for editing.
	require.NoError(t, err)
	require.NotNil(t, paused.JSON202)
	require.Equal(t, released.Controls.QueueRevision+1, snapshot().Chat.Controls.QueueRevision)

	// Act with a replacement, then change only text while keeping all original images.
	edit := operator.WebEditMessage{
		Binding:     nil,
		EditOwner:   "tab",
		OperationId: "replace",
		Text:        "edited",
		ImageIds:    []string{"", ""},
		Revision:    *paused.JSON202.Revision,
	}
	replaced, err := upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit, data.Bytes(), data.Bytes())
	require.NoError(t, err)
	require.NotNil(t, replaced.JSON409)
	edit.OperationId = "edit"
	edit.ImageIds = []string{item.Images[0].Id, item.Images[1].Id, item.Images[2].Id}
	saved, err := upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit)
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))

	// Assert the same item and its attachments are still paused.
	controls := snapshot().Chat.Controls
	require.True(t, controls.Paused)
	require.Len(t, controls.Queue, 1)
	require.Equal(t, item.Id, controls.Queue[0].Id)
	require.Equal(t, edit.Text, controls.Queue[0].Text)
	require.Equal(t, item.Images, controls.Queue[0].Images)

	// Act by removing only the first image while the handle is still released.
	pauseEdit := func(op string) int64 {
		p, e := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
			EditOwner:   "tab",
			OperationId: op,
			ItemId:      item.Id,
			Revision:    controls.Queue[0].Revision,
		})
		require.NoError(t, e)
		require.NotNil(t, p.JSON202)
		return *p.JSON202.Revision
	}
	edit.OperationId, edit.Revision = "remove-first", pauseEdit("hold-remove")
	edit.ImageIds = []string{item.Images[1].Id, item.Images[2].Id}
	saved, err = upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit)
	// Assert the paused item retains only the last two images.
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))
	controls = snapshot().Chat.Controls
	require.True(t, controls.Paused)
	require.Len(t, controls.Queue, 1)
	require.Equal(t, item.Images[1:], controls.Queue[0].Images)

	// Act by resuming directly from release, before the next handle is ready.
	req := operator.WebResumeQueue{
		OperationId: "limited",
		Revision:    controls.QueueRevision,
	}
	limited, err := c.ResumeQueueWithResponse(ctx, id, req)
	require.NoError(t, err)
	require.NotNil(t, limited.JSON409)
	require.False(t, controls.CanResume)
	// Act by reopening without dispatch to refresh capabilities.
	opened, err := c.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "open-limited"})
	require.NoError(t, err)
	require.NotNil(t, opened.JSON202)
	require.Greater(t, opened.JSON202.Epoch, released.Epoch)
	assertStartingControls(t, snapshot().Chat, false)
	require.Nil(t, snapshot().Chat.Controls.Overflow)
	next := connect()
	watch(0, "ready")
	require.EqualValues(t, 1, snapshot().Chat.Controls.CapabilityRevision)
	require.Equal(t, "limited", snapshot().Chat.Controls.Effective.Model)
	require.Equal(t, &operator.WebImageLimits{
		MaxPerMessage: new(int32(1)),
		MaxPerRequest: nil,
	}, snapshot().Chat.Controls.Images)
	// Assert the claim is held intact and no Submit ran.
	controls = snapshot().Chat.Controls
	require.True(t, controls.Paused)
	require.Len(t, controls.Queue, 1)
	require.Equal(t, item.Images[1:], controls.Queue[0].Images)

	// Arrange a text-only model in the same live session.
	publishModel(t, ctx, next, 2, "text", 0)
	require.Nil(t, snapshot().Chat.Controls.Images)

	// Act by editing the caption and removing one more image on the text-only handle.
	edit.ImageIds = []string{item.Images[2].Id}
	edit.OperationId, edit.Text, edit.Revision = "caption", "updated caption", pauseEdit("hold-caption")
	saved, err = upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit)
	// Assert the edit succeeds without granting permission to upload or send an image.
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))
	controls = snapshot().Chat.Controls
	require.Equal(t, edit.Text, controls.Queue[0].Text)
	require.Equal(t, item.Images[2:], controls.Queue[0].Images)
	// Act by trying to add a new image alongside the retained part.
	edit.OperationId, edit.Revision = "append", pauseEdit("hold-append")
	edit.ImageIds = append(edit.ImageIds, "")
	replaced, err = upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit, data.Bytes())
	// Assert the unsupported upload is still rejected.
	require.NoError(t, err)
	require.NotNil(t, replaced.JSON409)

	// Act by releasing the hold before trying to deliver the edited message.
	canceled, err := c.CancelEditWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "release-append",
		ItemId:      item.Id,
		Revision:    snapshot().Chat.Controls.Queue[0].Revision,
	})
	require.NoError(t, err)
	require.NotNil(t, canceled.JSON202)
	resumed, err := c.ResumeQueueWithResponse(ctx, id, operator.WebResumeQueue{
		OperationId: "resume",
		Revision:    snapshot().Chat.Controls.QueueRevision,
	})
	require.NoError(t, err)
	require.NotNil(t, resumed.JSON409)
	// Assert preflight holds the entire edited message without a second Submit.
	held := snapshot().Chat
	require.NotNil(t, held.Controls.Overflow)
	require.True(t, held.Controls.Paused)
	require.Len(t, held.Controls.Queue, 1)
	require.Equal(t, controls.Queue[0].Text, held.Controls.Queue[0].Text)
	require.Equal(t, controls.Queue[0].Images, held.Controls.Queue[0].Images)
}

// startingUploadPeer gates startup and submission without sending input to a real backend.
func startingUploadPeer(t *testing.T, dir, scenario string) (
	*MockManagedDriver, chan fixtureOpen, chan uc.Input, chan error,
) {
	t.Helper()
	peer := NewMockManagedDriver(gomock.NewController(t))
	handle := NewMockAgentHandle(gomock.NewController(t))
	opened := make(chan fixtureOpen, 1)
	submitted := make(chan uc.Input, 1)
	release := make(chan error, 1)
	prepared := uc.PreparedLaunch{
		Driver:           driver.CodexAppServer,
		HandlerID:        "fixture",
		InstalledVersion: "1",
		Snapshot:         []byte("{}"),
		ManagedAgent:     "",
	}
	peer.EXPECT().PrepareManaged(gomock.Any(), gomock.Any(), dir).Return(prepared, nil).Times(1)
	overflow := strings.HasPrefix(scenario, "starting-overflow-")
	resumes := 1
	if scenario == "starting-restart" {
		resumes = 2
	}
	peer.EXPECT().ValidateSaved(prepared).Return(nil).Times(resumes)
	peer.EXPECT().PrepareResume(gomock.Any(), prepared, dir).Return(prepared, nil).Times(resumes)
	if scenario != "starting-failure" {
		handle.EXPECT().ConfirmResume(gomock.Any(), gomock.Any()).Return(nil).Times(resumes)
	}
	peer.EXPECT().OpenManaged(gomock.Any(), prepared, gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, _ uc.PreparedLaunch, req uc.ManagedOpen,
			events chan<- uc.DriverEvent,
		) (uc.AgentHandle, error) {
			if req.Request.BackendID == "" {
				if err := uc.NewBackendBoundEvent(req.Request.Epoch, "native").Publish(ctx, events); err != nil {
					return nil, err
				}
			}
			select {
			case opened <- fixtureOpen{
				request:        req,
				events:         events,
				commandStarted: nil,
				steerStarted:   nil,
			}:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if scenario == "starting-failure" && req.Request.BackendID != "" {
				select {
				case err := <-release:
					return nil, err
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return handle, nil
		}).
		AnyTimes()
	handle.EXPECT().Close().Return(nil).AnyTimes()
	if scenario != "starting-failure" && scenario != "starting-refusal" {
		submissions := 1
		if overflow {
			submissions++
		}
		handle.EXPECT().Submit(gomock.Any(), gomock.Any(), false).
			DoAndReturn(func(ctx context.Context, in uc.Input, _ bool) error {
				select {
				case submitted <- in:
				case <-ctx.Done():
					return ctx.Err()
				}
				select {
				case err := <-release:
					return err
				case <-ctx.Done():
					return ctx.Err()
				}
			}).Times(submissions)
	}
	return peer, opened, submitted, release
}

// receiveStarting waits for an explicit fixture signal rather than sleeping.
func receiveStarting[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		var zero T
		return zero
	}
}

// assertStartingControls checks the public view before the new handle is ready.
func assertStartingControls(t *testing.T, current *operator.WebChat, pending bool) {
	t.Helper()
	require.Equal(t, "starting", current.Status)
	require.Equal(t, !pending, current.CanSend)
	require.Equal(t, new(true), current.Controls.CanEditSettings)
	require.False(t, current.Controls.CanSelectWorkflow)
	require.Equal(t, pending, current.Controls.CanQueue)
	require.False(t, current.Controls.CanResume)
	require.False(t, current.Controls.CanSteer)
	require.False(t, current.Controls.Steer)
	require.Nil(t, current.Controls.SteerImages)
	require.Nil(t, current.Controls.Effective)
	if len(current.Controls.Models) > 0 {
		require.Equal(t, new(true), current.Controls.Provisional)
	}
	require.Empty(t, current.Controls.Commands)
	require.Zero(t, current.Controls.CapabilityRevision)
	require.Equal(t, &operator.WebImageLimits{}, current.Controls.Images)
}

// checkStartingUpload exercises startup controls and cold-send starting durability.
func checkStartingUpload(
	t *testing.T, ctx context.Context, scenario, id string, message operator.WebMessage,
	client func() *operator.ClientWithResponses, snapshot func() *operator.WebTaskResponse,
	open func() fixtureOpen, list func(fixtureOpen), watch func(int64, string), restart func(),
	submitted <-chan uc.Input, release chan<- error,
) {
	t.Helper()
	// Arrange a starting handle that has not listed tools.
	peer := open()
	assertStartingControls(t, snapshot().Chat, false)
	if strings.HasPrefix(scenario, "starting-overflow-") {
		checkReopenedOverflow(
			t,
			ctx,
			scenario,
			id,
			message,
			client,
			snapshot,
			peer,
			open,
			list,
			watch,
			restart,
			submitted,
			release,
		)
		return
	}
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	var images [][]byte
	if scenario != "starting-text" {
		images = [][]byte{data.Bytes()}
	}
	// Act by attempting Queue while initial startup is still idle.
	blockedQueue, err := upload.QueueMessage(ctx, t, client(), id, operator.WebQueuedMessage{
		Binding:     nil,
		OperationId: "blocked-starting-queue",
		Text:        message.Text,
	})
	require.NoError(t, err)
	require.NotNil(t, blockedQueue.JSON409, string(blockedQueue.Body))

	// Arrange a released chat with retained vision capability before cold-sending.
	publishModel(t, ctx, peer, 1, "initial", 1)
	list(peer)
	watch(0, "ready")
	restart()
	// Assert restart released the idle chat and re-enabled direct Send.
	require.Equal(t, "released", snapshot().Chat.Status)
	require.True(t, snapshot().Chat.CanSend)

	// Act by cold-sending from released so the new epoch enters starting with a pending turn.
	sent, err := upload.SendMessage(ctx, t, client(), id, message, images...)
	// Assert the direct attempt is admitted before listing and switches controls to Queue.
	require.NoError(t, err)
	require.NotNil(t, sent.JSON202, string(sent.Body))
	starting := snapshot().Chat
	assertStartingControls(t, starting, true)
	require.Equal(t, new("preparing"), starting.Delivery)
	require.Equal(t, sent.JSON202.AttemptId, starting.AttemptId)
	peer = open()

	if scenario == "starting-failure" {
		// Act by failing the in-progress open after cold Send committed.
		release <- errors.New("fixture startup failure")
		watch(0, "failed")
		// Assert the input receipt reports failure without consuming the image and marks launch_failed.
		failed := snapshot().Chat
		require.Equal(t, new(true), failed.LaunchFailed)
		assertStartingRefusal(t, ctx, client(), failed, message, data.Bytes(), "failed")
		return
	}
	if scenario == "starting-restart" {
		// Act by restarting over the durable pre-dispatch state.
		restart()
		peer = open()
		// Assert recovery opens a fresh epoch but keeps the original pending attempt.
		recovered := snapshot().Chat
		assertStartingControls(t, recovered, true)
		require.Greater(t, recovered.Epoch, starting.Epoch)
		require.Equal(t, starting.AttemptId, recovered.AttemptId)
	}
	if scenario == "starting-images" {
		checkStartingQueueEdit(t, ctx, client(), id, data.Bytes(), snapshot)
	}

	// Act by advertising capabilities while tools are still unlisted.
	count := int32(1)
	if scenario == "starting-refusal" {
		count = 0
	}
	publishModel(t, ctx, peer, 1, "discovered", count)
	// Assert discovery has not yet changed the public controls.
	assertStartingControls(t, snapshot().Chat, true)

	// Act by finishing readiness and allowing the actor to dispatch.
	list(peer)
	if scenario == "starting-refusal" {
		watch(0, "ready")
		// Assert the live handle survives strict preflight by holding the unsent prompt in the paused queue.
		current := snapshot().Chat
		require.Equal(t, "ready", current.Status)
		require.Nil(t, current.Delivery)
		require.Nil(t, current.Error)
		require.Equal(t, new(false), current.LaunchFailed)
		require.Equal(t, starting.Epoch, current.Epoch)
		require.True(t, current.CanSend)
		require.EqualValues(t, 1, current.Controls.CapabilityRevision)
		require.Nil(t, current.Controls.Images)
		require.True(t, current.Controls.Paused)
		require.NotNil(t, current.Controls.Hold)
		require.Equal(t, operator.WebHoldNoticeKind("image_limit"), current.Controls.Hold.Kind)
		require.Len(t, current.Controls.Queue, 1)
		require.Equal(t, current.Controls.Queue[0].Id, current.Controls.Hold.ItemId)
		require.Equal(t, message.Text, current.Controls.Queue[0].Text)
		require.Len(t, current.Controls.Queue[0].Images, 1)
		stored, imgErr := client().GetMessageImageWithResponse(ctx, id, current.Controls.Queue[0].Images[0].Id)
		require.NoError(t, imgErr)
		require.Equal(t, http.StatusOK, stored.StatusCode())
		require.Equal(t, data.Bytes(), stored.Body)
		receipt, recErr := client().GetOperationWithResponse(ctx, message.OperationId)
		require.NoError(t, recErr)
		require.NotNil(t, receipt.JSON200)
		require.Equal(t, chat.Done, receipt.JSON200.Disposition)
		require.Nil(t, receipt.JSON200.Delivery)
		return
	}
	in := receiveStarting(t, ctx, submitted)
	// Assert the original attempt and uploaded bytes reach the driver; the oversized group stays queued.
	require.Equal(t, *starting.AttemptId, in.AttemptID)
	require.Equal(t, message.Text, in.Text)
	require.Len(t, in.Images, len(images))
	if len(images) != 0 {
		require.Equal(t, images[0], in.Images[0].Data)
	}
	if scenario == "starting-images" {
		current := snapshot().Chat.Controls
		require.False(t, current.Paused)
		require.Equal(t, new(true), current.Editing)
		require.Equal(t, new(current.Queue[0].Id), current.EditItemId)
		require.Nil(t, current.Overflow)
		require.Len(t, current.Queue, 1)
		require.Len(t, current.Queue[0].Images, 5)
	}
	// Act by acknowledging and settling the original active input.
	for _, kind := range []uc.DriverEventKind{uc.GuidedInputSent, uc.TurnAccepted} {
		require.NoError(
			t,
			uc.NewBarrierEvent(kind, peer.request.Request.Epoch).ForAttempt(in.AttemptID).Publish(ctx, peer.events),
		)
	}
	release <- nil
	require.NoError(
		t,
		uc.NewSettlementEvent(peer.request.Request.Epoch, execution.Settlement{}).ForAttempt(in.AttemptID).
			Publish(ctx, peer.events),
	)
	watch(0, "ready")
	if scenario == "starting-images" {
		// Act by releasing the hold; the newly eligible oversized group now imposes a recovery pause.
		item := snapshot().Chat.Controls.Queue[0]
		guard := operator.WebPauseQueue{
			EditOwner:   "tab",
			OperationId: "release-starting",
			ItemId:      item.Id,
			Revision:    item.Revision,
		}
		canceled, e := client().CancelEditWithResponse(ctx, id, guard)
		require.NoError(t, e)
		require.NotNil(t, canceled.JSON202)
		overflow := snapshot().Chat.Controls
		require.True(t, overflow.Paused)
		require.NotNil(t, overflow.Overflow)
		item = overflow.Queue[0]
		guard.OperationId, guard.Revision = "rehold-starting", item.Revision
		held, e := client().PauseQueueWithResponse(ctx, id, guard)
		require.NoError(t, e)
		require.NotNil(t, held.JSON202)
		item = snapshot().Chat.Controls.Queue[0]
		corrected, e := upload.EditQueuedMessage(ctx, t, client(), id, item.Id, operator.WebEditMessage{
			Binding:     nil,
			EditOwner:   "tab",
			OperationId: "correct-starting",
			Text:        item.Text,
			ImageIds:    []string{item.Images[0].Id},
			Revision:    *held.JSON202.Revision,
		})
		// Assert correction uses the original item guard and keeps the separate recovery pause.
		require.NoError(t, e)
		require.NotNil(t, corrected.JSON202)
		fixed := snapshot().Chat.Controls
		require.Equal(t, new(false), fixed.Editing)
		require.True(t, fixed.Paused)
		require.Nil(t, fixed.Overflow)
		require.Equal(t, item.Id, fixed.Queue[0].Id)
		require.Equal(t, item.Images[:1], fixed.Queue[0].Images)
	}
	// Assert the original receipt completed after readiness, including after daemon restart.
	receipt, err := client().GetOperationWithResponse(ctx, message.OperationId)
	require.NoError(t, err)
	require.NotNil(t, receipt.JSON200)
	require.Equal(t, "completed", receipt.JSON200.Disposition)
	require.Equal(t, new("acknowledged"), receipt.JSON200.Delivery)
	if scenario == "starting-images" {
		// Assert correction did not dispatch the queue automatically when the first turn settled.
		fixed := snapshot().Chat.Controls
		require.True(t, fixed.Paused)
		require.True(t, fixed.CanResume)
		require.Len(t, fixed.Queue, 1)
	}
}

// checkReopenedOverflow verifies durable encoded rejection evidence over a restored handle epoch.
func checkReopenedOverflow(
	t *testing.T, ctx context.Context, scenario, id string, message operator.WebMessage,
	client func() *operator.ClientWithResponses, snapshot func() *operator.WebTaskResponse,
	peer fixtureOpen, open func() fixtureOpen, list func(fixtureOpen), watch func(int64, string), restart func(),
	submitted <-chan uc.Input, release chan<- error,
) {
	t.Helper()
	// Arrange a ready chat with the initial default model.
	model := "vision"
	if scenario == "starting-overflow-unnamed" {
		model = ""
	}
	publishModel(t, ctx, peer, 1, model, 1)
	list(peer)
	watch(0, "ready")
	// Act by sending a text turn and queueing a successor on that initial model.
	first, err := upload.SendMessage(ctx, t, client(), id, message)
	require.NoError(t, err)
	require.NotNil(t, first.JSON202)
	queued, err := upload.QueueMessage(ctx, t, client(), id, operator.WebQueuedMessage{
		Binding:     nil,
		OperationId: "encoded-head",
		Text:        "later",
	})
	require.NoError(t, err)
	require.NotNil(t, queued.JSON202)
	turn := receiveStarting(t, ctx, submitted)
	for _, kind := range []uc.DriverEventKind{uc.GuidedInputSent, uc.TurnAccepted} {
		require.NoError(t, uc.NewBarrierEvent(kind, peer.request.Request.Epoch).ForAttempt(turn.AttemptID).
			Publish(ctx, peer.events))
	}
	release <- nil
	require.NoError(t, uc.NewSettlementEvent(peer.request.Request.Epoch, execution.Settlement{}).
		ForAttempt(turn.AttemptID).Publish(ctx, peer.events))

	// Act by rejecting the queued group's encoded request before the write barrier.
	next := receiveStarting(t, ctx, submitted)
	require.Equal(t, "later", next.Text)
	release <- uc.OverflowError{Cause: errors.New("fixture encoded overflow")}
	watch(0, "ready")
	// Assert the rejected group is restored under a persisted recovery pause.
	prior := snapshot().Chat.Controls
	require.True(t, prior.Paused)
	require.NotNil(t, prior.Overflow)
	require.Len(t, prior.Queue, 1)

	// Act by restoring the daemon and explicitly reopening the released chat.
	restart()
	released := snapshot().Chat
	require.Equal(t, "released", released.Status)
	require.Equal(t, prior.Overflow, released.Controls.Overflow)
	reopened, err := client().OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "reopen-overflow"})
	require.NoError(t, err)
	require.NotNil(t, reopened.JSON202)
	peer = open()
	assertStartingControls(t, snapshot().Chat, false)
	require.Equal(t, prior.Overflow, snapshot().Chat.Controls.Overflow)
	different := scenario == "starting-overflow-different"
	if different {
		model = "other"
	}
	publishModel(t, ctx, peer, 1, model, 1)
	list(peer)
	watch(0, "ready")
	// Assert the new snapshot keeps evidence only for the same model, including an unnamed default.
	current := snapshot().Chat.Controls
	require.Equal(t, prior.Queue, current.Queue)
	require.True(t, current.Paused)
	if different {
		require.Nil(t, current.Overflow)
		require.True(t, current.CanResume)
		return
	}
	require.Equal(t, prior.Overflow, current.Overflow)
	require.False(t, current.CanResume)

	// Act by withdrawing the original head.
	head := current.Queue[0]
	withdrawn, err := client().WithdrawMessageWithResponse(ctx, id, head.Id, &operator.WithdrawMessageParams{
		OperationId: "remove-encoded-head",
		Revision:    head.Revision,
	})
	// Assert the evidence is cleared when the offending head is gone.
	require.NoError(t, err)
	require.NotNil(t, withdrawn.JSON202)
	require.Nil(t, snapshot().Chat.Controls.Overflow)
}

// assertStartingRefusal checks the attempt and its durable receipt after pre-dispatch failure.
func assertStartingRefusal(
	t *testing.T, ctx context.Context, c *operator.ClientWithResponses,
	current *operator.WebChat, message operator.WebMessage, image []byte, status string,
) {
	t.Helper()
	require.Equal(t, status, current.Status)
	require.Equal(t, new("refused"), current.Delivery)
	receipt, err := c.GetOperationWithResponse(ctx, message.OperationId)
	require.NoError(t, err)
	require.NotNil(t, receipt.JSON200)
	require.Equal(t, "failed", receipt.JSON200.Disposition)
	require.Equal(t, current.Delivery, receipt.JSON200.Delivery)
	require.Equal(t, new(message.Text), receipt.JSON200.Text)
	require.NotNil(t, receipt.JSON200.Error)
	require.NotNil(t, receipt.JSON200.Images)
	require.Len(t, *receipt.JSON200.Images, 1)
	stored, err := c.GetMessageImageWithResponse(ctx, receipt.JSON200.TaskId, (*receipt.JSON200.Images)[0].Id)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, stored.StatusCode())
	require.Equal(t, image, stored.Body)
}

// checkStartingQueueEdit verifies provisional admission for uploads and retained parts.
func checkStartingQueueEdit(
	t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id string, small []byte,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange an SVG to add to four PNGs while the backend is still discovering capabilities.
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`)
	// Act by queueing four PNGs while the first turn is pending.
	queued, err := upload.QueueMessage(ctx, t, c, id, operator.WebQueuedMessage{
		Binding:     nil,
		OperationId: "queue-starting",
		Text:        "later",
	}, small, small, small, small)
	// Assert the follow-up retains its inputs while the first turn is pending.
	require.NoError(t, err)
	require.NotNil(t, queued.JSON202, string(queued.Body))
	item := snapshot().Chat.Controls.Queue[0]
	require.Len(t, item.Images, 4)

	// Arrange ownership of the exact item revision.
	hold, err := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "hold-starting",
		ItemId:      item.Id,
		Revision:    item.Revision,
	})
	require.NoError(t, err)
	require.NotNil(t, hold.JSON202)
	kept := []string{item.Images[0].Id, item.Images[1].Id, item.Images[2].Id, item.Images[3].Id}
	edit := operator.WebEditMessage{
		Binding:     nil,
		EditOwner:   "tab",
		OperationId: "edit-starting",
		Text:        "edited",
		ImageIds:    append(kept, ""),
		Revision:    *hold.JSON202.Revision,
	}
	// Act by adding the SVG alongside the four retained PNGs.
	saved, err := upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit, svg)
	// Assert all five images remain queued and the new part is served as sandboxed SVG.
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))
	current := snapshot().Chat.Controls.Queue[0]
	require.Equal(t, item.Id, current.Id)
	require.Equal(t, edit.Text, current.Text)
	require.Len(t, current.Images, 5)
	require.Equal(t, item.Images, current.Images[:len(item.Images)])
	stored, err := c.GetMessageImageWithResponse(ctx, id, current.Images[4].Id)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, stored.StatusCode())
	require.Equal(t, svg, stored.Body)
	require.Equal(t, "image/svg+xml", stored.HTTPResponse.Header.Get("Content-Type"))
	require.Equal(t, "nosniff", stored.HTTPResponse.Header.Get("X-Content-Type-Options"))
	require.Contains(t, stored.HTTPResponse.Header.Get("Content-Security-Policy"), "sandbox")

	// Arrange an active editor that spans capability discovery.
	hold, err = c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "hold-through-readiness",
		ItemId:      current.Id,
		Revision:    current.Revision,
	})
	require.NoError(t, err)
	require.NotNil(t, hold.JSON202)
}

// TestWorkbenchUploadValidation rejects invalid content before attempting task admission.
func TestWorkbenchUploadValidation(t *testing.T) {
	t.Parallel()
	// Arrange a non-image, an empty upload, and a PNG truncated inside its header.
	ctx := t.Context()
	daemon, stop := startWebMonitorDaemon(t, ctx, "server: {port: 0, state_dir: state}\n")
	defer stop()
	c, err := operator.NewClientWithResponses("http://" + daemon.Addr())
	require.NoError(t, err)
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	for _, data := range [][]byte{[]byte("plain text"), {}, data.Bytes()[:16]} {
		// Act through the public operation, not a decoder helper.
		r, e := upload.QueueMessage(ctx, t, c, "absent", operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "invalid",
			Text:        "text",
		}, data)
		// Assert the whole message is rejected and the appropriate field is identified.
		require.NoError(t, e)
		require.NotNil(t, r.JSON400, string(r.Body))
		require.Equal(t, new("images"), r.JSON400.Field)
	}
}

// TestWorkbenchUploadMiddlewareOnBothMounts verifies upload middleware runs on shared and dedicated mounts.
func TestWorkbenchUploadMiddlewareOnBothMounts(t *testing.T) {
	t.Parallel()
	for name, web := range map[string]string{"shared": "", "dedicated": "  web: {host: 127.0.0.1, port: 0}\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange a daemon with either the shared or dedicated web listener and one valid PNG attachment.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			daemon, stop := startWebMonitorDaemon(t, ctx, "server:\n  port: 0\n  state_dir: state\n"+web)
			defer stop()
			base := "http://" + daemon.WebAddr() + "/api/v1/web/tasks/absent/"
			httpClient := newTestHTTPClient(t)
			var pngFile bytes.Buffer
			require.NoError(t, png.Encode(&pngFile, image.NewRGBA(image.Rect(0, 0, 1, 1))))
			message := operator.WebQueuedMessage{
				Binding:     nil,
				OperationId: "upload",
				Text:        "hello",
			}
			edit := operator.WebEditMessage{
				Binding:     nil,
				EditOwner:   "tab",
				OperationId: "edit",
				Text:        "hello",
				Revision:    1,
				ImageIds:    []string{""},
			}
			for _, route := range []struct {
				method   string
				path     string
				metadata any
			}{
				{method: http.MethodPost, path: "messages", metadata: message},
				{method: http.MethodPost, path: "queue", metadata: message},
				{method: http.MethodPatch, path: "queue/1", metadata: edit},
			} {
				// Act by sending a non-multipart body that the upload middleware must reject before handlers run.
				badReq, err := http.NewRequestWithContext(
					ctx, route.method, base+route.path, strings.NewReader(`{}`),
				)
				require.NoError(t, err)
				badReq.Header.Set("Content-Type", "application/json")
				badResp, err := httpClient.Do(badReq)
				require.NoError(t, err)
				var errDetail operator.WebCommandError
				decodeErr := json.UnmarshalRead(badResp.Body, &errDetail)
				closeBody(t, badResp)
				// Assert non-multipart upload requests are rejected by validateMultipart with a structured images error.
				require.Equal(t, http.StatusBadRequest, badResp.StatusCode, route.path)
				require.NoError(t, decodeErr, route.path)
				require.NotEmpty(t, errDetail.Error, route.path)
				require.NotNil(t, errDetail.Field, route.path)
				require.Equal(t, "images", *errDetail.Field, route.path)

				// Act by sending a valid multipart upload to verify it passes middleware into task validation.
				media, body := upload.Body(t, route.metadata, pngFile.Bytes())
				goodReq, err := http.NewRequestWithContext(ctx, route.method, base+route.path, body)
				require.NoError(t, err)
				goodReq.Header.Set("Content-Type", media)
				goodResp, err := httpClient.Do(goodReq)
				require.NoError(t, err)
				closeBody(t, goodResp)
				// Assert valid multipart uploads reach normal task validation (409 for an absent task).
				require.Equal(t, http.StatusConflict, goodResp.StatusCode, route.path)
			}
		})
	}
}
