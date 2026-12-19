//go:build integration

package app

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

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
			OperationId: text,
			Text:        text,
		}
		r, e := upload.QueueMessage(ctx, t, c, id, b)
		require.NoError(t, e)
		require.NotNil(t, r.JSON202, string(r.Body))
		replay, e := upload.QueueMessage(ctx, t, c, id, b)
		require.NoError(t, e)
		require.Equal(t, r.JSON202, replay.JSON202)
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
	for _, local := range []string{" /stop ", "/new", "/workflow", ""} {
		bad, e := upload.EditQueuedMessage(ctx, t, c, id, b, operator.WebEditMessage{
			ImageIds:    []string{},
			OperationId: "bad",
			Revision:    1,
			Text:        local,
		})
		require.NoError(t, e)
		require.NotNil(t, bad.JSON400)
	}
	// Act from two tabs against the same item revision.
	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	for _, op := range []string{"left", "right"} {
		wg.Go(func() {
			r, e := upload.EditQueuedMessage(ctx, t, c, id, b, operator.WebEditMessage{
				ImageIds:    []string{},
				OperationId: op,
				Text:        "B2",
				Revision:    1,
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
	if scenario == "pause" {
		// Act after an accepted failure. A correction cannot release B or D.
		finish(1, errors.New("failure"))
		require.True(t, snapshot().Chat.Controls.Paused)
		fix, err := upload.SendMessage(ctx, t, c, id, operator.WebMessage{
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
		resume, err := c.ResumeQueueWithResponse(ctx, id, operator.WebResumeQueue{
			OperationId: "go",
			Revision:    held.QueueRevision,
		})
		require.NoError(t, err)
		require.NotNil(t, resume.JSON202, string(resume.Body))
	} else {
		finish(1, nil)
	}
	// Assert settlement and B's claim are inseparable; no late edit can reach the driver.
	late, e := upload.EditQueuedMessage(ctx, t, c, id, b, operator.WebEditMessage{
		ImageIds:    []string{},
		OperationId: "late",
		Revision:    2,
		Text:        "late",
	})
	require.NoError(t, e)
	require.NotNil(t, late.JSON409)
	// Act with a competing save against the next claim. Either ordering must match delivery.
	active := receive("B2")
	wg.Go(func() {
		saved, err := upload.EditQueuedMessage(ctx, t, c, id, d, operator.WebEditMessage{
			ImageIds:    []string{},
			OperationId: "race",
			Text:        "D2",
			Revision:    1,
		})
		if err != nil {
			statuses <- 0
			return
		}
		statuses <- saved.StatusCode()
	})
	finish(active, nil)
	wg.Wait()
	expected := map[int]string{202: "D2", 409: "D"}[<-statuses]
	require.NotEmpty(t, expected)
	finish(receive(expected), nil)
	if scenario == "pause" {
		finish(receive("E"), nil)
	}
	view := snapshot()
	require.True(t, view.Chat.CanSend)
	require.Empty(t, view.Chat.Controls.Queue)
	require.False(t, view.Chat.Controls.Paused)
	// Assert a claimed item is traceable by its original stable message identity.
	byID := map[int64]string{}
	for _, ev := range view.Timeline {
		if ev.Kind == "input_sent" {
			byID[*ev.Chat.MessageId] = *ev.Chat.Text
		}
	}
	require.Equal(t, "B2", byID[b])
	require.Equal(t, expected, byID[d])
	require.NotContains(t, byID, remove)
}

// checkSelection verifies confirmation, grants, historical visibility and receipt replay.
func checkSelection(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	id string,
	snapshot func() *operator.WebTaskResponse,
	revision string,
) {
	t.Helper()
	// Arrange an occupied owner, then attempt replacement without confirmation.
	old := snapshot().Workflows[0]
	b := operator.WebWorkflowChoice{
		OperationId:     "switch",
		Workflow:        "build",
		CatalogRevision: revision,
		RunId:           nil,
		Revision:        nil,
	}
	r, e := c.SelectWorkflowWithResponse(ctx, id, b)
	require.NoError(t, e)
	require.NotNil(t, r.JSON409)
	// Act with a stale revision and then the reviewed revision.
	b.RunId = &old.RunId
	b.Revision = new(old.Revision + 1)
	r, e = c.SelectWorkflowWithResponse(ctx, id, b)
	require.NoError(t, e)
	require.NotNil(t, r.JSON409)
	b.Revision = &old.Revision
	r, e = c.SelectWorkflowWithResponse(ctx, id, b)
	require.NoError(t, e)
	require.NotNil(t, r.JSON202, string(r.Body))
	// Assert a duplicate request returns the same successor.
	replay, e := c.SelectWorkflowWithResponse(ctx, id, b)
	require.NoError(t, e)
	require.Equal(t, r.JSON202, replay.JSON202)
	require.NotEqual(t, old.RunId, *r.JSON202.RunId)
	require.Len(t, snapshot().Workflows, 2)
}
