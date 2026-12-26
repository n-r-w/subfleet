//go:build integration

package app

import (
	"bufio"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// checkWorkbenchCompaction verifies admission, native execution, queue ordering and settlement through HTTP.
func checkWorkbenchCompaction(
	t *testing.T, ctx context.Context, daemon *Service, client *operator.ClientWithResponses,
	id, scenario string, open fixtureOpen, snapshot func() *operator.WebTaskResponse, submitted <-chan uc.Input,
	done chan<- error, restart func() *operator.ClientWithResponses,
) {
	t.Helper()
	// Arrange a live native capability alongside a conflicting advertised command.
	epoch := open.request.Request.Epoch
	caps := uc.NewBarrierEvent(uc.CapabilitiesChanged, epoch)
	caps.Capabilities.Revision = 2
	caps.Capabilities.Compact = true
	caps.Capabilities.Steer = scenario == "compact-steer"
	caps.Capabilities.Commands = []chat.Command{
		{Name: "/COMPACT", Kind: chat.PromptBound, Source: "fixture", Description: ""},
		{Name: "/other", Kind: chat.PromptBound, Source: "fixture", Description: ""},
	}
	require.NoError(t, caps.Publish(ctx, open.events))
	require.True(t, snapshot().Chat.Controls.CanCompact)
	require.Len(t, snapshot().Chat.Controls.Commands, 1)
	require.Equal(t, "/other", snapshot().Chat.Controls.Commands[0].Name)

	// Act with reserved ordinary inputs, then submit prose mentioning the command.
	checkReservedWorkbenchInputs(t, ctx, client, id)
	pendingStop := scenario == "compact-pending-stop" || scenario == "compact-pending-drain"
	dispatchQueue := scenario == "compact-busy" || scenario == "compact-steer"
	failedTurn := scenario == "compact-turn-failed"
	lifecycle := scenario == "compact-archive" || scenario == "compact-delete"
	busy := dispatchQueue || pendingStop || failedTurn || scenario == compactTurnRecoverRemoved
	acknowledge := func(attempt int64) {
		t.Helper()
		for _, kind := range []uc.DriverEventKind{uc.GuidedInputSent, uc.TurnAccepted} {
			require.NoError(t, uc.NewBarrierEvent(kind, epoch).ForAttempt(attempt).Publish(ctx, open.events))
		}
	}
	settle := func(attempt int64, cause error) {
		t.Helper()
		e := uc.NewSettlementEvent(epoch, execution.Settlement{
			Response:     "reply",
			Failure:      cause,
			Stopped:      false,
			NonResumable: false,
		}).ForAttempt(attempt)
		e.Ack = make(chan error, 1)
		require.NoError(t, e.Publish(ctx, open.events))
	}
	queue := func(operation, text string) {
		t.Helper()
		r, err := upload.QueueMessage(ctx, t, client, id, operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: operation,
			Text:        text,
		})
		require.NoError(t, err)
		require.NotNil(t, r.JSON202, string(r.Body))
	}
	var input uc.Input
	if !strings.HasPrefix(scenario, "compact-stop") && !lifecycle {
		r, err := upload.SendMessage(ctx, t, client, id, operator.WebMessage{
			OperationId:        "prose",
			Text:               "Discuss /compact today",
			Binding:            nil,
			Command:            nil,
			Epoch:              nil,
			CapabilityRevision: nil,
			SteerAttempt:       nil,
		})
		require.NoError(t, err)
		require.NotNil(t, r.JSON202, string(r.Body))
		input = receiveStarting(t, ctx, submitted)
		require.Equal(t, "Discuss /compact today", input.Text)
		acknowledge(input.AttemptID)
		done <- nil
	}
	if scenario == "compact-idle" {
		launchCompactionChild(t, ctx, open, *snapshot().Task.PhysicalCwd)
	}
	switch {
	case busy:
		queue("queued-before", "first")
	case input.AttemptID != 0:
		var cause error
		if scenario == "compact-refused" {
			cause = errors.New("previous reply failed")
		}
		settle(input.AttemptID, cause)
	}
	before := snapshot()
	if scenario == "compact-steer" {
		steer, err := upload.SendMessage(ctx, t, client, id, operator.WebMessage{
			OperationId:        "steer",
			Text:               "steer the reply",
			Binding:            nil,
			Command:            nil,
			Epoch:              &before.Chat.Epoch,
			CapabilityRevision: new(int64(2)),
			SteerAttempt:       &input.AttemptID,
		})
		require.NoError(t, err)
		require.NotNil(t, steer.JSON202, string(steer.Body))
		receiveStarting(t, ctx, open.steerStarted)
	}
	// Arrange a compact request bound to the current snapshot.
	request := operator.WebCompact{
		OperationId:        "compaction",
		Epoch:              before.Chat.Epoch,
		CapabilityRevision: 2,
	}

	// Act by requesting compaction.
	res, err := client.CompactTaskWithResponse(ctx, id, request)

	// Assert admission has no ordinary attempt.
	require.NoError(t, err)
	require.NotNil(t, res.JSON202, string(res.Body))
	require.Equal(t, chat.Admitted, res.JSON202.Disposition)
	require.Nil(t, res.JSON202.AttemptId)

	// Act by replaying the same request.
	replay, err := client.CompactTaskWithResponse(ctx, id, request)

	// Assert replay returns the original admission.
	require.NoError(t, err)
	require.Equal(t, res.JSON202, replay.JSON202)

	// Arrange the same operation ID with a changed guard.
	stale := request
	stale.CapabilityRevision--

	// Act by submitting the altered request.
	changed, err := client.CompactTaskWithResponse(ctx, id, stale)

	// Assert the operation ID cannot be reused with different guards.
	require.NoError(t, err)
	require.Equal(t, 409, changed.StatusCode())

	// Arrange a distinct operation targeting the occupied slot.
	duplicate := request
	duplicate.OperationId = "duplicate"

	// Act by submitting the competing operation.
	conflict, err := client.CompactTaskWithResponse(ctx, id, duplicate)

	// Assert the second operation conflicts with the admitted compaction.
	require.NoError(t, err)
	require.Equal(t, 409, conflict.StatusCode())

	if scenario == compactTurnRecoverRemoved {
		view := snapshot()
		require.Len(t, view.Chat.Controls.Queue, 1)
		checkCompactionTurnRecovery(t, ctx, client, *view.Task.PhysicalCwd, view.Chat.Controls.Queue, snapshot, restart)
		return
	}
	if busy {
		// Assert the pending compaction has not displaced the turn or consumed the queue.
		view := snapshot()
		require.Equal(t, chat.Working, view.Chat.Status)
		require.Nil(t, view.Chat.Controls.Compacting)
		require.Len(t, view.Chat.Controls.Queue, 1)
		if scenario == "compact-steer" {
			// Confirm delivery only after compaction is pending. The mock expects exactly one native steer.
			e := uc.NewBarrierEvent(uc.SteeringDelivered, epoch).ForAttempt(input.AttemptID)
			e.ItemID = "steer"
			require.NoError(t, e.Publish(ctx, open.events))
			steer, err := client.GetOperationWithResponse(ctx, e.ItemID)
			require.NoError(t, err)
			require.Equal(t, chat.Done, steer.JSON200.Disposition)
		}
		if !pendingStop {
			var cause error
			if failedTurn {
				cause = errors.New("reply failed before compaction")
			}
			settle(input.AttemptID, cause)
		}
	}
	if !pendingStop && !failedTurn {
		receiveStarting(t, ctx, open.commandStarted)
		// Assert the ready handle can accept follow-ups but cannot send before compaction completes.
		controls := snapshot().Chat.Controls
		require.Equal(t, new(true), controls.Compacting)
		require.True(t, controls.CanQueue)
		require.False(t, controls.CanCompact)
		page, err := client.GetTasksWithResponse(ctx, &operator.GetTasksParams{})
		require.NoError(t, err)
		require.NotNil(t, page.JSON200)
		require.EqualValues(t, "working", page.JSON200.Tasks[0].Task.Status)
		if scenario != "compact-idle" {
			queue("queued-during", "second")
		}
		if scenario == "compact-refused" {
			queue("queued-tail", "trailing")
		}
	}

	// Arrange a stream before allowing the compaction or Stop to settle.
	stream, reader := openSSEStream(t, ctx, open.request.DaemonURL+"/api/v1/web/stream?task="+id, "", nil)
	defer func() { _ = stream.Body.Close() }()
	requireSSEConnected(t, reader)
	want := chat.Done
	var diagnostic string
	// Act by returning a native result or stopping the active generation.
	switch scenario {
	case "compact-turn-failed":
		want = chat.Failed
	case "compact-archive", "compact-delete":
		checkCompactionLifecycle(t, ctx, client, id, scenario)
		if scenario == "compact-delete" {
			return
		}
		want = chat.Uncertain
	case "compact-stop", "compact-pending-stop", "compact-pending-drain":
		preview, err := client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
		require.NoError(t, err)
		require.True(t, preview.JSON200.Available)
		confirmStop(t, ctx, client, operator.WebStop{
			OperationId: "stop-compact",
			TaskId:      id,
			SessionId:   nil,
			ScopeToken:  preview.JSON200.ScopeToken,
		}, false)
		want = chat.Failed
		stopped, err := client.GetOperationWithResponse(ctx, "stop-compact")
		require.NoError(t, err)
		member := (*stopped.JSON200.Members)[0]
		if scenario == "compact-pending-drain" {
			require.Equal(t, branch.Completed, member.Disposition)
		} else {
			require.Equal(t, branch.Stopped, member.Disposition)
		}
		if scenario == "compact-stop" {
			want = chat.Uncertain
		}
	case "compact-stop-natural", "compact-stop-refused":
		want = checkCompactionStopRace(t, ctx, daemon, client, id, scenario, reader, done)
	case "compact-recover-ready":
		want = chat.Uncertain
		client = restart()
	case "compact-refused":
		want, diagnostic = chat.Failed, "already compacted"
		done <- uc.RefusalError{Cause: errors.New(diagnostic)}
	case "compact-uncertain":
		want, diagnostic = chat.Uncertain, "connection lost without acknowledgement"
		done <- errors.New(diagnostic)
	default:
		done <- nil
	}
	if dispatchQueue {
		next := receiveStarting(t, ctx, submitted)
		require.Equal(t, "first", next.Text)
		require.Equal(t, []uc.Prompt{{Text: "second", Images: nil}}, next.Trailing)
		acknowledge(next.AttemptID)
		done <- nil
		settle(next.AttemptID, nil)
	}
	// Assert the durable receipt settles and failure holds the queue for recovery.
	for {
		r, err := client.GetOperationWithResponse(ctx, request.OperationId)
		require.NoError(t, err)
		require.NotNil(t, r.JSON200)
		if r.JSON200.Disposition != chat.Admitted {
			require.Equal(t, want, r.JSON200.Disposition)
			if diagnostic != "" {
				require.Equal(t, new(diagnostic), r.JSON200.Error)
			}
			break
		}
		readSSEFrame(t, reader)
	}
	view := snapshot()
	require.Equal(t, before.Workflows, view.Workflows)
	if scenario == "compact-idle" {
		require.Equal(t, before.Timeline, view.Timeline)
		require.Len(t, before.Sessions, 1)
		require.Equal(t, before.Sessions, view.Sessions)
		// Act by submitting an ordinary follow-up.
		follow, err := upload.SendMessage(ctx, t, client, id, operator.WebMessage{
			OperationId:        "after-compaction",
			Text:               "continue the review",
			Binding:            nil,
			Command:            nil,
			Epoch:              nil,
			CapabilityRevision: nil,
			SteerAttempt:       nil,
		})
		require.NoError(t, err)
		require.NotNil(t, follow.JSON202)
		next := receiveStarting(t, ctx, submitted)

		// Assert the follow-up still receives active workflow guidance.
		require.NotEmpty(t, next.Context)
		acknowledge(next.AttemptID)
		done <- nil
		settle(next.AttemptID, nil)
	}
	if scenario == "compact-recover-ready" || scenario == "compact-archive" ||
		strings.HasPrefix(scenario, "compact-stop") {
		require.Equal(t, chat.Released, view.Chat.Status)
	}
	if scenario == "compact-refused" || scenario == "compact-uncertain" {
		require.Equal(t, chat.Ready, view.Chat.Status)
		require.True(t, view.Chat.Controls.CanCompact)
	}
	if scenario == "compact-pending-drain" {
		require.True(t, slices.ContainsFunc(view.Timeline, func(item operator.WebTaskActivity) bool {
			return item.Chat != nil && item.Chat.Text != nil && *item.Chat.Text == "natural"
		}))
	}
	if want != chat.Done {
		require.True(t, view.Chat.Controls.Paused)
		if scenario == "compact-refused" {
			require.Len(t, view.Chat.Controls.Queue, 2)
			checkPersistedCompactQueue(t, ctx, daemon, client, id, snapshot, reader)
		} else {
			require.Len(t, view.Chat.Controls.Queue, 1)
		}
	}
}

