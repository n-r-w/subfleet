//go:build integration

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"net"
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
	publishModel(t, ctx, open, 1, "vision", chat.MaxImages)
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
	require.EqualValues(t, 1, released.Controls.Images.MaxCount)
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
	// Assert the released item can still be edited at its previous revision.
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
		Revision:    item.Revision,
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
	pauseEdit := func(op string) {
		p, e := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
			EditOwner:   "tab",
			OperationId: op,
			ItemId:      item.Id,
			Revision:    controls.Queue[0].Revision,
		})
		require.NoError(t, e)
		require.NotNil(t, p.JSON202)
	}
	pauseEdit("hold-remove")
	edit.OperationId = "remove-first"
	edit.Revision = controls.Queue[0].Revision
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
	require.EqualValues(t, 1, snapshot().Chat.Controls.Images.MaxCount)
	// Assert the claim is held intact and no Submit ran.
	controls = snapshot().Chat.Controls
	require.True(t, controls.Paused)
	require.Len(t, controls.Queue, 1)
	require.Equal(t, item.Images[1:], controls.Queue[0].Images)

	// Arrange a text-only model in the same live session.
	publishModel(t, ctx, next, 2, "text", 0)
	require.Nil(t, snapshot().Chat.Controls.Images)

	// Act by editing the caption and removing one more image on the text-only handle.
	pauseEdit("hold-caption")
	edit.ImageIds = []string{item.Images[2].Id}
	edit.OperationId, edit.Text = "caption", "updated caption"
	edit.Revision = controls.Queue[0].Revision
	saved, err = upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit)
	// Assert the edit succeeds without granting permission to upload or send an image.
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))
	controls = snapshot().Chat.Controls
	require.Equal(t, edit.Text, controls.Queue[0].Text)
	require.Equal(t, item.Images[2:], controls.Queue[0].Images)
	// Act by trying to add a new image alongside the retained part.
	pauseEdit("hold-append")
	edit.OperationId, edit.Revision = "append", controls.Queue[0].Revision
	edit.ImageIds = append(edit.ImageIds, "")
	replaced, err = upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit, data.Bytes())
	// Assert the unsupported upload is still rejected.
	require.NoError(t, err)
	require.NotNil(t, replaced.JSON409)

	// Act by trying to deliver the edited message.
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
	require.False(t, current.CanSend)
	require.False(t, current.Controls.CanSelectWorkflow)
	require.Equal(t, pending, current.Controls.CanQueue)
	require.False(t, current.Controls.CanResume)
	require.False(t, current.Controls.CanSteer)
	require.False(t, current.Controls.Steer)
	require.Nil(t, current.Controls.SteerImages)
	require.Empty(t, current.Controls.Models)
	require.Empty(t, current.Controls.Commands)
	require.Zero(t, current.Controls.CapabilityRevision)
	require.NotNil(t, current.Controls.Images)
	require.EqualValues(t, chat.MaxImages, current.Controls.Images.MaxCount)
	require.EqualValues(t, chat.MaxTotalBytes, current.Controls.Images.MaxTotalBytes)
}

