//go:build integration

package app

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"fmt"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

func nextTaskActivity(t *testing.T, reader *bufio.Reader) operator.WebTaskActivity {
	t.Helper()
	for {
		frame := readSSEFrame(t, reader)
		if frame.event != "task_activity" {
			continue
		}
		var event operator.WebTaskActivity
		require.NoError(t, json.Unmarshal([]byte(frame.data), &event))
		require.Equal(t, fmt.Sprint(event.Cursor), frame.id)
		return event
	}
}

// checkOutputBeforeWait verifies that a bound call cannot overtake output while Submit is still pending.
func checkOutputBeforeWait(
	t *testing.T,
	ctx context.Context,
	open fixtureOpen,
	session *mcp.ClientSession,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange a subscription after the tool-only evidence has already confirmed this turn.
	before := snapshot()
	require.Equal(t, "acknowledged", *before.Chat.Delivery)
	url := fmt.Sprintf("%s/api/v1/web/stream?task=%s&after_seq=%d",
		open.request.DaemonURL, open.request.Request.ID, before.Cursor)
	resp, reader := openSSEStream(t, ctx, url, "", nil)
	defer func() { _ = resp.Body.Close() }()
	requireSSEConnected(t, reader)

	// Act without a driver barrier between a text delta and the next verified wait.
	const part = "before wait"
	require.NoError(t, replyDelta(part).Publish(ctx, open.events))
	callMCPTool(t, ctx, session, "subagent_wait", map[string]any{
		"orchestrator_token": "managed", "session_ids": []string{"sf-1"},
	})

	// Assert the live invocation follows the delta, even before the wait result is folded in.
	output := nextTaskActivity(t, reader)
	require.Equal(t, "text", output.Kind)
	require.Equal(t, part, *output.Chat.Text)
	require.Equal(t, new(true), output.AttentionEligible)
	invocation := nextTaskActivity(t, reader)
	require.NotNil(t, invocation.Action)
	require.Equal(t, delegation.Wait, string(invocation.Action.Tool))
	require.Greater(t, invocation.Action.Invoked, output.Cursor)
	require.Nil(t, invocation.Action.Returned)

	// Assert a fresh read preserves the output without its live-only flag and incorporates the result.
	timeline := snapshot().Timeline
	output.AttentionEligible = nil
	require.Equal(t, new(true), output.Chat.Delta)
	output.Chat.Delta = nil
	require.Equal(t, output, timeline[len(timeline)-2])
	last := timeline[len(timeline)-1]
	require.Equal(t, invocation.Cursor, last.Cursor)
	require.Equal(t, invocation.Action.Id, last.Action.Id)
	require.NotNil(t, last.Action.Returned)
}

// commitPendingSend holds the reply at the child fixture or stops right after the writer commit.
func commitPendingSend(
	t *testing.T,
	ctx context.Context,
	daemon *Service,
	view *operator.WebTaskResponse,
	notify bool,
) {
	t.Helper()
	id := view.Task.Id
	journal := executionrepo.New(daemon.db, runstore.New(daemon.db))
	const call = "pending-send"
	_, err := journal.BeginCall(ctx, mcpuc.CallOwner{
		Owner: id,
		Epoch: mo.Some(view.Chat.Epoch),
	}, call, mcpuc.Invocation{
		Tool:     delegation.Send,
		LocalIDs: []string{"sf-1"},
		Timeout:  0,
	})
	require.NoError(t, err)
	if !notify {
		// Release the completed child before a cold admission without its post-commit wake.
		_, e := daemon.executor.Stop(ctx, id, "sf-1")
		require.NoError(t, e)
		views, e := inspection.New(daemon.db.Reader).ReadSessions(ctx, id, "sf-1")
		require.NoError(t, e)
		require.NoError(t, journal.AdmitAttempt(ctx, views[0].Admit(), 2, mo.Some(call)))
		return
	}
	url := fmt.Sprintf("http://%s/api/v1/web/stream?task=%s&after_seq=%d", daemon.Addr(), id, view.Cursor)
	resp, reader := openSSEStream(t, ctx, url, "", nil)
	defer func() { _ = resp.Body.Close() }()
	requireSSEConnected(t, reader)
	// Act through the live mailbox with the child held before its acknowledgement.
	pending, cancel := context.WithCancel(ctx)
	defer cancel()
	reply := make(chan error, 1)
	go func() {
		reply <- daemon.executor.Send(pending, mcpuc.SessionCall{
			Owner: id,
			ID:    mo.Some(call),
		}, "sf-1", "hold-before-ack")
	}()
	// Assert the verified effect wakes the parent without waiting for the tool result.
	client, err := operator.NewClientWithResponses("http://" + daemon.Addr())
	require.NoError(t, err)
	for {
		if readSSEFrame(t, reader).event != "task_changed" {
			continue
		}
		current, readErr := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
		require.NoError(t, readErr)
		require.NotNil(t, current.JSON200)
		if current.JSON200.Chat.Delivery != nil && *current.JSON200.Chat.Delivery == "acknowledged" {
			require.EqualValues(t, 2, *current.JSON200.Chat.AttemptId)
			require.Empty(t, reply)
			return
		}
	}
}

