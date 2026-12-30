//go:build integration

package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// checkWorkingPause verifies versioned holds and unpause without claiming the current turn.
func checkWorkingPause(
	t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id string,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange a pending edit while another turn is still running.
	before := snapshot().Chat
	item := before.Controls.Queue[0]
	pause := operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "hold",
		ItemId:      item.Id,
		Revision:    item.Revision - 1,
	}
	// Act against the pre-edit revision.
	stale, err := c.PauseQueueWithResponse(ctx, id, pause)
	// Assert the stale target cannot hold unrelated work.
	require.NoError(t, err)
	require.NotNil(t, stale.JSON409)
	require.Equal(t, new("queue"), stale.JSON409.Field)
	require.Equal(t, before, snapshot().Chat)

	// Act with a current revision and replay the same operation.
	pause.Revision = item.Revision
	held, err := c.PauseQueueWithResponse(ctx, id, pause)
	require.NoError(t, err)
	require.NotNil(t, held.JSON202, string(held.Body))
	replay, err := c.PauseQueueWithResponse(ctx, id, pause)
	// Assert replay preserves the committed member fence without advancing the Queue twice.
	require.NoError(t, err)
	require.Equal(t, held.JSON202, replay.JSON202)
	require.Equal(t, "completed", held.JSON202.Disposition)
	controls := snapshot().Chat.Controls
	require.False(t, controls.Paused)
	require.Equal(t, new(item.Id), controls.EditItemId)
	require.False(t, controls.CanResume)
	require.Equal(t, before.Controls.QueueRevision+1, controls.QueueRevision)
	require.Equal(t, new(item.Revision+1), held.JSON202.Revision)
	item.Revision = *held.JSON202.Revision
	wantQueue := slices.Clone(before.Controls.Queue)
	wantQueue[0] = item
	require.Equal(t, wantQueue, controls.Queue)

	// Act with a second hold, then try the first tab's resume.
	pause.OperationId, pause.Revision = "hold-again", item.Revision
	again, err := c.PauseQueueWithResponse(ctx, id, pause)
	require.NoError(t, err)
	require.NotNil(t, again.JSON202)
	resume := operator.WebResumeQueue{
		OperationId: "unpause",
		Revision:    controls.QueueRevision,
	}
	old, err := c.ResumeQueueWithResponse(ctx, id, resume)
	// Assert a new hold invalidates the stale resume.
	require.NoError(t, err)
	require.NotNil(t, old.JSON409)
	conflict, err := old.JSON409.AsWebCommandError()
	require.NoError(t, err)
	require.Equal(t, new("queue"), conflict.Field)

	// Act with a fresh queue revision.
	resume.Revision++
	blocked, err := c.ResumeQueueWithResponse(ctx, id, resume)
	require.NoError(t, err)
	require.NotNil(t, blocked.JSON409)
	// Act by canceling the owning edit instead of resuming.
	pause.OperationId, pause.Revision = "cancel", *again.JSON202.Revision
	unpaused, err := c.CancelEditWithResponse(ctx, id, pause)
	require.NoError(t, err)
	require.NotNil(t, unpaused.JSON202, string(unpaused.Body))
	// Assert the receipt is not attached to the running attempt.
	require.Equal(t, "completed", unpaused.JSON202.Disposition)
	require.Nil(t, unpaused.JSON202.AttemptId)
	require.Nil(t, unpaused.JSON202.Delivery)
	require.Equal(t, new(item.Id), unpaused.JSON202.ItemId)
	require.Equal(t, new(item.Revision), unpaused.JSON202.Revision)
	after := snapshot().Chat
	require.False(t, after.Controls.Paused)
	require.Equal(t, before.AttemptId, after.AttemptId)
	require.Equal(t, wantQueue, after.Controls.Queue)
}