// checkCompactionLifecycle requires active-work confirmation and drains the compaction handle before lifecycle changes.
func checkCompactionLifecycle(t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id, scenario string) {
	t.Helper()
	if scenario == "compact-delete" {
		conflict, err := c.DeleteTaskWithResponse(ctx, id, &operator.DeleteTaskParams{})
		require.NoError(t, err)
		require.Equal(t, 409, conflict.StatusCode())
		deleted, err := c.DeleteTaskWithResponse(ctx, id, &operator.DeleteTaskParams{StopActive: new(true)})
		require.NoError(t, err)
		require.NotNil(t, deleted.JSON200, string(deleted.Body))
		view, err := c.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
		require.NoError(t, err)
		require.Equal(t, 404, view.StatusCode())
		return
	}
	conflict, err := c.ArchiveTaskWithResponse(ctx, id, operator.WebArchiveRequest{})
	require.NoError(t, err)
	require.NotNil(t, conflict.JSON409, string(conflict.Body))
	require.Equal(t, 1, conflict.JSON409.RunningChats)
	archived, err := c.ArchiveTaskWithResponse(ctx, id, operator.WebArchiveRequest{StopActive: new(true)})
	require.NoError(t, err)
	require.NotNil(t, archived.JSON200, string(archived.Body))
	require.True(t, archived.JSON200.Archived)
}