// checkInstructionHistory compares replayed instruction updates with a fresh task snapshot.
func checkInstructionHistory(t *testing.T, ctx context.Context, addr string, view *operator.WebTaskResponse) {
	t.Helper()
	// Arrange a reconnect before the reserved instruction, after acceptance has committed.
	var instruction operator.WebTaskActivity
	for _, row := range view.Timeline {
		if row.Kind == "ordinary_posted" && row.Outgoing.AttemptId == *view.Chat.AttemptId {
			require.Zero(t, instruction.Cursor)
			instruction = row
		}
		if row.Chat != nil && row.Chat.AttemptId == *view.Chat.AttemptId &&
			(row.Kind == "text" || row.Kind == "turn_finished") {
			require.Positive(t, instruction.Cursor)
		}
	}
	require.Positive(t, instruction.Cursor)
	require.NotEmpty(t, instruction.Outgoing.ItemId)
	require.Nil(t, instruction.Outgoing.PendingDelivery)
	require.Nil(t, instruction.Outgoing.Exception)
	// Act by replaying from the beginning, including any intervening tool actions.
	url := fmt.Sprintf("http://%s/api/v1/web/stream?task=%s&after_seq=0", addr, view.Task.Id)
	resp, reader := openSSEStream(t, ctx, url, "", nil)
	defer func() { _ = resp.Body.Close() }()
	requireSSEConnected(t, reader)
	for {
		row := nextTaskActivity(t, reader)
		// Assert both representations agree at the authoritative instruction cursor.
		if row.Cursor >= instruction.Cursor {
			require.Equal(t, instruction, row)
			return
		}
	}
}

