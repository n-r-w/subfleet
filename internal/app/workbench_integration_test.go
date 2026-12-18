//go:build integration

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedFirstTurn exercises real binding discovery, operator receipts, ordered activity and cold recovery.
func TestManagedFirstTurn(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{
		"tool", "discovery", "output", "storage", "refusal", "restart", "unsent",
		"lost", "prepare", "workflow", "invalid", "rollback", "rebind",
	} {
		t.Run(scenario, func(t *testing.T) { t.Parallel(); checkManagedTurn(t, scenario) })
	}
}

func checkManagedTurn(t *testing.T, scenario string) {
	t.Helper()
	// Arrange an isolated state directory, a real MCP child process fixture and a managed peer.
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	dir, flows, cfgPath := managedWorkspace(t)
	load := func() (cfg config.Config, err error) { return LoadConfig(cfgPath) }
	cfg, err := load()
	require.NoError(t, err)
	peer, opened, submitted, submittedDone := managedPeer(t, dir, scenario)
	start := func() (*Service, *operator.ClientWithResponses, func()) {
		daemon, e := New(ctx, cfg, load, new(slog.LevelVar), "test")
		require.NoError(t, e)
		daemon.executor.RegisterManaged(driver.CodexAppServer, peer)
		serving, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- daemon.Serve(serving) }()
		client, e := operator.NewClientWithResponses("http://" + daemon.Addr())
		require.NoError(t, e)
		return daemon, client, func() { stop(); require.NoError(t, <-done) }
	}
	daemon, client, stop := start()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	// Act through reviewed choices. A tampered target must not create anything.
	options, err := client.GetLaunchOptionsWithResponse(ctx)
	require.NoError(t, err)
	require.NotNil(t, options.JSON200)
	require.Equal(t, []string{"review"}, options.JSON200.Configurations)
	resolution, err := client.ResolveWorkspaceWithResponse(ctx, operator.WebWorkspace{
		Configuration: "review",
		Cwd:           dir,
		Revision:      options.JSON200.Revision,
	})
	require.NoError(t, err)
	require.NotNil(t, resolution.JSON200)
	require.Equal(t, []string{"audit"}, resolution.JSON200.Workflows)
	create := operator.WebCreateTask{
		OperationId:   "launch",
		Configuration: "review",
		Cwd:           dir,
		PhysicalCwd:   flows,
		Revision:      options.JSON200.Revision,
		Workflow:      new("audit"),
	}
	invalid, err := client.CreateTaskWithResponse(ctx, create)
	require.NoError(t, err)
	require.NotNil(t, invalid.JSON409)
	create.PhysicalCwd = resolution.JSON200.PhysicalCwd
	if scenario == "invalid" {
		// Act with a supplied but empty selection. Do not silently drop it.
		create.Workflow = new("")
		blank, e := client.CreateTaskWithResponse(ctx, create)
		require.NoError(t, e)
		require.NotNil(t, blank.JSON400)
		create.Workflow = new("audit")
	}
	// Assert failed workflow activation rolls back even the operation ID.
	inject := func(query string) {
		require.NoError(
			t,
			daemon.db.Transact(ctx, func(tx *sql.Tx) error { _, e := tx.ExecContext(ctx, query); return e }),
		)
	}
	inject(
		`CREATE TRIGGER reject_run BEFORE INSERT ON workflow_runs BEGIN SELECT RAISE(ABORT,'no workflow storage'); END`,
	)
	rejected, err := client.CreateTaskWithResponse(ctx, create)
	require.NoError(t, err)
	require.NotNil(t, rejected.JSON500)
	inject(`DROP TRIGGER reject_run`)
	created, err := client.CreateTaskWithResponse(ctx, create)
	require.NoError(t, err)
	require.NotNil(t, created.JSON202, string(created.Body))
	id := created.JSON202.TaskId
	snapshot := func() *operator.WebTaskResponse {
		r, e := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
		require.NoError(t, e)
		require.NotNil(t, r.JSON200, string(r.Body))
		return r.JSON200
	}
	connect := func() fixtureOpen {
		var o fixtureOpen
		select {
		case o = <-opened:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		require.Equal(t, id, o.request.Request.ID)
		require.NotEmpty(t, o.request.Proof)
		require.Equal(t, "http://"+daemon.Addr(), o.request.DaemonURL)
		session := connectManagedTestMCP(t, ctx, o.request.DaemonURL+mcpwire.Path, o.request.Proof)
		defer func() { _ = session.Close() }()
		_, e := session.ListTools(ctx, nil)
		require.NoError(t, e)
		return o
	}
	require.Len(t, snapshot().Workflows, 1)
	message := operator.WebMessage{
		OperationId: "send",
		Text:        "  Hello\n\n**world**\n",
	}
	early, err := client.SendMessageWithResponse(ctx, id, message)
	require.NoError(t, err)
	require.NotNil(t, early.JSON409)
	// Act by listing tools and observing readiness on the task stream before Send.
	watch := func(after int64, status string) {
		resp, reader := openSSEStream(
			t,
			ctx,
			"http://"+daemon.Addr()+fmt.Sprintf("/api/v1/web/stream?task=%s&after_seq=%d", id, after),
			"",
			nil,
		)
		defer func() { _ = resp.Body.Close() }()
		requireSSEConnected(t, reader)
		for {
			frame := readSSEFrame(t, reader)
			if frame.event == "task_changed" && snapshot().Chat.Status == status {
				return
			}
		}
	}
	if scenario == "prepare" {
		// Assert failed launch preserves the initial run and can be retried without input.
		watch(0, "failed")
		before := snapshot()
		require.Contains(t, *before.Chat.Error, "fixture unavailable")
		retry, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "retry"})
		require.NoError(t, e)
		require.NotNil(t, retry.JSON202)
		shared, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "share"})
		require.NoError(t, e)
		require.NotNil(t, shared.JSON202)
		require.Equal(t, retry.JSON202.Epoch, shared.JSON202.Epoch)
		require.Equal(t, before.Workflows, snapshot().Workflows)
	}
	open := connect()
	watch(0, "ready")
	sent, err := client.SendMessageWithResponse(ctx, id, message)
	require.NoError(t, err)
	require.NotNil(t, sent.JSON202, string(sent.Body))
	replay, err := client.SendMessageWithResponse(ctx, id, message)
	require.NoError(t, err)
	require.Equal(t, sent.JSON202, replay.JSON202)
	message.Text = "conflicting"
	conflict, err := client.SendMessageWithResponse(ctx, id, message)
	require.NoError(t, err)
	require.NotNil(t, conflict.JSON409)
	var input uc.Input
	select {
	case input = <-submitted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.Equal(t, "  Hello\n\n**world**\n", input.Text)
	require.NotEmpty(t, input.Context)
	barrier := func(kind uc.DriverEventKind) error {
		return uc.NewBarrierEvent(kind, open.request.Request.Epoch).
			ForAttempt(input.AttemptID).
			Publish(ctx, open.events)
	}
	if scenario == "storage" {
		inject(
			`CREATE TRIGGER reject_write BEFORE INSERT ON session_activity BEGIN SELECT RAISE(ABORT,'storage denied'); END`,
		)
		require.ErrorContains(t, barrier(uc.GuidedInputSent), "storage denied")
		require.NotNil(t, snapshot().Chat.Error)
		require.Contains(t, *snapshot().Chat.Error, "storage denied")
		inject(`DROP TRIGGER reject_write`)
		return
	}
	if scenario == "rebind" {
		// Arrange a crash before any native write and fail only the fresh binding.
		inject(`CREATE TRIGGER reject_binding BEFORE UPDATE OF managed_epoch ON orchestrators
 BEGIN SELECT RAISE(ABORT,'cannot rebind'); END`)
		crashDir := t.TempDir()
		saveCrashImage(t, ctx, cfg.StateDir, crashDir)
		stop()
		stop = nil
		cfg.StateDir = crashDir
		// Act after the pre-serve reconciliation, when opening can reach loopback MCP.
		restored, e := New(ctx, cfg, load, new(slog.LevelVar), "test")
		require.NoError(t, e)
		// Assert transport shutdown cannot mask the admission failure.
		require.ErrorContains(t, restored.Serve(ctx), "cannot rebind")
		return
	}
	if scenario != "unsent" {
		require.NoError(t, barrier(uc.GuidedInputSent))
		require.ErrorIs(
			t,
			uc.NewBarrierEvent(uc.TurnAccepted, open.request.Request.Epoch).ForAttempt(42).Publish(ctx, open.events),
			uc.ErrStaleHandle,
		)
	}
	if scenario == "rollback" {
		// Arrange a verified start whose reservation fails *after* allocation and effect linkage.
		inject(`CREATE TRIGGER reject_child BEFORE INSERT ON session_events BEGIN SELECT RAISE(ABORT,'no child'); END`)
		session := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
		defer func() { _ = session.Close() }()
		// Act through the real MCP boundary. The attempted call must not prove execution.
		//nolint:exhaustruct_v5 // Leave optional SDK request metadata at the default.
		response, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "subagent_start", Arguments: map[string]any{
			"orchestrator_token": "managed", "subagent": "worker", "cwd": dir, "description": "Child", "prompt": "Go",
		}})
		require.NoError(t, e)
		require.True(t, response.IsError)
		require.Error(t, barrier(uc.RetryInput))
		require.Empty(t, snapshot().Sessions)
	}
	exerciseManagedCalls(t, ctx, scenario, dir, open, snapshot, barrier)
	if scenario == "restart" || scenario == "unsent" || scenario == "lost" {
		// Arrange a crash image before graceful shutdown can reconcile input or release the binding.
		crashDir := t.TempDir()
		saveCrashImage(t, ctx, cfg.StateDir, crashDir)
		stop()
		cfg.StateDir = crashDir
		stop = nil
		daemon, client, stop = start()
		// Assert a lost creation receipt reconciles even after catalog revision and process changes.
		replayed, e := client.CreateTaskWithResponse(ctx, create)
		require.NoError(t, e)
		require.NotNil(t, replayed.JSON202)
		require.Equal(t, id, replayed.JSON202.TaskId)
		if scenario == "unsent" {
			open = connect()
			select {
			case next := <-submitted:
				require.Equal(t, input, next)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			require.NoError(t, barrier(uc.GuidedInputSent))
			submittedDone <- nil
			require.NoError(t, uc.NewSettlementEvent(open.request.Request.Epoch, execution.Settlement{
				Response:     "done",
				Failure:      nil,
				Stopped:      false,
				NonResumable: false,
			}).ForAttempt(input.AttemptID).Publish(ctx, open.events))
			watch(0, "ready")
			require.Equal(t, "acknowledged", *snapshot().Chat.Delivery)
			return
		}
	} else if scenario == "output" {
		p := execution.Progress{
			Kind:    execution.Text,
			Text:    "partial",
			Tool:    "",
			ToolID:  "",
			Subject: "",
			Args:    nil,
			Failed:  false,
		}
		update := uc.NewOutputEvent(1, p).ForAttempt(1)
		update.Delta = true
		update.ItemID = "reply"
		require.NoError(t, update.Publish(ctx, open.events))
		require.NoError(t, barrier(uc.TurnAccepted))
		submittedDone <- nil
		settled := uc.NewSettlementEvent(1, execution.Settlement{
			Response:     "full",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		}).ForAttempt(1)
		settled.ItemID = update.ItemID
		require.NoError(t, settled.Publish(ctx, open.events))
		watch(0, "ready")
	} else if scenario == "refusal" {
		submittedDone <- uc.RefusalError{Cause: errors.New("denied")}
		watch(0, "failed")
	} else {
		submittedDone <- errors.New("lost transport")
		watch(0, "failed")
	}
	// Assert the result, native acceptance, original position, and receipt survive independent reads.
	view := snapshot()
	require.NotNil(t, view.Chat.Delivery)
	receipt, err := client.GetOperationWithResponse(ctx, "send")
	require.NoError(t, err)
	require.NotNil(t, receipt.JSON200)
	if scenario == "output" {
		require.Equal(t, "completed", receipt.JSON200.Disposition)
	} else {
		require.Equal(t, "failed", receipt.JSON200.Disposition)
		require.NotNil(t, receipt.JSON200.Error)
	}
	switch scenario {
	case "discovery", "lost", "prepare", "invalid", "rollback":
		require.Equal(t, "uncertain", *view.Chat.Delivery)
	case "refusal":
		require.Equal(t, "refused", *view.Chat.Delivery)
	default:
		require.Equal(t, "acknowledged", *view.Chat.Delivery)
		require.Equal(t, "Hello", view.Task.Title)
	}
	if scenario == "tool" || scenario == "restart" {
		require.Len(t, view.Sessions, 1)
		require.Equal(t, "failed", string(*view.Chat.Outcome))
		var instruction, call int64
		for _, ev := range view.Timeline {
			if ev.Chat == nil {
				continue
			}
			if ev.Kind == "input_sent" {
				require.Zero(t, instruction)
				instruction = ev.Cursor
				require.Equal(t, input.Text, *ev.Chat.Text)
			}
			if ev.Chat.TargetId != nil {
				call = ev.Cursor
				require.NotEmpty(t, *ev.Chat.CallId)
				require.Equal(t, view.Sessions[0].Id, *ev.Chat.TargetId)
			}
		}
		require.Positive(t, instruction)
		require.Greater(t, call, instruction)
	}
	if scenario == "output" {
		verifyTaskStream(t, ctx, daemon, client, id, view)
	}
	if scenario == "restart" {
		resumed, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "resume"})
		require.NoError(t, e)
		require.NotNil(t, resumed.JSON202)
		next := connect()
		require.Equal(t, "native", next.request.Request.BackendID)
		require.NotEqual(t, open.request.Proof, next.request.Proof)
		watch(0, "ready")
		require.Len(t, snapshot().Workflows, 1)
	}
}