// checkQueue exercises admission races on the real writer and verifies every dispatch.
func checkQueue(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	id string,
	open fixtureOpen,
	submitted <-chan uc.Input,
	done chan<- error,
	snapshot func() *operator.WebTaskResponse,
	scenario string,
) {
	t.Helper()
	// Arrange A on the wire and three queued inputs. Replaying a lost reply must not append twice.
	appendItem := func(text string) int64 {
		b := operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: text,
			Text:        text,
		}
		r, e := upload.QueueMessage(ctx, t, c, id, b)
		require.NoError(t, e)
		require.NotNil(t, r.JSON202, string(r.Body))
		replay, e := upload.QueueMessage(ctx, t, c, id, b)
		require.NoError(t, e)
		require.NotNil(t, r.JSON202.QueueRevision)
		want := *r.JSON202
		want.QueueRevision = nil
		require.Equal(t, &want, replay.JSON202)
		return *r.JSON202.ItemId
	}
	// Act with a queue command immediately after the driver publishes progress.
	const part = "before queue"
	require.NoError(t, replyDelta(part).Publish(ctx, open.events))
	b := appendItem("B")
	// Assert the command cannot overtake the previous output.
	progress := snapshot().Timeline
	require.Equal(t, part, *progress[len(progress)-1].Chat.Text)
	remove, d := appendItem("C"), appendItem("D")
	require.Less(t, b, remove)
	require.Less(t, remove, d)
	// Act with blank queued edits and assert they are rejected.
	for _, blank := range []string{"   ", ""} {
		bad, e := upload.EditQueuedMessage(ctx, t, c, id, b, operator.WebEditMessage{
			Binding:     nil,
			EditOwner:   "tab",
			ImageIds:    []string{},
			OperationId: "bad",
			Revision:    1,
			Text:        blank,
		})
		require.NoError(t, e)
		require.NotNil(t, bad.JSON400)
	}
	// Act by queueing a previously reserved slash token as ordinary text and assert it persists.
	stopItem := appendItem("/stop")
	require.Greater(t, stopItem, d)
	queuedTexts := make([]string, 0, len(snapshot().Chat.Controls.Queue))
	for _, item := range snapshot().Chat.Controls.Queue {
		queuedTexts = append(queuedTexts, item.Text)
	}
	require.Contains(t, queuedTexts, "/stop")
	delStop, err := c.WithdrawMessageWithResponse(ctx, id, stopItem, &operator.WithdrawMessageParams{
		OperationId: "remove-stop",
		Revision:    1,
	})
	require.NoError(t, err)
	require.NotNil(t, delStop.JSON202)
	// Act from two tabs against the same item revision.
	hold, err := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "initial-edit",
		ItemId:      b,
		Revision:    1,
	})
	require.NoError(t, err)
	require.NotNil(t, hold.JSON202)
	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	for _, op := range []string{"left", "right"} {
		wg.Go(func() {
			r, e := upload.EditQueuedMessage(ctx, t, c, id, b, operator.WebEditMessage{
				Binding:     nil,
				EditOwner:   "tab",
				ImageIds:    []string{},
				OperationId: op,
				Text:        "B2",
				Revision:    *hold.JSON202.Revision,
			})
			if e != nil {
				statuses <- 0
				return
			}
			statuses <- r.StatusCode()
		})
	}
	wg.Wait()
	// Assert only one save wins and withdrawing C leaves order intact.
	require.ElementsMatch(t, []int{202, 409}, []int{<-statuses, <-statuses})
	withdraw, e := c.WithdrawMessageWithResponse(ctx, id, remove, &operator.WithdrawMessageParams{
		OperationId: "remove",
		Revision:    1,
	})
	require.NoError(t, e)
	require.NotNil(t, withdraw.JSON202)
	controls := snapshot().Chat.Controls
	require.Len(t, controls.Queue, 2)
	require.Equal(t, "B2", controls.Queue[0].Text)
	require.Equal(t, d, controls.Queue[1].Id)
	finish := func(attempt int64, failure error) {
		done <- nil
		event := uc.NewSettlementEvent(1, execution.Settlement{
			Response:     "done",
			Failure:      failure,
			Stopped:      false,
			NonResumable: false,
		}).ForAttempt(attempt)
		event.Ack = make(chan error, 1)
		require.NoError(t, event.Publish(ctx, open.events))
	}
	receive := func(text string) int64 {
		select {
		case next := <-submitted:
			require.Equal(t, text, next.Text)
			if text == "B2" {
				want := []uc.Prompt{{Text: "D", Images: nil}}
				if scenario == "pause" {
					want = append(want, uc.Prompt{
						Text:   "E",
						Images: nil,
					})
				}
				require.Equal(t, want, next.Trailing)
			} else if text == "H" {
				require.Empty(t, next.Trailing)
			} else if text == "I2" {
				require.Len(t, next.Images, 1)
				require.NotEmpty(t, next.Images[0].Data)
			}
			require.NoError(
				t,
				uc.NewBarrierEvent(uc.GuidedInputSent, 1).ForAttempt(next.AttemptID).Publish(ctx, open.events),
			)
			return next.AttemptID
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return 0
		}
	}
	require.NoError(t, uc.NewBarrierEvent(uc.TurnAccepted, 1).ForAttempt(1).Publish(ctx, open.events))
	var claimedRevision int64
	if scenario == "pause" {
		// Act after an accepted failure. A correction cannot release B or D.
		finish(1, errors.New("failure"))
		require.True(t, snapshot().Chat.Controls.Paused)
		fix, err := upload.SendMessage(ctx, t, c, id, operator.WebMessage{
			Binding:            nil,
			OperationId:        "fix",
			Text:               "Fix",
			SteerAttempt:       nil,
			Command:            nil,
			Epoch:              nil,
			CapabilityRevision: nil,
		})
		require.NoError(t, err)
		require.NotNil(t, fix.JSON202, string(fix.Body))
		n := receive("Fix")
		appendItem("E")
		finish(n, nil)
		// Assert explicit Resume is the only claim.
		held := snapshot().Chat.Controls
		require.True(t, held.Paused)
		require.Len(t, held.Queue, 3)
		claimedRevision = held.Queue[0].Revision
		resume, err := c.ResumeQueueWithResponse(ctx, id, operator.WebResumeQueue{
			OperationId: "go",
			Revision:    held.QueueRevision,
		})
		require.NoError(t, err)
		require.NotNil(t, resume.JSON202, string(resume.Body))
	} else {
		checkWorkingPause(t, ctx, c, id, snapshot)
		claimedRevision = snapshot().Chat.Controls.Queue[0].Revision
		finish(1, nil)
	}
	// Assert settlement and B's claim are inseparable; no late edit can reach the driver.
	late, e := upload.EditQueuedMessage(ctx, t, c, id, b, operator.WebEditMessage{
		Binding:     nil,
		EditOwner:   "tab",
		ImageIds:    []string{},
		OperationId: "late",
		Revision:    claimedRevision,
		Text:        "late",
	})
	require.NoError(t, e)
	require.NotNil(t, late.JSON409)
	// Act after the head was claimed.
	tooLate, err := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "late-pause",
		ItemId:      b,
		Revision:    claimedRevision,
	})
	// Assert the stale pause cannot hold D.
	require.NoError(t, err)
	require.NotNil(t, tooLate.JSON409)
	require.Equal(t, new("queue"), tooLate.JSON409.Field)

	// Act with a competing save against the next claim. Either ordering must match delivery.
	active := receive("B2")
	f := appendItem("F")
	paused, err := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "edit-race",
		ItemId:      f,
		Revision:    1,
	})
	require.NoError(t, err)
	require.NotNil(t, paused.JSON202)
	wg.Go(func() {
		saved, err := upload.EditQueuedMessage(ctx, t, c, id, f, operator.WebEditMessage{
			Binding:     nil,
			EditOwner:   "tab",
			ImageIds:    []string{},
			OperationId: "race",
			Text:        "F2",
			Revision:    *paused.JSON202.Revision,
		})
		if err != nil {
			statuses <- 0
			return
		}
		statuses <- saved.StatusCode()
	})
	finish(active, nil)
	wg.Wait()
	require.Equal(t, 202, <-statuses)
	expected := "F2"
	last := receive(expected)
	if scenario == "pause" {
		// Act by holding the last queued item before the current turn succeeds.
		appendItem("G")
		item := snapshot().Chat.Controls.Queue[0]
		hold, err := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
			EditOwner:   "tab",
			OperationId: "edit-hold",
			ItemId:      item.Id,
			Revision:    item.Revision,
		})
		require.NoError(t, err)
		require.NotNil(t, hold.JSON202)
		finish(last, nil)
		// Assert automatic dispatch lost the race and the edit target is unchanged.
		held := snapshot().Chat.Controls
		require.False(t, held.CanResume)
		require.Equal(t, new(item.Id), held.EditItemId)
		item.Revision = *hold.JSON202.Revision
		require.Equal(t, []operator.WebPendingMessage{item}, held.Queue)
		// Act by explicitly releasing the owning edit.
		released, err := c.CancelEditWithResponse(ctx, id, operator.WebPauseQueue{
			EditOwner:   "tab",
			OperationId: "release-last",
			ItemId:      item.Id,
			Revision:    item.Revision,
		})
		// Assert only the pending message is claimed.
		require.NoError(t, err)
		require.NotNil(t, released.JSON202)
		require.Equal(t, new(item.Id), released.JSON202.ItemId)
		activeG := receive("G")
		// Arrange another edit, then start a standalone command while the queue is held.
		guard := operator.WebPauseQueue{
			EditOwner:   "during-command",
			OperationId: "hold-K",
			ItemId:      appendItem("K"),
			Revision:    1,
		}
		pausedK, e := c.PauseQueueWithResponse(ctx, id, guard)
		require.NoError(t, e)
		require.NotNil(t, pausedK.JSON202)
		finish(activeG, nil)
		startSlowCommand(t, ctx, c, id, open, snapshot().Chat.Epoch)
		// Act by canceling while the native operation blocks the claim.
		guard.OperationId, guard.Revision = "cancel-K", *pausedK.JSON202.Revision
		canceled, e := c.CancelEditWithResponse(ctx, id, guard)
		require.NoError(t, e)
		require.NotNil(t, canceled.JSON202)
		require.Len(t, snapshot().Chat.Controls.Queue, 1)
		done <- nil
		// Assert the committed command completion wakes the next submission without Resume.
		finish(receive("K"), nil)
	} else {
		// Arrange a Save after the prefix is claimed, preserving the held member and its independent receipt.
		publishModel(t, ctx, open, 3, "vision", 1)
		appendItem("H")
		i := appendItem("I")
		hold := operator.WebPauseQueue{
			EditOwner:   "idle",
			OperationId: "hold-I",
			ItemId:      i,
			Revision:    1,
		}
		pausedI, e := c.PauseQueueWithResponse(ctx, id, hold)
		require.NoError(t, e)
		require.NotNil(t, pausedI.JSON202)
		finish(last, nil)
		next := receive("H")
		require.Equal(t, new(i), snapshot().Chat.Controls.EditItemId)
		var data bytes.Buffer
		require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))))
		edit := operator.WebEditMessage{
			Binding:     nil,
			EditOwner:   hold.EditOwner,
			OperationId: "save-I",
			Text:        "I2",
			ImageIds:    []string{""},
			Revision:    *pausedI.JSON202.Revision,
		}
		// Act twice as if the first response was lost.
		for range 2 {
			saved, saveErr := upload.EditQueuedMessage(ctx, t, c, id, i, edit, data.Bytes())
			require.NoError(t, saveErr)
			// Assert the edit stays complete independently of native delivery.
			require.NotNil(t, saved.JSON202, string(saved.Body))
			require.Equal(t, new(i), saved.JSON202.ItemId)
			require.Equal(t, new(edit.Revision+1), saved.JSON202.Revision)
			require.Nil(t, saved.JSON202.AttemptId)
			require.Equal(t, "completed", saved.JSON202.Disposition)
		}
		require.Len(t, snapshot().Chat.Controls.Queue, 1)
		finish(next, nil)
		next = receive("I2")
		// Arrange a second idle release with no content mutation.
		hold.ItemId, hold.OperationId, hold.EditOwner = appendItem("J"), "hold-J", "cancel-owner"
		p, e := c.PauseQueueWithResponse(ctx, id, hold)
		require.NoError(t, e)
		require.NotNil(t, p.JSON202)
		finish(next, nil)
		// Act by canceling and replaying the release.
		hold.OperationId, hold.Revision = "cancel-J", *p.JSON202.Revision
		for range 2 {
			canceled, cancelErr := c.CancelEditWithResponse(ctx, id, hold)
			require.NoError(t, cancelErr)
			require.NotNil(t, canceled.JSON202)
			require.Nil(t, canceled.JSON202.AttemptId)
		}
		// Assert only the new message starts.
		finish(receive("J"), nil)
	}
	view := snapshot()
	require.True(t, view.Chat.CanSend)
	require.Empty(t, view.Chat.Controls.Queue)
	require.False(t, view.Chat.Controls.Paused)
	// Assert a claimed item is traceable by its original stable message identity.
	byID := map[int64]string{}
	for _, ev := range view.Timeline {
		if ev.Kind == "ordinary_posted" {
			byID[*ev.Outgoing.MessageId] = ev.Outgoing.Text
		}
	}
	require.Equal(t, "B2", byID[b])
	require.Equal(t, "D", byID[d])
	require.Equal(t, expected, byID[f])
	require.NotContains(t, byID, remove)
}

