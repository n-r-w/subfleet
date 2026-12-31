//go:build integration

package app

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestWorkbenchSteerCheckoutLoss refuses only the admitted steer when its checkout vanishes before dispatch.
func TestWorkbenchSteerCheckoutLoss(t *testing.T) {
	t.Parallel()
	// Arrange a real daemon and a driver whose acknowledged submission can stay blocked before steer dispatch.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	_, _, cfgPath := managedWorkspace(t)
	load := func() (config.Config, error) { return LoadConfig(cfgPath) }
	cfg, err := load()
	require.NoError(t, err)
	stateSeed.Copy(t, cfg.StateDir)
	cwd := t.TempDir()
	peer, opened, submitted, release := managedPeer(t, cwd, "steer-checkout-loss")
	daemon, err := New(ctx, cfg, load, new(slog.LevelVar), "test")
	require.NoError(t, err)
	daemon.executor.RegisterManaged(driver.CodexAppServer, peer)
	serving, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- daemon.Serve(serving) }()
	defer func() { stop(); require.NoError(t, <-done) }()
	base := "http://" + daemon.Addr()
	client, err := operator.NewClientWithResponses(base)
	require.NoError(t, err)
	options, err := client.GetLaunchOptionsWithResponse(ctx)
	require.NoError(t, err)
	require.NotNil(t, options.JSON200)
	created, err := client.CreateTaskWithResponse(ctx, operator.WebCreateTask{
		Configuration: "review",
		Cwd:           cwd,
		OperationId:   "launch",
		PhysicalCwd:   cwd,
		Revision:      options.JSON200.Revision,
		Workflow:      nil,
		WorktreeId:    nil,
		Model:         nil,
		Thinking:      nil,
	})
	require.NoError(t, err)
	require.NotNil(t, created.JSON202, string(created.Body))
	id := created.JSON202.TaskId
	open := receiveStarting(t, ctx, opened)
	advertiseCommands(t, ctx, open)
	mcp := connectManagedTestMCP(t, ctx, open.request.DaemonURL+mcpwire.Path, open.request.Proof)
	defer func() { _ = mcp.Close() }()
	_, err = mcp.ListTools(ctx, nil)
	require.NoError(t, err)
	stream, frames := openSSEStream(t, ctx, base+"/api/v1/web/stream?task="+id, "", nil)
	defer func() { _ = stream.Body.Close() }()
	requireSSEConnected(t, frames)
	snapshot := func() *operator.WebTaskResponse {
		task, readErr := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
		require.NoError(t, readErr)
		require.NotNil(t, task.JSON200, string(task.Body))
		return task.JSON200
	}
	await := func(ready func() bool) {
		for !ready() {
			readSSEFrame(t, frames)
		}
	}
	await(func() bool { return snapshot().Chat.Status == "ready" })
	message := operator.WebMessage{
		Binding:            nil,
		OperationId:        "first",
		SteerAttempt:       nil,
		Command:            nil,
		Epoch:              nil,
		CapabilityRevision: nil,
		Text:               "original turn",
	}
	first, err := upload.SendMessage(ctx, t, client, id, message)
	require.NoError(t, err)
	require.NotNil(t, first.JSON202, string(first.Body))
	input := receiveStarting(t, ctx, submitted)
	epoch := open.request.Request.Epoch
	acknowledge := func(attempt int64) {
		for _, kind := range []uc.DriverEventKind{uc.GuidedInputSent, uc.TurnAccepted} {
			require.NoError(t, uc.NewBarrierEvent(kind, epoch).ForAttempt(attempt).Publish(ctx, open.events))
		}
	}
	acknowledge(input.AttemptID)
	working := snapshot().Chat
	require.True(t, working.Controls.CanSteer)

	// Act by admitting a steer, then removing the checkout before the actor can dispatch it.
	steer, err := upload.SendMessage(ctx, t, client, id, operator.WebMessage{
		Binding:            nil,
		OperationId:        "steer",
		SteerAttempt:       working.AttemptId,
		Command:            nil,
		Epoch:              &working.Epoch,
		CapabilityRevision: &working.Controls.CapabilityRevision,
		Text:               "not delivered",
	})
	require.NoError(t, err)
	require.NotNil(t, steer.JSON202, string(steer.Body))
	parked := cwd + ".parked"
	require.NoError(t, os.Rename(cwd, parked))
	t.Cleanup(func() {
		if _, statErr := os.Stat(parked); statErr == nil {
			require.NoError(t, os.Rename(parked, cwd))
		}
	})
	release <- nil

	// Assert the steer receipt settles as refused without releasing the acknowledged turn.
	receipt := func(id string) *operator.WebReceipt {
		r, readErr := client.GetOperationWithResponse(ctx, id)
		require.NoError(t, readErr)
		require.NotNil(t, r.JSON200)
		return r.JSON200
	}
	await(func() bool { return receipt("steer").Disposition != steer.JSON202.Disposition })
	require.Equal(t, "failed", receipt("steer").Disposition)
	require.Equal(t, "working", snapshot().Chat.Status)

	// Act by settling the original turn on the same handle, then restore the checkout and send again.
	settle := func(attempt int64, answer string) {
		event := uc.NewSettlementEvent(epoch, execution.Settlement{
			Response:     answer,
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		}).ForAttempt(attempt)
		event.Ack = make(chan error, 1)
		require.NoError(t, event.Publish(ctx, open.events))
	}
	settle(input.AttemptID, "original answer")
	require.NoError(t, os.Rename(parked, cwd))
	message.OperationId, message.Text = "second", "next turn"
	next, err := upload.SendMessage(ctx, t, client, id, message)
	require.NoError(t, err)
	require.NotNil(t, next.JSON202, string(next.Body))
	second := receiveStarting(t, ctx, submitted)
	acknowledge(second.AttemptID)
	release <- nil
	settle(second.AttemptID, "next answer")

	// Assert both chat inputs completed durably, and only real assistant answers were recorded.
	require.Equal(t, "completed", receipt("first").Disposition)
	require.Equal(t, "completed", receipt("second").Disposition)
	var finished, steered int
	require.NoError(t, daemon.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE kind='turn_finished'),
 COUNT(*) FILTER (WHERE kind='turn_steered') FROM managed_events WHERE owner=?`, id).Scan(&finished, &steered))
	require.Equal(t, 2, finished)
	require.Zero(t, steered)
}