// checkStartingUpload exercises idle-starting send blocking and cold-send starting durability.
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
	// Act by attempting Send and Queue while initial startup is still idle.
	blocked := message
	blocked.OperationId = "blocked-starting-send"
	blockedSend, err := upload.SendMessage(ctx, t, client(), id, blocked, images...)
	// Assert idle startup rejects both Send and Queue with 409 Conflict.
	require.NoError(t, err)
	require.NotNil(t, blockedSend.JSON409, string(blockedSend.Body))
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
		// Assert the input receipt reports failure without consuming the image.
		assertStartingRefusal(t, ctx, client(), snapshot().Chat, message, data.Bytes(), "failed")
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
	count := 1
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
		// Assert the live handle survives strict preflight without a driver submission.
		current := snapshot().Chat
		assertStartingRefusal(t, ctx, client(), current, message, data.Bytes(), "ready")
		require.Equal(t, starting.Epoch, current.Epoch)
		require.True(t, current.CanSend)
		require.EqualValues(t, 1, current.Controls.CapabilityRevision)
		require.Nil(t, current.Controls.Images)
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
		require.True(t, current.Paused)
		require.Equal(t, new(true), current.Editing)
		require.NotNil(t, current.Overflow)
		require.Len(t, current.Queue, 1)
		require.Len(t, current.Queue[0].Images, chat.MaxImages)
		// Act with the editor that held the item before readiness.
		item := current.Queue[0]
		corrected, e := upload.EditQueuedMessage(ctx, t, client(), id, item.Id, operator.WebEditMessage{
			Binding:     nil,
			EditOwner:   "tab",
			OperationId: "correct-starting",
			Text:        item.Text,
			ImageIds:    []string{item.Images[0].Id},
			Revision:    item.Revision,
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

// checkStartingQueueEdit verifies host admission for both fresh and retained image parts.
func checkStartingQueueEdit(
	t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id string, small []byte,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange three images that fit host limits together but cannot fit a fourth of the same size.
	var large bytes.Buffer
	encoder := png.Encoder{
		CompressionLevel: png.NoCompression,
		BufferPool:       nil,
	}
	require.NoError(t, encoder.Encode(&large, image.NewRGBA(image.Rect(0, 0, 960, 960))))
	require.LessOrEqual(t, 3*large.Len()+len(small), chat.MaxTotalBytes)
	require.Greater(t, 4*large.Len(), chat.MaxTotalBytes)
	// Act by queueing the three images while the first turn is pending.
	queued, err := upload.QueueMessage(ctx, t, c, id, operator.WebQueuedMessage{
		Binding:     nil,
		OperationId: "queue-starting",
		Text:        "later",
	}, large.Bytes(), large.Bytes(), large.Bytes())
	// Assert the follow-up retains its inputs while the first turn is pending.
	require.NoError(t, err)
	require.NotNil(t, queued.JSON202, string(queued.Body))
	item := snapshot().Chat.Controls.Queue[0]
	require.Len(t, item.Images, 3)

	// Arrange ownership of the exact item revision.
	hold, err := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "hold-starting",
		ItemId:      item.Id,
		Revision:    item.Revision,
	})
	require.NoError(t, err)
	require.NotNil(t, hold.JSON202)
	kept := []string{item.Images[0].Id, item.Images[1].Id, item.Images[2].Id}
	edit := operator.WebEditMessage{
		Binding:     nil,
		EditOwner:   "tab",
		OperationId: "too-many",
		Text:        "edited",
		ImageIds:    append(kept, ""),
		Revision:    item.Revision,
	}
	// Act with a valid multipart upload whose resolved edit exceeds host limits.
	rejected, err := upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit, large.Bytes())
	// Assert the combined cap rejects the edit without mutating the item.
	require.NoError(t, err)
	require.NotNil(t, rejected.JSON409, string(rejected.Body))
	require.Equal(t, item, snapshot().Chat.Controls.Queue[0])

	// Act with just one new image alongside the three retained parts.
	edit.ImageIds, edit.OperationId = append(kept, ""), "edit-starting"
	saved, err := upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit, small)
	// Assert the same item now has four images and remains queued.
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))
	current := snapshot().Chat.Controls.Queue[0]
	require.Equal(t, item.Id, current.Id)
	require.Equal(t, edit.Text, current.Text)
	require.Len(t, current.Images, chat.MaxImages)
	require.Equal(t, item.Images, current.Images[:len(item.Images)])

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
	// Arrange a valid PNG, a truncated body and an oversized IHDR with a correct checksum.
	ctx := t.Context()
	daemon, stop := startWebMonitorDaemon(t, ctx, "server: {port: 0, state_dir: state}\n")
	defer stop()
	c, err := operator.NewClientWithResponses("http://" + daemon.Addr())
	require.NoError(t, err)
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	good := data.Bytes()
	large := bytes.Clone(good)
	binary.BigEndian.PutUint32(large[16:], 24000001)
	binary.BigEndian.PutUint32(large[29:], crc32.ChecksumIEEE(large[12:29]))
	tooBig := make([]byte, (5<<20)+1)
	file := tooBig[:5<<20]
	copy(file, good)
	for _, tc := range []struct {
		text, field string
		files       [][]byte
	}{
		{" /stop ", "text", [][]byte{[]byte("not an image")}},
		{"text", "images", [][]byte{[]byte("<svg/>")}},
		{"text", "images", [][]byte{good[:len(good)-5]}},
		{"text", "images", [][]byte{large}},
		{"text", "images", [][]byte{good, good, good, good, good}},
		{"text", "images", [][]byte{tooBig}},
		{"text", "images", [][]byte{file, file, file[:(2<<20)+1]}},
	} {
		// Act through the public operation, not a decoder helper.
		r, e := upload.QueueMessage(ctx, t, c, "absent", operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "invalid",
			Text:        tc.text,
		}, tc.files...)
		// Assert the whole message is rejected and the appropriate field is identified.
		require.NoError(t, e)
		require.NotNil(t, r.JSON400, string(r.Body))
		require.Equal(t, &tc.field, r.JSON400.Field)
	}
}