// checkActionReplay compares invocation and return frames with the settled snapshot.
func checkActionReplay(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
	reader *bufio.Reader,
	snapshot *operator.WebTaskResponse,
) {
	t.Helper()
	// Act by draining the subscription through the last observed wait and settlement.
	var events []operator.WebTaskActivity
	for {
		event := nextTaskActivity(t, reader)
		events = append(events, event)
		if event.Cursor >= snapshot.Cursor {
			break
		}
	}
	// Assert live workflow events and action phases refer to the same facts folded into the snapshot.
	require.Equal(t, snapshot.Timeline[1:3], events[:2])
	start := snapshot.Timeline[3].Action
	require.NotNil(t, start)
	require.Equal(t, "subagent_start", string(start.Tool))
	require.Equal(t, snapshot.Sessions[0].Id, *start.TargetId)
	require.NotNil(t, start.TargetSeq)
	var wait *operator.WebAction
	for _, item := range snapshot.Timeline[4:] {
		if item.Action != nil {
			wait = item.Action
		}
	}
	require.NotNil(t, wait)
	require.Equal(t, "subagent_wait", string(wait.Tool))
	require.False(t, *wait.TimedOut)
	require.Len(t, wait.Targets, 1)
	require.Equal(t, *start.TargetId, *wait.Targets[0].SessionId)
	require.Equal(t, operator.WebSessionOutcomeCompleted, *wait.Targets[0].Outcome)
	var phases []operator.WebAction
	var childResult *operator.WebChildSettlement
	for _, event := range events {
		if event.Action != nil && event.Action.Id == wait.Id {
			phases = append(phases, *event.Action)
		}
		if event.ChildSettlement != nil {
			childResult = event.ChildSettlement
		}
	}
	require.Len(t, phases, 2)
	require.Nil(t, phases[0].Returned)
	require.Nil(t, phases[0].ReturnedAt)
	require.NotNil(t, phases[1].ReturnedAt)
	require.NotNil(t, wait.ReturnedAt)
	require.False(t, wait.ReturnedAt.Before(wait.InvokedAt))
	require.Nil(t, phases[0].Targets[0].Outcome)
	require.Equal(t, *wait, phases[1])
	// Act by following the verified start into the session's transcript.
	detail, err := client.GetSessionDetailWithResponse(ctx, *start.TargetId, nil)
	require.NoError(t, err)
	require.NotNil(t, detail.JSON200)
	// Assert the prompt is addressable and the root records the child's settlement independently.
	require.NotNil(t, childResult)
	require.Equal(t, detail.JSON200.Session.Response, childResult.Response)
	require.Equal(t, detail.JSON200.Session.Outcome, &childResult.Outcome)
	var accepted bool
	for _, h := range detail.JSON200.History {
		if h.Seq == *start.TargetSeq {
			require.Equal(t, start.TargetCursor, &h.Cursor)
			require.Equal(t, "first prompt", *h.Entry.Text)
			accepted = true
		}
	}
	require.True(t, accepted)
}

func assertPublicTool(t *testing.T, view *operator.WebTaskResponse, native execution.Progress) {
	t.Helper()
	// Assert the public diagnostic uses normalized text and carries native metadata, not a verified wait.
	require.False(t, view.Task.Waiting)
	var found bool
	for _, ev := range view.Timeline {
		if ev.Chat != nil && ev.Chat.ToolId != nil && *ev.Chat.ToolId == native.ToolID {
			require.Nil(t, ev.Action)
			require.Equal(t, native.Args, ev.Chat.ToolArgs)
			require.Equal(t, native.Subject, *ev.Chat.ToolSubject)
			require.Equal(t, &native.ToolServer, ev.Chat.ToolServer)
			require.Equal(t, &native.ToolOutput, ev.Chat.Text)
			require.True(t, *ev.Chat.ToolFailed)
			found = true
		}
	}
	require.True(t, found)
}

func assertNativeTool(t *testing.T, ctx context.Context, db *sqlite.Service, id string, native execution.Progress) {
	t.Helper()
	// Assert that raw observation survives inspection before Workbench applies display selection.
	observed, status, err := inspection.New(db.Reader).ReadTaskActivity(ctx, id, 0, 100, 200)
	require.NoError(t, err)
	require.Equal(t, webmonitor.TaskActivityOK, status)
	var found bool
	for _, event := range observed.Rows {
		if event.Kind != execution.EventKind(execution.ToolResult) {
			continue
		}
		require.True(t, event.Action.IsNone())
		item := event.Chat.MustGet()
		require.Equal(t, native.Text, item.Text)
		require.Equal(t, native.ToolServer, item.ToolServer)
		require.Equal(t, native.ToolOutput, item.ToolOutput)
		require.Equal(t, native.ToolID, item.ToolID)
		require.Equal(t, native.Subject, item.ToolSubject)
		require.Equal(t, native.Args, item.ToolArgs)
		require.True(t, item.ToolFailed)
		found = true
	}
	require.True(t, found)
}