// launchCompactionChild creates and waits for a real linked child before the parent reply settles.
func launchCompactionChild(t *testing.T, ctx context.Context, open fixtureOpen, dir string) {
	t.Helper()
	session := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
	defer func() { _ = session.Close() }()
	callMCPTool(t, ctx, session, "init", map[string]any{})
	callMCPTool(t, ctx, session, "subagent_start", map[string]any{
		"orchestrator_token": "managed", "subagent": "worker", "cwd": dir,
		"description": "Child", "prompt": "Go",
	})
	callMCPTool(t, ctx, session, "subagent_wait", map[string]any{
		"orchestrator_token": "managed", "session_ids": []string{"sf-1"},
	})
}

// checkCompactionStopRace lets a native result win after Stop has fenced the generation.
func checkCompactionStopRace(
	t *testing.T, ctx context.Context, daemon *Service, client *operator.ClientWithResponses,
	id, scenario string, reader *bufio.Reader, done chan<- error,
) string {
	t.Helper()
	// Arrange the durable Stop fence without dispatching the interrupt yet.
	const stopID = "compaction-fence"
	scope, err := daemon.executor.InspectBranch(ctx, branch.Target{
		Task:    id,
		Session: "",
	})
	require.NoError(t, err)
	_, admitted, err := daemon.executor.Fence(ctx, chat.Intent{
		ID:     stopID,
		Kind:   branch.Stop,
		Target: id,
		Digest: "reviewed",
	}, scope)
	require.NoError(t, err)
	require.Len(t, admitted.Members, 1)
	require.Equal(t, "compaction", admitted.Members[0].Action)

	// Act by completing the native compaction before delivering Stop to the actor.
	want := chat.Done
	var cause error
	if scenario == "compact-stop-refused" {
		want = chat.Failed
		cause = uc.RefusalError{Cause: errors.New("native compaction refused")}
	}
	done <- cause
	for {
		r, err := client.GetOperationWithResponse(ctx, "compaction")
		require.NoError(t, err)
		require.NotNil(t, r.JSON200)
		if r.JSON200.Disposition != chat.Admitted {
			require.Equal(t, want, r.JSON200.Disposition)
			break
		}
		readSSEFrame(t, reader)
	}
	daemon.executor.InterruptMember(ctx, admitted.Members[0])

	// Assert Stop reports the native result rather than claiming credit for stopping it.
	members := awaitStop(t, ctx, client, stopID, 1, cause != nil)
	require.Equal(t, want, members[0].Disposition)
	require.Nil(t, members[0].StoppedBy)
	if cause != nil {
		require.Equal(t, new(cause.Error()), members[0].Error)
	}
	return want
}