// TestWorkbenchSlowUpload lets a normal request expire while an upload is still streaming on each mount.
func TestWorkbenchSlowUpload(t *testing.T) {
	t.Parallel()
	for name, web := range map[string]string{"shared": "", "dedicated": "  web: {host: 127.0.0.1, port: 0}\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange an upload that has already reached its generated handler.
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			daemon, stop := startWebMonitorDaemon(t, ctx, "server:\n  port: 0\n  state_dir: state\n"+web)
			defer stop()
			addr := daemon.WebAddr()
			begin := func(method, path, media string, size int) (net.Conn, *bufio.Reader) {
				conn, err := new(net.Dialer).DialContext(ctx, "tcp", addr)
				require.NoError(t, err)
				t.Cleanup(func() { _ = conn.Close() })
				deadline, _ := ctx.Deadline()
				require.NoError(t, conn.SetDeadline(deadline))
				_, err = fmt.Fprintf(
					conn,
					"%s /api/v1/web/tasks/absent/%s HTTP/1.1\r\nHost: %s\r\nContent-Type: %s\r\n"+
						"Content-Length: %d\r\nExpect: 100-continue\r\nConnection: close\r\n\r\n",
					method, path,
					addr,
					media,
					size,
				)
				require.NoError(t, err)
				reader := bufio.NewReader(conn)
				response, err := http.ReadResponse(reader, nil)
				require.NoError(t, err)
				closeBody(t, response)
				require.Equal(t, http.StatusContinue, response.StatusCode)
				return conn, reader
			}
			var pngFile bytes.Buffer
			require.NoError(t, png.Encode(&pngFile, image.NewRGBA(image.Rect(0, 0, 1, 1))))
			slow := func(method, path string, metadata any) func() {
				media, body := upload.Body(t, metadata, pngFile.Bytes())
				conn, reader := begin(method, path, media, body.Len())
				offset := bytes.Index(body.Bytes(), pngFile.Bytes())
				require.Positive(t, offset)
				_, err := conn.Write(body.Next(offset + 1))
				require.NoError(t, err)
				return func() {
					_, writeErr := body.WriteTo(conn)
					require.NoError(t, writeErr)
					result, readErr := http.ReadResponse(reader, nil)
					require.NoError(t, readErr)
					closeBody(t, result)
					require.Equal(t, http.StatusConflict, result.StatusCode, path)
				}
			}
			message := operator.WebQueuedMessage{
				Binding:     nil,
				OperationId: "slow",
				Text:        "late",
			}
			send := slow(http.MethodPost, "messages", message)
			queue := slow(http.MethodPost, "queue", message)
			edit := slow(http.MethodPatch, "queue/1", operator.WebEditMessage{
				Binding:     nil,
				EditOwner:   "tab",
				OperationId: "edit",
				Text:        "late",
				Revision:    1,
				ImageIds:    []string{""},
			})
			// Act only after an ordinary incomplete request times out, without sleeping.
			_, ordinary := begin(http.MethodPost, "open", "application/json", 20)
			expired, err := http.ReadResponse(ordinary, nil)
			require.NoError(t, err)
			closeBody(t, expired)
			require.Equal(t, http.StatusBadRequest, expired.StatusCode)
			// Assert every upload still reaches normal task validation.
			send()
			queue()
			edit()
		})
	}
}