// checkReplacement compares managed MCP and web replacement of the same task.
func checkReplacement(
	t *testing.T,
	ctx context.Context,
	open fixtureOpen,
	snapshot func() *operator.WebTaskResponse,
	replaceFromWorkbench func() string,
) {
	t.Helper()
	// Arrange a described run on the managed connection during an active turn.
	session := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
	defer func() { _ = session.Close() }()
	first := snapshot().Workflows[0]
	build := callMCPTool(t, ctx, session, "workflow_activate", map[string]any{
		"orchestrator_token": "managed", "workflow_id": "build", "description": "  Verify delivery  ",
		"run_id": first.RunId, "revision": first.Revision,
	})
	assertActive := func(runID string) {
		t.Helper()
		found := callMCPTool(t, ctx, session, "workflow_find", map[string]any{
			"orchestrator_token": "managed", "cwd": first.PhysicalCwd,
		})
		runs, ok := found["runs"].([]any)
		require.True(t, ok)
		require.Len(t, runs, 1)
		run, ok := runs[0].(map[string]any)
		require.True(t, ok)
		require.Equal(t, runID, run["run_id"])
		require.Equal(t, "Verify delivery", run["description"])
	}

	// Act without an override through MCP.
	audit := callMCPTool(t, ctx, session, "workflow_activate", map[string]any{
		"orchestrator_token": "managed",
		"workflow_id":        "audit",
		"run_id":             build["run_id"],
		"revision":           build["revision"],
	})
	// Assert the replacement retains the trimmed task description.
	old := snapshot().Workflows[0]
	require.Equal(t, audit["run_id"], old.RunId)
	assertActive(old.RunId)

	// Act on the same task through Workbench.
	next := replaceFromWorkbench()

	// Assert MCP sees the linked successor with the inherited description.
	closed := callMCPTool(t, ctx, session, "workflow_inspect", map[string]any{
		"orchestrator_token": "managed", "run_id": old.RunId,
	})
	require.Equal(t, "replaced", closed["status"])
	require.Equal(t, next, closed["successor_id"])
	assertActive(next)
}

