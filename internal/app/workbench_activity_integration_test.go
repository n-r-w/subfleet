//go:build integration

package app

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

func assertNativeTool(t *testing.T, ctx context.Context, db *sqlite.Service, id string, native execution.Progress) {
	t.Helper()
	// Assert that the raw observation survives inspection without manufacturing a wait.
	monitor := webmonitor.New(inspection.New(db.Reader), live.New(), nil, nil, "")
	observed, e := monitor.GetTask(ctx, web.TaskQuery{
		ID:     id,
		Before: mo.None[int64](),
		Limit:  100,
	})
	require.NoError(t, e)
	require.False(t, observed.Task.Waiting)
	var found bool
	for _, event := range observed.Timeline {
		if event.Kind != execution.EventKind(execution.ToolResult) {
			continue
		}
		require.True(t, event.Action.IsNone())
		item := event.Chat.MustGet()
		require.Equal(t, native.Text, item.Text)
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
	monitor := webmonitor.New(inspection.New(db.Reader), live.New(), nil, nil, "")
	rejected, e := monitor.GetTask(ctx, web.TaskQuery{
		ID:     id,
		Limit:  1,
		Before: mo.None[int64](),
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
		Any:      false,
		Timeout:  0,
	})
	require.NoError(t, e)
	// Act with an unresolved wait on the current turn, independent of the child's status.
	_, e = journal.BeginCall(ctx, caller, "pending-wait",
		mcpuc.Invocation{
			Tool:     delegation.Wait,
			LocalIDs: []string{"sf-1"},
			Any:      false,
			Timeout:  time.Minute,
		})
	require.NoError(t, e)
	monitor := webmonitor.New(inspection.New(db.Reader), live.New(), nil, nil, "")
	pending, e := monitor.GetTask(ctx, web.TaskQuery{
		ID:     id,
		Before: mo.None[int64](),
		Limit:  1,
	})
	// Assert current waiting is derived from the caller attempt even on a short page.
	require.NoError(t, e)
	require.True(t, pending.Task.Waiting)
	require.True(t, pending.Timeline[0].Action.MustGet().Returned.IsNone())

	// Act by following the verified start into the child's durable transcript.
	task, e := monitor.GetTask(ctx, web.TaskQuery{
		ID:     id,
		Before: mo.None[int64](),
		Limit:  100,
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
	child, e := monitor.GetSessionDetail(ctx, starts[0].TargetID.MustGet())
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