// checkReservedWorkbenchInputs exercises all ordinary Web input variants before execution admission.
func checkReservedWorkbenchInputs(t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id string) {
	t.Helper()
	const reserved = "  /CoMpAcT extra"
	// Arrange a prompt that would otherwise route to Send, Steer or Native.
	b := operator.WebMessage{
		OperationId:        "reserved-send",
		Text:               reserved,
		Binding:            nil,
		Command:            nil,
		Epoch:              nil,
		CapabilityRevision: nil,
		SteerAttempt:       nil,
	}
	send := func() {
		t.Helper()
		r, err := upload.SendMessage(ctx, t, c, id, b)
		require.NoError(t, err)
		require.NotNil(t, r.JSON400, string(r.Body))
		require.Contains(t, string(r.Body), chat.ErrReservedCompact.Error())
	}
	// Act and assert each route rejects the command, including Native when only the command name is reserved.
	send()
	b.OperationId, b.SteerAttempt = "reserved-steer", new(int64(1))
	b.Epoch, b.CapabilityRevision = new(int64(1)), new(int64(2))
	send()
	b.OperationId, b.SteerAttempt, b.Command, b.Text = "reserved-native", nil, new("/COMPACT"), "not a command"
	send()
	q, err := upload.QueueMessage(ctx, t, c, id, operator.WebQueuedMessage{
		OperationId: "reserved-queue",
		Text:        reserved,
		Binding:     nil,
	})
	require.NoError(t, err)
	require.NotNil(t, q.JSON400)
	require.Contains(t, string(q.Body), chat.ErrReservedCompact.Error())
	e, err := upload.EditQueuedMessage(ctx, t, c, id, 1, operator.WebEditMessage{
		OperationId: "reserved-edit",
		Text:        reserved,
		Binding:     nil,
		EditOwner:   "tab",
		Revision:    1,
		ImageIds:    nil,
	})
	require.NoError(t, err)
	require.NotNil(t, e.JSON400)
	require.Contains(t, string(e.Body), chat.ErrReservedCompact.Error())
}