// checkSelection verifies confirmation, rollback, historical visibility and receipt replay.
func checkSelection(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	id string,
	snapshot func() *operator.WebTaskResponse,
	revision string,
	inject func(string),
) string {
	t.Helper()
	// Arrange an occupied owner.
	before := snapshot().Workflows
	old := before[0]

	// Act without confirming the active run.
	b := operator.WebWorkflowChoice{
		OperationId:     "switch",
		Workflow:        "build",
		CatalogRevision: revision,
		RunId:           nil,
		Revision:        nil,
	}
	r, e := c.SelectWorkflowWithResponse(ctx, id, b)
	// Assert the operator must confirm the observed revision.
	require.NoError(t, e)
	require.NotNil(t, r.JSON409)

	// Act with a stale revision.
	b.RunId = &old.RunId
	b.Revision = new(old.Revision + 1)
	r, e = c.SelectWorkflowWithResponse(ctx, id, b)
	// Assert a stale observation cannot confirm a replacement.
	require.NoError(t, e)
	require.NotNil(t, r.JSON409)

	// Act on the correct revision but request the current definition.
	b.Revision = &old.Revision
	b.Workflow = old.WorkflowId
	r, e = c.SelectWorkflowWithResponse(ctx, id, b)
	// Assert both refusals preserve the active run and history.
	require.NoError(t, e)
	require.NotNil(t, r.JSON409)
	require.Equal(t, before, snapshot().Workflows)

	// Arrange a failure after the predecessor update and workflow activity writes.
	inject(
		`CREATE TRIGGER reject_switch BEFORE INSERT ON managed_operations BEGIN SELECT RAISE(ABORT,'no receipt'); END`,
	)
	// Act with a confirmed change.
	b.Workflow = "build"
	r, e = c.SelectWorkflowWithResponse(ctx, id, b)
	// Assert the failed receipt rolls back the replacement.
	require.NoError(t, e)
	require.NotNil(t, r.JSON500)
	require.Equal(t, before, snapshot().Workflows)
	inject(`DROP TRIGGER reject_switch`)

	// Act by retrying the same operation and then replaying it.
	r, e = c.SelectWorkflowWithResponse(ctx, id, b)
	require.NoError(t, e)
	require.NotNil(t, r.JSON202, string(r.Body))
	replay, e := c.SelectWorkflowWithResponse(ctx, id, b)
	require.NoError(t, e)
	// Assert exactly one new successor.
	require.Equal(t, r.JSON202, replay.JSON202)
	require.NotEqual(t, old.RunId, *r.JSON202.RunId)
	require.Len(t, snapshot().Workflows, len(before)+1)
	return *r.JSON202.RunId
}