func assertUnassociatedWait(t *testing.T, ctx context.Context, db *sqlite.Service, id string, open fixtureOpen) {
	t.Helper()
	// Act with a verified but invalid wait outside a managed turn.
	session := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
	defer func() { _ = session.Close() }()
	//nolint:exhaustruct_v5 // Leave optional SDK request metadata at the default.
	response, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "subagent_wait", Arguments: map[string]any{
		"orchestrator_token": "managed", "session_ids": []string{"sf-999"},
	}})
	require.NoError(t, e)
	require.True(t, response.IsError)
	monitor := webmonitor.New(
		inspection.New(db.Reader),
		live.New(),
		nil,
		nil,
		"",
		mo.None[string](),
		gitworktree.New(hostfile.New(), 0),
		nil, nil, nil, nil,
	)
	rejected, e := monitor.GetTask(ctx, web.TaskQuery{
		ID: id,
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        1,
		},
	})
	// Assert the observation is diagnostic only and never fabricated a calling turn.
	require.NoError(t, e)
	require.True(t, rejected.Timeline[0].Action.IsSome())
	action := rejected.Timeline[0].Action.MustGet()
	require.True(t, action.CallerAttempt.IsNone())
	require.True(t, action.Diagnostic.IsSome())
	require.True(t, action.TimedOut.IsNone())
}

func checkManagedActions(t *testing.T, ctx context.Context, db *sqlite.Service, id, delayed string, epoch int64) {
	t.Helper()
	// Arrange a verified follow-up still pending when the parent's transport is lost.
	journal := executionrepo.New(db, runstore.New(db))
	caller := mcpuc.CallOwner{
		Owner: id,
		Epoch: mo.Some(epoch),
	}
	_, e := journal.BeginCall(ctx, caller, delayed, mcpuc.Invocation{
		Tool:     delegation.Send,
		LocalIDs: []string{"sf-1"},
		Timeout:  0,
	})
	require.NoError(t, e)
	// Act with an unresolved wait on the current turn, independent of the child's status.
	_, e = journal.BeginCall(ctx, caller, "pending-wait",
		mcpuc.Invocation{
			Tool:     delegation.Wait,
			LocalIDs: []string{"sf-1"},
			Timeout:  time.Minute,
		})
	require.NoError(t, e)
	monitor := webmonitor.New(
		inspection.New(db.Reader),
		live.New(),
		nil,
		nil,
		"",
		mo.None[string](),
		gitworktree.New(hostfile.New(), 0),
		nil, nil, nil, nil,
	)
	pending, e := monitor.GetTask(ctx, web.TaskQuery{
		ID: id,
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        1,
		},
	})
	// Assert current waiting is derived from the caller attempt even on a short page.
	require.NoError(t, e)
	require.True(t, pending.Task.Waiting)
	require.True(t, pending.Timeline[0].Action.MustGet().Returned.IsNone())

	// Act by following the verified start into the child's durable transcript.
	task, e := monitor.GetTask(ctx, web.TaskQuery{
		ID: id,
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        100,
		},
	})
	require.NoError(t, e)
	var starts []delegation.Action
	for i := range task.Timeline {
		if a, ok := task.Timeline[i].Action.Get(); ok && a.Tool == delegation.Start {
			starts = append(starts, a)
		}
	}
	// Assert the action is unique and the reference identifies an actual accepted instruction.
	require.Len(t, starts, 1)
	child, e := monitor.GetSessionDetail(ctx, web.SessionQuery{
		ID: starts[0].TargetID.MustGet(),
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        50,
		},
	})
	require.NoError(t, e)
	var matched bool
	for i := range child.History {
		if child.History[i].Seq == starts[0].TargetSeq.MustGet() {
			matched = true
			require.Equal(t, execution.TurnAccepted, child.History[i].Kind)
			require.Equal(t, starts[0].TargetPrompt.MustGet(), child.History[i].PromptNumber)
		}
	}
	require.True(t, matched)
}
