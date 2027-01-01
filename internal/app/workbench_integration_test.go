//go:build integration

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestWorkbenchDirectories browses the daemon host through the generated client without launching a task.
func TestWorkbenchDirectories(t *testing.T) {
	t.Parallel()
	// Arrange an isolated daemon and a host workspace outside its state directory.
	ctx := t.Context()
	daemon, stop := startWebMonitorDaemon(t, ctx, "server: {port: 0, state_dir: state, auto_archive_after_days: 0}\n")
	defer stop()
	client, err := operator.NewClientWithResponses("http://" + daemon.Addr())
	require.NoError(t, err)
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	dir := t.TempDir()
	repo, hidden := filepath.Join(dir, "repo"), filepath.Join(dir, ".hidden")
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".git"), 0o700))
	require.NoError(t, os.Mkdir(hidden, 0o700))
	file := filepath.Join(hidden, ".git")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	alias := filepath.Join(dir, "alias")
	require.NoError(t, os.Symlink(repo, alias))
	require.NoError(t, os.Symlink(filepath.Join(dir, "absent"), filepath.Join(dir, "broken")))

	// Arrange an older workspace, then another one, then reuse the first.
	require.NoError(t, daemon.db.Transact(ctx, func(tx *sql.Tx) error {
		_, insertErr := tx.ExecContext(ctx, `INSERT INTO orchestrators(id, token_hash, initialized_at_ms, physical_cwd)
 VALUES ('first', 'h1', 1, ?), ('second', 'h2', 2, ?), ('reuse', 'h3', 3, ?)`, repo, hidden, repo)
		return insertErr
	}))
	// Act through the launch options endpoint.
	options, err := client.GetLaunchOptionsWithResponse(ctx)
	// Assert reuse puts the alphabetically later workspace first exactly once.
	require.NoError(t, err)
	require.NotNil(t, options.JSON200)
	require.Equal(t, []string{repo, hidden}, options.JSON200.Directories)

	// Arrange newer managed chat activity in the older orchestrator without creating a new owner or child.
	require.NoError(t, daemon.db.Transact(ctx, func(tx *sql.Tx) error {
		if _, execErr := tx.ExecContext(
			ctx,
			`INSERT INTO managed_chats(orchestrator_id, configuration) VALUES ('second', 'pi')`,
		); execErr != nil {
			return execErr
		}
		const insertConversation = `INSERT INTO managed_conversations(owner, settings, revision, attempt_id, status)
 VALUES ('second', '{}', 1, 1, 'ready')`
		if _, execErr := tx.ExecContext(ctx, insertConversation); execErr != nil {
			return execErr
		}
		var eventID int64
		const insertEvent = `INSERT INTO managed_events(owner, kind, item_id, delta, tool_failed)
 VALUES ('second', 'text', 'm1', 0, 0) RETURNING id`
		if scanErr := tx.QueryRowContext(ctx, insertEvent).Scan(&eventID); scanErr != nil {
			return scanErr
		}
		const insertActivity = `INSERT INTO session_activity(task_id, caller_id, created_at_ms, managed_event)
 VALUES ('second', 'second', 10, ?)`
		_, insertErr := tx.ExecContext(ctx, insertActivity, eventID)
		return insertErr
	}))
	// Act through the launch options endpoint again.
	options, err = client.GetLaunchOptionsWithResponse(ctx)
	// Assert recent managed turn activity promotes that workspace to the front.
	require.NoError(t, err)
	require.NotNil(t, options.JSON200)
	require.Equal(t, []string{hidden, repo}, options.JSON200.Directories)

	// Act without query parameters.
	initial, err := client.ListDirectoriesWithResponse(ctx, nil)
	// Assert the daemon starts at home.
	require.NoError(t, err)
	require.NotNil(t, initial.JSON200)
	require.Equal(t, filepath.Clean(home), initial.JSON200.Path)
	require.Equal(t, filepath.Clean(home), initial.JSON200.HomePath)

	// Act with both visibility settings.
	for _, show := range []bool{false, true} {
		result, listErr := client.ListDirectoriesWithResponse(ctx, &operator.ListDirectoriesParams{
			Path:          &dir,
			ShowHidden:    &show,
			CheckProjects: nil,
		})
		// Assert both types of Git marker and directory aliases survive transport.
		require.NoError(t, listErr)
		require.NotNil(t, result.JSON200)
		require.Equal(t, dir, result.JSON200.Path)
		require.False(t, result.JSON200.IsRoot)
		require.Equal(t, filepath.Dir(dir), *result.JSON200.ParentPath)
		entries := []operator.WebDirectoryEntry{
			{Name: "alias", Path: alias, IsGit: true, AlreadyAdded: nil},
			{Name: "repo", Path: repo, IsGit: true, AlreadyAdded: nil},
		}
		if show {
			entries = append(
				[]operator.WebDirectoryEntry{{Name: ".hidden", Path: hidden, IsGit: true, AlreadyAdded: nil}},
				entries...)
		}
		require.Equal(t, entries, result.JSON200.Entries)
	}

	// Act at the host root.
	root := "/"
	top, err := client.ListDirectoriesWithResponse(ctx, &operator.ListDirectoriesParams{
		Path:          &root,
		ShowHidden:    nil,
		CheckProjects: nil,
	})
	// Assert there is no parent field, even as null.
	require.NoError(t, err)
	require.NotNil(t, top.JSON200)
	require.True(t, top.JSON200.IsRoot)
	require.NotContains(t, string(top.Body), `"parent_path"`)

	// Act with invalid paths.
	for _, path := range []string{"relative", filepath.Join(dir, "missing"), file} {
		result, listErr := client.ListDirectoriesWithResponse(ctx, &operator.ListDirectoriesParams{
			Path:          &path,
			ShowHidden:    nil,
			CheckProjects: nil,
		})
		// Assert actionable validation errors identify the rejected input.
		require.NoError(t, listErr)
		require.NotNil(t, result.JSON400)
		require.Equal(t, "path", *result.JSON400.Field)
		require.Contains(t, result.JSON400.Error, path)
	}
}

func replyDelta(text string) uc.DriverEvent {
	event := uc.NewOutputEvent(1, execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  "",
		ToolOutput:  "",
		Kind:        execution.Text,
		Text:        text,
		Tool:        "",
		ToolID:      "",
		Subject:     "",
		Args:        nil,
		Failed:      false,
	}).ForAttempt(1)
	event.Delta, event.ItemID = true, "reply"
	return event
}

func assertPartialReply(t *testing.T, view *operator.WebTaskResponse) {
	t.Helper()
	var progress string
	for _, item := range view.Timeline {
		if item.Kind == "text" {
			require.Equal(t, "reply", item.Chat.ItemId)
			progress += *item.Chat.Text
		}
	}
	require.Equal(t, "partial", progress)
}

// TestManagedFirstTurn exercises real binding discovery, operator receipts, ordered activity and cold recovery.
func TestManagedFirstTurn(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{
		"tool", "discovery", "output", "shutdown", "storage", "storage-stop", "refusal", "restart", "unsent", "auto-resume",
		"lost", "prepare", "workflow", "invalid", "rollback", "rebind", "fifo", "pause", "selection", "commands",
		"replacement", "effect-first", "wake-first", "stop-before-resume", "drain-before-resume", "resume-before-stop",
		"stop-command", "stop-command-failed", "stop-command-restart", "stop-command-failed-restart",
		"stop-command-failed-completed", "stop-command-refused",
		"stop", "branch", "drain", "stop-error", "idle-branch", "stop-restart", "stop-starting", "stop-images",
		"compact-idle", "compact-busy", "compact-refused", "compact-uncertain", "compact-stop",
		"compact-pending-stop", "compact-pending-drain", "compact-reopen-success", "compact-reopen-lost",
		"compact-reopen-removed", "compact-reopen-recover", "compact-reopen-recover-removed", "compact-recover-ready",
		"compact-steer", "compact-stop-natural", "compact-stop-refused", "compact-turn-failed",
		"compact-archive", "compact-delete", compactTurnRecoverRemoved,
		"stop-followup", "stop-fault", "stop-retained", "stop-tool", "stop-tool-observed",
		"stop-unproven", "provisional-ok", "non-resumable",
		"archive-stopped", "archive-drain", "archive-idle", "archive-idle-close-error", "archive-interrupt-error",
		"archive-restart", "starting-text", "starting-images", "starting-refusal", "starting-failure", "starting-restart",
		"starting-overflow-same", "starting-overflow-unnamed", "starting-overflow-different",
	} {
		t.Run(scenario, func(t *testing.T) { t.Parallel(); checkManagedTurn(t, scenario) })
	}
}

// checkManagedMemoryTools verifies the public MCP/HTTP path on one reused authenticated session.
func checkManagedMemoryTools(
	t *testing.T, ctx context.Context, session *mcp.ClientSession, client *operator.ClientWithResponses, project string,
) {
	t.Helper()
	// Act and assert each visible tool returns its expected result shape on an empty conversation.
	recall := callMCPTool(t, ctx, session, "memory_recall", map[string]any{"query": "needle"})
	require.Empty(t, recall["hits"])
	get := callMCPTool(t, ctx, session, "memory_get", nil)
	require.EqualValues(t, 0, get["total_turns"])
	require.Empty(t, get["turns"])
	require.NotContains(t, get, "next_cursor")
	scan := callMCPTool(t, ctx, session, "memory_scan", map[string]any{"query": "needle"})
	require.EqualValues(t, 0, scan["total_matches"])
	require.Empty(t, scan["hits"])
	sketch := callMCPTool(t, ctx, session, "memory_sketch", nil)
	require.EqualValues(t, 0, sketch["total_turns"])
	require.Empty(t, sketch["entries"])
	history := callMCPTool(t, ctx, session, "memory_sessions", nil)
	require.NotEmpty(t, history["sessions"])

	// Act through the public project policy route. Assert the existing MCP session immediately loses memory access.
	resp, err := client.UpdateProjectMemoryWithResponse(
		ctx,
		project,
		operator.WebProjectMemoryUpdate{Excluded: mo.Some(true)},
	)
	require.NoError(t, err)
	require.NotNil(t, resp.JSON200, string(resp.Body))
	listed, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	for _, tool := range listed.Tools {
		require.False(t, strings.HasPrefix(tool.Name, "memory_"))
	}
	//nolint:exhaustruct_v5 // The SDK defaults optional request metadata.
	denied, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "memory_sessions", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.True(t, denied.IsError)
	resp, err = client.UpdateProjectMemoryWithResponse(
		ctx,
		project,
		operator.WebProjectMemoryUpdate{Excluded: mo.Some(false)},
	)
	require.NoError(t, err)
	require.NotNil(t, resp.JSON200, string(resp.Body))
	require.True(t, resp.JSON200.IndexingQueued)
}

// checkManagedTurn runs a single managed-turn scenario through the real daemon.
func checkManagedTurn(t *testing.T, scenario string) {
	t.Helper()
	const operationTimeout = 10 * time.Second
	const scenarioWatchdog = 35 * time.Second
	// Arrange an isolated state directory, a real MCP child process fixture and a managed peer.
	dir, flows, cfgPath := managedWorkspace(t)
	load := func() (cfg config.Config, err error) { return LoadConfig(cfgPath) }
	cfg, err := load()
	require.NoError(t, err)
	if scenario == "compact-reopen-recover-removed" || scenario == compactTurnRecoverRemoved {
		dir = t.TempDir()
	}
	stateSeed.Copy(t, cfg.StateDir)
	var peer *MockManagedDriver
	var opened chan fixtureOpen
	var submitted chan uc.Input
	var submittedDone chan error
	if strings.HasPrefix(scenario, "starting-") {
		peer, opened, submitted, submittedDone = startingUploadPeer(t, dir, scenario)
	} else {
		peer, opened, submitted, submittedDone = managedPeer(t, dir, scenario)
	}
	var managed uc.ManagedDriver = peer
	if scenario == "tool" {
		// Declare a ceiling smaller than the universal default before the bridge discovers tools.
		limit := NewMockWaitLimitedDriver(gomock.NewController(t))
		limit.EXPECT().ManagedWaitLimit(gomock.Any()).Return(mo.Some(150 * time.Second))
		managed = struct {
			*MockManagedDriver
			*MockWaitLimitedDriver
		}{
			MockManagedDriver:     peer,
			MockWaitLimitedDriver: limit,
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), scenarioWatchdog)
	defer cancel()
	var beforeServe func(*Service)
	start := func() (*Service, *operator.ClientWithResponses, func()) {
		startup, cancelStartup := context.WithTimeout(ctx, operationTimeout)
		defer cancelStartup()
		daemon, e := New(startup, cfg, load, new(slog.LevelVar), "test")
		require.NoError(t, e)
		daemon.executor.RegisterManaged(driver.CodexAppServer, managed)
		if beforeServe != nil {
			beforeServe(daemon)
		}
		serving, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- daemon.Serve(serving) }()
		client, e := operator.NewClientWithResponses("http://"+daemon.Addr(),
			operator.WithHTTPClient(&http.Client{
				Transport:     nil,
				CheckRedirect: nil,
				Jar:           nil,
				Timeout:       operationTimeout,
			}),
		)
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
		WorktreeId:    nil,
		Configuration: "review",
		Cwd:           dir,
		Revision:      options.JSON200.Revision,
	})
	require.NoError(t, err)
	require.NotNil(t, resolution.JSON200)
	require.Equal(t, []string{"audit", "build"}, resolution.JSON200.Workflows)
	create := operator.WebCreateTask{
		WorktreeId:    nil,
		OperationId:   "launch",
		Configuration: "review",
		Cwd:           dir,
		PhysicalCwd:   flows,
		Revision:      options.JSON200.Revision,
		Workflow:      new("audit"),
		Model:         nil,
		Thinking:      nil,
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
	receiveOpen := func() fixtureOpen {
		ctx, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		var o fixtureOpen
		select {
		case o = <-opened:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		require.Equal(t, id, o.request.Request.ID)
		require.NotEmpty(t, o.request.Proof)
		require.Equal(t, "http://"+daemon.Addr(), o.request.DaemonURL)
		return o
	}
	listTools := func(o fixtureOpen) {
		if o.request.Request.BackendID != "" {
			switch scenario {
			case "auto-resume":
				publishModel(t, ctx, o, 1, "vision", 1)
			case "stop-images":
				publishModel(t, ctx, o, 1, "limited", 1)
			}
		}
		session := connectManagedTestMCP(t, ctx, o.request.DaemonURL+mcpwire.Path, o.request.Proof)
		defer func() { _ = session.Close() }()
		_, e := session.ListTools(ctx, nil)
		require.NoError(t, e)
		if scenario == "discovery" {
			checkManagedMemoryTools(t, ctx, session, client, snapshot().Task.Project.Key)
		}
	}
	connect := func() fixtureOpen {
		o := receiveOpen()
		listTools(o)
		return o
	}
	require.Len(t, snapshot().Workflows, 1)
	message := operator.WebMessage{
		Binding:            nil,
		OperationId:        "send",
		SteerAttempt:       nil,
		Command:            nil,
		Epoch:              nil,
		CapabilityRevision: nil,
		Text:               "  Hello\n\n**world**\n",
	}
	// Observe lifecycle changes on the task stream without racing readiness.
	watch := func(after int64, status string) {
		ctx, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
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
	restart := func() {
		crashDir := t.TempDir()
		saveCrashImage(t, ctx, cfg.StateDir, crashDir)
		stop()
		cfg.StateDir = crashDir
		stop = nil
		daemon, client, stop = start()
	}
	if strings.HasPrefix(scenario, "compact-reopen-") {
		open := connect()
		watch(0, chat.Ready)
		checkWorkbenchCompactionReopen(t, ctx, daemon, id, dir, scenario, open, snapshot, receiveOpen, listTools, watch,
			func() *operator.ClientWithResponses { return client }, restart, submitted, submittedDone)
		return
	}
	if strings.HasPrefix(scenario, "compact-") {
		open := connect()
		watch(0, chat.Ready)
		checkWorkbenchCompaction(t, ctx, daemon, client, id, scenario, open, snapshot, submitted, submittedDone,
			func() *operator.ClientWithResponses { restart(); return client })
		return
	}
	if strings.HasPrefix(scenario, "starting-") {
		checkStartingUpload(t, ctx, scenario, id, message, func() *operator.ClientWithResponses { return client },
			snapshot, receiveOpen, listTools, watch, restart, submitted, submittedDone)
		return
	}
	if scenario == "prepare" {
		// Assert failed launch records a failed operation receipt, preserves the initial run, and can be retried.
		watch(0, "failed")
		before := snapshot()
		require.Contains(t, *before.Chat.Error, "fixture unavailable")
		launch, e := client.GetOperationWithResponse(ctx, "launch")
		require.NoError(t, e)
		require.NotNil(t, launch.JSON200)
		require.Equal(t, "failed", launch.JSON200.Disposition)
		retry, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "retry"})
		require.NoError(t, e)
		require.NotNil(t, retry.JSON202)
		shared, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "share"})
		require.NoError(t, e)
		require.NotNil(t, shared.JSON202)
		require.Equal(t, retry.JSON202.Epoch, shared.JSON202.Epoch)
		require.Equal(t, before.Workflows, snapshot().Workflows)
	}
	cancelOpen := func(reserve bool) {
		// Act before a bound tool listing is available.
		select {
		case <-opened:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		preview, e := client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
		require.NoError(t, e)
		if reserve {
			require.False(t, preview.JSON200.Available)
			accepted, sendErr := upload.SendMessage(ctx, t, client, id, message)
			require.NoError(t, sendErr)
			require.NotNil(t, accepted.JSON202, string(accepted.Body))
			preview, e = client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
			require.NoError(t, e)
		}
		require.True(t, preview.JSON200.Available)
		confirmStop(t, ctx, client, operator.WebStop{
			OperationId: "cancel-open",
			TaskId:      id,
			SessionId:   nil,
			ScopeToken:  preview.JSON200.ScopeToken,
		}, false)
		// Assert the canceled input remains visible and the chat can be reopened.
		canceled := snapshot()
		require.True(t, canceled.Chat.CanOpen)
		require.Equal(t, new("canceled"), canceled.Chat.Delivery)
		progress, e := client.GetOperationWithResponse(ctx, "cancel-open")
		require.NoError(t, e)
		require.NotNil(t, progress.JSON200)
		member := (*progress.JSON200.Members)[0]
		require.Equal(t, "stopped", member.Disposition)
		require.Equal(t, new("user"), member.StoppedBy)
	}
	assertIdleReopen := func() {
		// Assert a content-free reopen does not expose a Stop for the prior turn.
		preview, e := client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
		require.NoError(t, e)
		require.False(t, preview.JSON200.Available)
	}
	if scenario == "stop-starting" {
		cancelOpen(true)
		return
	}
	open := connect()
	watch(0, "ready")
	if scenario == "invalid" {
		assertUnassociatedWait(t, ctx, daemon.db, id, open)
	}
	if scenario == "commands" {
		checkCommands(t, ctx, client, id, open, snapshot)
	}
	if scenario == "selection" {
		checkSelection(t, ctx, client, id, snapshot, options.JSON200.Revision, inject)
	}
	sent, err := upload.SendMessage(ctx, t, client, id, message)
	require.NoError(t, err)
	require.NotNil(t, sent.JSON202, string(sent.Body))
	replay, err := upload.SendMessage(ctx, t, client, id, message)
	require.NoError(t, err)
	require.Equal(t, sent.JSON202, replay.JSON202)
	message.Text = "conflicting"
	conflict, err := upload.SendMessage(ctx, t, client, id, message)
	require.NoError(t, err)
	require.NotNil(t, conflict.JSON409)
	receiveSubmission := func() uc.Input {
		t.Helper()
		submission, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		var input uc.Input
		select {
		case input = <-submitted:
		case <-submission.Done():
			t.Fatalf("waiting for managed peer submission: %v", submission.Err())
		}
		return input
	}
	input := receiveSubmission()
	require.Equal(t, "  Hello\n\n**world**\n", input.Text)
	require.NotEmpty(t, input.Context)
	barrier := func(kind uc.DriverEventKind) error {
		event := uc.NewBarrierEvent(kind, open.request.Request.Epoch).ForAttempt(input.AttemptID)
		if kind == uc.GuidedInputSent && provisionalTarget(scenario) {
			event.BackendID = mo.Some("native")
		}
		ctx, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		return event.Publish(ctx, open.events)
	}
	if scenario == "storage" || scenario == "storage-stop" {
		queued, e := upload.QueueMessage(ctx, t, client, id, operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "hold",
			Text:        "hold",
		})
		require.NoError(t, e)
		require.NotNil(t, queued.JSON202)
		inject(
			`CREATE TRIGGER reject_write BEFORE INSERT ON session_activity BEGIN SELECT RAISE(ABORT,'storage denied'); END`,
		)
		require.ErrorContains(t, barrier(uc.GuidedInputSent), "storage denied")
		require.NotNil(t, snapshot().Chat.Error)
		require.Contains(t, *snapshot().Chat.Error, "storage denied")
		inject(`DROP TRIGGER reject_write`)
		if scenario == "storage-stop" {
			// Arrange a visible storage fault before any Stop admission.
			before := snapshot().Chat
			require.False(t, *before.Stopping)
			require.Equal(t, "failed", before.Status)

			// Act by installing the independent fence without writing the conversation.
			require.NoError(t, daemon.db.Transact(ctx, func(tx *sql.Tx) error {
				const operation = `INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,disposition)
 VALUES ('fault-stop','stop',?,'digest',?,?,'stopping')`
				if _, err := tx.ExecContext(ctx, operation, id, id, before.Epoch); err != nil {
					return err
				}
				const exclude = `INSERT INTO stop_exclusions(operation,id) VALUES ('fault-stop',?)`
				_, err := tx.ExecContext(ctx, exclude, id)
				return err
			}))
			after := snapshot().Chat

			// Assert task detail combines the live diagnostic with the later durable exclusion.
			require.True(t, *after.Stopping)
			require.Equal(t, "failed", after.Status)
			require.NotNil(t, after.Error)
			require.Contains(t, *after.Error, "storage denied")
			return
		}
		// Act from another tab after the failed barrier.
		edit, e := upload.EditQueuedMessage(ctx, t, client, id, *queued.JSON202.ItemId, operator.WebEditMessage{
			Binding:     nil,
			EditOwner:   "tab",
			ImageIds:    []string{},
			OperationId: "late-edit",
			Text:        "changed",
			Revision:    1,
		})
		require.NoError(t, e)
		// Assert a controls mutation cannot retire a version-scoped durability fault.
		require.NotNil(t, edit.JSON409)
		require.Contains(t, *snapshot().Chat.Error, "storage denied")
		// Act after the faulty actor has retired and the writer is available again.
		review, e := client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
		require.NoError(t, e)
		require.NotNil(t, review.JSON200)
		confirmStop(t, ctx, client, operator.WebStop{
			OperationId: "stop-faulted",
			TaskId:      id,
			SessionId:   nil,
			ScopeToken:  review.JSON200.ScopeToken,
		}, false)
		// Assert the durable admission is actually canceled, not just marked stopped in the receipt.
		current := snapshot().Chat
		require.NotNil(t, current.Outcome)
		require.Equal(t, operator.WebSessionOutcomeStopped, *current.Outcome)
		require.True(t, current.Controls.Paused)
		return
	}
	if scenario == "stop-before-resume" || scenario == "drain-before-resume" || scenario == "resume-before-stop" {
		// Arrange a crash before input dispatch. Pause after Restore has scheduled a safe open.
		crashDir := t.TempDir()
		saveCrashImage(t, ctx, cfg.StateDir, crashDir)
		stop()
		stop = nil
		cfg.StateDir = crashDir
		var review branch.Scope
		intent := chat.Intent{
			ID:     "race",
			Kind:   branch.Stop,
			Target: id,
			Digest: "reviewed",
		}
		beforeServe = func(restored *Service) {
			review = reviewBeforeResume(t, ctx, restored, intent, scenario)
		}
		daemon, client, stop = start()
		// Act at the serialized resume barrier regardless of Serve's scheduling.
		require.NoError(t, daemon.executor.ResumeChats(ctx))
		if scenario != "resume-before-stop" {
			// Assert no new binding, launch or replay displaced the reviewed work.
			require.Equal(t, review.Members[0].Epoch, snapshot().Chat.Epoch)
			require.Empty(t, opened)
			if scenario == "stop-before-resume" {
				daemon.executor.InterruptMember(ctx, review.Members[0])
			}
			awaitStop(t, ctx, client, intent.ID, 1, false)
		} else {
			// Assert the old generation cannot cancel the replacement. Review it afresh.
			_, _, e := daemon.executor.Fence(ctx, intent, review)
			require.ErrorIs(t, e, branch.ErrChanged)
			require.Greater(t, snapshot().Chat.Epoch, review.Members[0].Epoch)
			cancelOpen(false)
		}
		require.Equal(t, new(operator.WebSessionOutcomeStopped), snapshot().Chat.Outcome)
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
	if strings.HasPrefix(scenario, "stop-command") {
		// Arrange an ordinary result followed by a blocked native command on the same handle.
		require.NoError(t, barrier(uc.TurnAccepted))
		submittedDone <- nil
		prior := execution.Settlement{
			Response:     "answer",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		}
		if strings.Contains(scenario, "failed") {
			prior.Failure = errors.New("ordinary failure")
		}
		event := uc.NewSettlementEvent(open.request.Request.Epoch, prior).ForAttempt(input.AttemptID)
		event.Ack = make(chan error, 1)
		require.NoError(t, event.Publish(ctx, open.events))
		before := snapshot()
		expected := operator.WebSessionOutcomeCompleted
		if prior.Failure != nil {
			expected = operator.WebSessionOutcomeFailed
		}
		require.Equal(t, &expected, before.Chat.Outcome)
		startSlowCommand(t, ctx, client, id, open, before.Chat.Epoch)
		// Act through the operator endpoint or pause at admission to reproduce a race.
		interruptCommand(t, ctx, daemon, client, id, scenario, submittedDone)
		if strings.HasSuffix(scenario, "restart") {
			crashDir := t.TempDir()
			saveCrashImage(t, ctx, cfg.StateDir, crashDir)
			stop()
			stop = nil
			cfg.StateDir = crashDir
			daemon, client, stop = start()
		}
		// Assert Stop follows the command's disposition; the prior turn retains its own result.
		assertCommandStop(t, ctx, client, scenario)
		after := snapshot()
		require.Equal(t, before.Chat.Outcome, after.Chat.Outcome)
		require.Nil(t, after.Chat.StoppedBy)
		require.Equal(t, before.Timeline, after.Timeline)
		return
	}
	switch scenario {
	case "shutdown":
		// Act by shutting down immediately after a burst, without another driver barrier.
		require.NoError(t, replyDelta("par").Publish(ctx, open.events))
		require.NoError(t, replyDelta("tial").Publish(ctx, open.events))
		stop()
		stop = nil
		daemon, client, stop = start()
		// Assert the interrupted reply survives before its terminal event.
		current := snapshot()
		require.Equal(t, "acknowledged", *current.Chat.Delivery)
		assertPartialReply(t, current)
		require.Equal(t, "turn_finished", current.Timeline[len(current.Timeline)-1].Kind)
		return
	case "stop-images":
		require.NoError(t, barrier(uc.TurnAccepted))
		checkReleasedEdit(t, ctx, client, id, open, snapshot, connect, watch)
		return
	case "stop-followup":
		require.NoError(t, barrier(uc.TurnAccepted))
		checkInstructionHistory(t, ctx, daemon.Addr(), snapshot())
		checkFollowupStop(t, ctx, client, id, dir, open, snapshot)
		var link string
		require.NoError(t, daemon.db.Reader.QueryRowContext(ctx, `SELECT a.stopped_by FROM managed_calls c
 JOIN execution_attempts a ON c.target_id=a.session_id AND c.target_attempt=a.attempt_id
 WHERE c.tool='subagent_send' AND a.attempt_id=2`).Scan(&link))
		require.Equal(t, "user", link)
		return
	case "stop-fault":
		// Arrange a failing stop journal after the queue hold would be applied.
		_, err = upload.QueueMessage(ctx, t, client, id, operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "hold",
			Text:        "later",
		})
		require.NoError(t, err)
		inject(
			`CREATE TRIGGER reject_stop BEFORE INSERT ON stop_members BEGIN SELECT RAISE(ABORT,'stop storage denied'); END`,
		)
		review, e := client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
		require.NoError(t, e)
		rejected, e := client.StopWorkWithResponse(ctx, operator.WebStop{
			OperationId: "failed-stop",
			TaskId:      id,
			SessionId:   nil,
			ScopeToken:  review.JSON200.ScopeToken,
		})
		require.NoError(t, e)
		// Assert refusal is not an admission or an interruption.
		require.NotNil(t, rejected.JSON500)
		require.Contains(t, rejected.JSON500.Error, "stop storage denied")
		require.False(t, snapshot().Chat.Controls.Paused)
		require.NoError(t, barrier(uc.TurnAccepted))
		return
	case "stop-retained":
		// Arrange an interrupt failure whose disposition also cannot commit.
		require.NoError(t, barrier(uc.TurnAccepted))
		inject(`CREATE TRIGGER reject_result BEFORE INSERT ON managed_events
 BEGIN SELECT RAISE(ABORT,'result storage denied'); END`)
		review, e := client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
		require.NoError(t, e)
		require.NotNil(t, review.JSON200)
		confirmStop(t, ctx, client, operator.WebStop{
			OperationId: "retained",
			TaskId:      id,
			SessionId:   nil,
			ScopeToken:  review.JSON200.ScopeToken,
		}, true)
		inject(`DROP TRIGGER reject_result`)
		progress, e := client.GetOperationWithResponse(ctx, "retained")
		require.NoError(t, e)
		require.True(t, (*progress.JSON200.Members)[0].Retained)
		review, e = client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
		require.NoError(t, e)
		require.False(t, review.JSON200.Stopping)
		require.True(t, review.JSON200.Available)

		// Act after the failed actor retired, without retrying its interrupt.
		stop()
		daemon, client, stop = start()

		// Assert local recovery reconciles the exclusion, not the failed interrupt.
		progress, e = client.GetOperationWithResponse(ctx, "retained")
		require.NoError(t, e)
		require.Equal(t, "failed", progress.JSON200.Disposition)
		member := (*progress.JSON200.Members)[0]
		require.Contains(t, *member.Error, "interrupt refused")
		require.False(t, member.Retained)
		require.False(t, *snapshot().Chat.Stopping)
		return
	case "stop-tool", "stop-tool-observed", "stop-unproven", "provisional-ok":
		// Arrange the first input with only a provisional target. Prevent the evidence
		// wake from committing acceptance in the crash image, not the child effect.
		if scenario == "stop-tool" {
			inject(`CREATE TEMP TRIGGER defer_ack BEFORE UPDATE OF delivery ON managed_attempts
 WHEN NEW.delivery='acknowledged' BEGIN SELECT RAISE(ABORT,'acceptance interrupted'); END`)
		}
		exerciseManagedCalls(t, ctx, scenario, dir, open, snapshot, barrier)
		before := snapshot()
		proven := scenario == "stop-tool" || scenario == "stop-tool-observed"
		require.Equal(t, proven, len(before.Sessions) == 1)
		if scenario == "stop-tool-observed" {
			require.Equal(t, "acknowledged", *before.Chat.Delivery)
		} else {
			require.Equal(t, "dispatching", *before.Chat.Delivery)
		}
		scope, e := daemon.executor.InspectBranch(ctx, branch.Target{
			Task:    id,
			Session: "",
		})
		require.NoError(t, e)
		_, admitted, e := daemon.executor.Fence(ctx, chat.Intent{
			ID:     "stop",
			Kind:   branch.Stop,
			Target: id,
			Digest: "reviewed",
		}, scope)
		require.NoError(t, e)
		crashDir := t.TempDir()
		saveCrashImage(t, ctx, cfg.StateDir, crashDir)
		stop()
		stop = nil
		cfg.StateDir = crashDir
		// Act by restoring the durable fence before a driver acknowledgment.
		daemon, client, stop = start()
		awaitStop(t, ctx, client, "stop", len(admitted.Members), false)
		// Assert the send receipt and continuation agree without a second submission.
		receipt, e := client.GetOperationWithResponse(ctx, "send")
		require.NoError(t, e)
		require.NotNil(t, receipt.JSON200)
		require.Equal(t, "stopped", receipt.JSON200.Disposition)
		current := snapshot().Chat
		require.Equal(t, new(operator.WebSessionOutcomeStopped), current.Outcome)
		require.Equal(t, receipt.JSON200.Delivery, current.Delivery)
		require.True(t, current.CanOpen)
		if !proven {
			require.Equal(t, "uncertain", *current.Delivery)
			require.True(t, current.CanSend)
			resumed, reopenErr := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "resume"})
			require.NoError(t, reopenErr)
			require.NotNil(t, resumed.JSON202)
			if scenario == "stop-unproven" {
				var probe fixtureOpen
				select {
				case probe = <-opened:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				require.Equal(t, id, probe.request.Request.ID)
				require.Equal(t, "native", probe.request.Request.BackendID)
				require.NotEmpty(t, probe.request.Proof)
				fresh := connect()
				require.Empty(t, fresh.request.Request.BackendID)
				require.NotEqual(t, probe.request.Proof, fresh.request.Proof)
			} else {
				probe := connect()
				require.Equal(t, "native", probe.request.Request.BackendID)
			}
			watch(0, "ready")
			return
		}
		require.Equal(t, "acknowledged", *current.Delivery)
		resumed, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "resume"})
		require.NoError(t, e)
		require.NotNil(t, resumed.JSON202)
		require.Equal(t, "native", connect().request.Request.BackendID)
		watch(0, "ready")
		return
	case "stop-restart":
		// Arrange a crash after durable exclusion, before Fleet starts any cancellation.
		require.NoError(t, barrier(uc.TurnAccepted))
		checkStopFence(t, ctx, daemon, id, dir, open, snapshot)
		crashDir := t.TempDir()
		saveCrashImage(t, ctx, cfg.StateDir, crashDir)
		stop()
		cfg.StateDir = crashDir
		daemon, client, stop = start()
		// Assert restart finishes admission without repeating either submission.
		awaitStop(t, ctx, client, "root-stop", 2, false)
		awaitStop(t, ctx, client, "child-stop", 1, false)
		require.Equal(t, "user", *snapshot().Chat.StoppedBy)
		require.Equal(t, "user", *snapshot().Sessions[0].StoppedBy)
		return
	case "archive-stopped",
		"archive-drain",
		"archive-idle",
		"archive-idle-close-error",
		"archive-interrupt-error",
		"archive-restart":
		require.NoError(t, barrier(uc.TurnAccepted))
		if scenario == "archive-idle" || scenario == "archive-idle-close-error" {
			// Arrange a completed turn whose open provider handle is still available.
			submittedDone <- nil
			require.NoError(t, uc.NewSettlementEvent(open.request.Request.Epoch, execution.Settlement{}).
				ForAttempt(input.AttemptID).Publish(ctx, open.events))
			watch(0, "ready")
		}
		if scenario == "archive-restart" {
			// Arrange a crash between admission and drain, leaving the durable stop fence intact.
			admitCrashArchive(t, ctx, daemon, id)
			crashDir := t.TempDir()
			saveCrashImage(t, ctx, cfg.StateDir, crashDir)
			stop()
			cfg.StateDir = crashDir
			daemon, client, stop = start()
			require.Equal(t, new(operator.WebSessionOutcomeStopped), snapshot().Chat.Outcome)
			require.False(t, snapshot().Task.Archived)
		}
		switch scenario {
		case "archive-idle-close-error":
			checkArchiveCloseError(t, ctx, client, id, snapshot)
			return
		case "archive-interrupt-error":
			checkArchiveInterruptError(t, ctx, client, id, snapshot)
			return
		}
		checkArchive(t, ctx, client, id, scenario, snapshot)
		return
	case "stop", "branch", "drain", "stop-error", "idle-branch":
		require.NoError(t, barrier(uc.TurnAccepted))
		checkStop(t, ctx, client, id, dir, scenario, open, snapshot)
		if scenario == "drain" {
			reopened, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "resume"})
			require.NoError(t, e)
			require.NotNil(t, reopened.JSON202)
			assertIdleReopen()
			connect()
			watch(0, "ready")
		}
		return
	}
	if scenario == "auto-resume" {
		// Arrange a completed turn and restart with its durable native identity.
		finish := func() {
			require.NoError(t, barrier(uc.TurnAccepted))
			submittedDone <- nil
			require.NoError(
				t,
				uc.NewSettlementEvent(open.request.Request.Epoch, execution.Settlement{}).
					ForAttempt(input.AttemptID).
					Publish(ctx, open.events),
			)
			watch(0, "ready")
			require.Equal(t, new("acknowledged"), snapshot().Chat.Delivery)
		}
		restart := func() {
			stop()
			stop = nil
			daemon, client, stop = start()
		}
		publishModel(t, ctx, open, 2, "vision", -1)
		finish()
		// Act through the generated suggestion endpoint after settlement.
		poll, pollErr := client.RequestPromptSuggestionWithResponse(ctx, id)
		// Assert the disabled default stops polling without loading a turn.
		require.NoError(t, pollErr)
		require.NotNil(t, poll.JSON200)
		require.True(t, poll.JSON200.Pending)
		require.Eventually(t, func() bool {
			response, err := client.RequestPromptSuggestionWithResponse(ctx, id)
			return err == nil && response.JSON200 != nil && !response.JSON200.Pending &&
				response.JSON200.TurnId == "" &&
				response.JSON200.Suggestion == ""
		}, time.Second, time.Millisecond)
		known := snapshot().Chat.Controls
		restart()
		released := snapshot().Chat
		require.Equal(t, "released", released.Status)
		require.True(t, released.CanOpen)
		require.True(t, released.CanSend)
		require.True(t, released.Controls.CanSelectWorkflow)
		require.Equal(t, known, released.Controls)
		fresh, e := client.GetLaunchOptionsWithResponse(ctx)
		require.NoError(t, e)
		require.NotNil(t, fresh.JSON200)
		checkReleasedControls(t, ctx, client, id, released.Epoch, fresh.JSON200.Revision, snapshot().Workflows[0])
		require.Len(t, snapshot().Workflows, 2)
		require.True(t, snapshot().Chat.Controls.Pending)

		// Act without a separate Open and replay before native readiness.
		desired := snapshot().Chat.Controls.Desired
		message.OperationId, message.Text = "continue", "follow up"
		next, e := upload.SendMessage(ctx, t, client, id, message)
		require.NoError(t, e)
		require.NotNil(t, next.JSON202, string(next.Body))
		require.Greater(t, next.JSON202.Epoch, released.Epoch)
		require.Equal(t, new(int64(2)), next.JSON202.AttemptId)
		replay, e := upload.SendMessage(ctx, t, client, id, message)
		require.NoError(t, e)
		require.Equal(t, next.JSON202, replay.JSON202)

		// Assert the new epoch exposes only provisional controls before discovery.
		assertStartingControls(t, snapshot().Chat, true)
		require.NotNil(t, desired)
		require.Equal(t, desired, snapshot().Chat.Controls.Desired)

		// Assert a single resumed handle dispatches and settles the new attempt.
		open = connect()
		require.Equal(t, "native", open.request.Request.BackendID)
		require.EqualValues(t, next.JSON202.Epoch, open.request.Request.Epoch)
		input = receiveSubmission()
		require.Equal(t, message.Text, input.Text)
		require.EqualValues(t, 2, input.AttemptID)
		require.NoError(t, barrier(uc.GuidedInputSent))
		finish()
		require.Equal(t, new(operator.WebSessionOutcomeCompleted), snapshot().Chat.Outcome)
		require.EqualValues(t, 1, snapshot().Chat.Controls.CapabilityRevision)
		require.False(t, snapshot().Chat.Controls.Pending)

		// Act after a second release with a peer that fails the next open.
		restart()
		message.OperationId = "failed-resume"
		failed, e := upload.SendMessage(ctx, t, client, id, message)
		require.NoError(t, e)
		require.NotNil(t, failed.JSON202)
		watch(0, "failed")
		// Assert retry requires an explicit open, not another Send.
		current := snapshot().Chat
		require.True(t, current.CanOpen)
		require.False(t, current.CanSend)
		require.Equal(t, new("refused"), current.Delivery)
		require.Equal(t, new(operator.WebSessionOutcomeFailed), current.Outcome)
		message.OperationId = "failed-send"
		denied, e := upload.SendMessage(ctx, t, client, id, message)
		require.NoError(t, e)
		require.NotNil(t, denied.JSON409)
		return
	}
	if scenario == "effect-first" || scenario == "wake-first" {
		// Arrange a completed child and a new parent turn without any native evidence.
		exerciseManagedCalls(t, ctx, "tool", dir, open, snapshot, barrier)
		submittedDone <- nil
		require.NoError(t, uc.NewSettlementEvent(1, execution.Settlement{}).ForAttempt(1).Publish(ctx, open.events))
		watch(0, "ready")
		message.OperationId, message.Text = "second", "continue"
		next, e := upload.SendMessage(ctx, t, client, id, message)
		require.NoError(t, e)
		require.NotNil(t, next.JSON202)
		select {
		case input = <-submitted:
			require.EqualValues(t, 2, input.AttemptID)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		require.NoError(t, barrier(uc.GuidedInputSent))
		queued, e := upload.QueueMessage(ctx, t, client, id, operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "later",
			Text:        "held",
		})
		require.NoError(t, e)
		require.NotNil(t, queued.JSON202)
		commitPendingSend(t, ctx, daemon, snapshot(), scenario == "wake-first")

		// Act while the send has committed but has not returned to MCP.
		submittedDone <- nil
		failed := uc.NewSettlementEvent(1, execution.Settlement{
			Failure:      errors.New("resumable failure"),
			Response:     "",
			Stopped:      false,
			NonResumable: false,
		}).ForAttempt(2)
		failed.Ack = make(chan error, 1)
		require.NoError(t, failed.Publish(ctx, open.events))
		// Assert the same accepted failure, usable handle and paused queue in both orders.
		current := snapshot()
		require.Equal(t, "ready", current.Chat.Status)
		require.True(t, current.Chat.CanSend)
		require.Equal(t, new(operator.WebSessionOutcomeFailed), current.Chat.Outcome)
		require.Equal(t, new("acknowledged"), current.Chat.Delivery)
		require.True(t, current.Chat.Controls.Paused)
		require.Len(t, current.Chat.Controls.Queue, 1)
		require.Len(t, current.Sessions, 1)
		checkInstructionHistory(t, ctx, daemon.Addr(), current)
		return
	}
	if scenario == "fifo" || scenario == "pause" {
		checkQueue(t, ctx, client, id, open, submitted, submittedDone, snapshot, scenario)
		return
	}
	if scenario == "replacement" {
		checkReplacement(t, ctx, open, snapshot, func() string {
			// Act from Workbench only once the assistant has finished.
			submittedDone <- nil
			require.NoError(t, uc.NewSettlementEvent(open.request.Request.Epoch, execution.Settlement{
				Response:     "done",
				Failure:      nil,
				Stopped:      false,
				NonResumable: false,
			}).ForAttempt(input.AttemptID).Publish(ctx, open.events))
			watch(0, "ready")
			return checkSelection(t, ctx, client, id, snapshot, options.JSON200.Revision, inject)
		})
		return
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
		require.ErrorIs(t, barrier(uc.RetryInput), uc.ErrStaleHandle)
		require.NoError(t, barrier(uc.RefreshEvidence))
		require.Empty(t, snapshot().Sessions)
	}
	exerciseManagedCalls(t, ctx, scenario, dir, open, snapshot, barrier)
	const delayed = "delayed-send"
	if scenario == "tool" {
		// Assert the omitted waits through the SDK recorded the smaller host default.
		var attempts, bounded int
		const timeouts = `SELECT count(*), count(CASE WHEN timeout_ns=? THEN 1 END) FROM managed_calls WHERE tool=?`
		require.NoError(t, daemon.db.Reader.QueryRowContext(ctx, timeouts, 150*time.Second, delegation.Wait).
			Scan(&attempts, &bounded))
		require.Equal(t, 2, attempts)
		require.Equal(t, attempts, bounded)
		checkManagedActions(t, ctx, daemon.db, id, delayed, snapshot().Chat.Epoch)
		require.True(t, snapshot().Task.Waiting)
	}
	if scenario == "restart" {
		pending, e := upload.QueueMessage(ctx, t, client, id, operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "hold",
			Text:        "held",
		})
		require.NoError(t, e)
		require.NotNil(t, pending.JSON202)
	}
	if scenario == "non-resumable" {
		// Arrange a known prior-epoch catalog before the live handle fails.
		publishModel(t, ctx, open, 1, "vision", 1)
		require.NoError(t, barrier(uc.TurnAccepted))
		submittedDone <- nil
		require.NoError(t, uc.NewSettlementEvent(1, execution.Settlement{
			Response:     "",
			Failure:      errors.New("poisoned turn"),
			Stopped:      false,
			NonResumable: true,
		}).ForAttempt(1).Publish(ctx, open.events))
		watch(0, "failed")
		failed := snapshot().Chat
		require.True(t, failed.CanOpen)
		require.Equal(t, new("poisoned turn"), failed.Error)
		require.EqualValues(t, 1, failed.Controls.CapabilityRevision)
		// Act by explicitly reopening the failed chat.
		resumed, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "resume"})
		require.NoError(t, e)
		require.NotNil(t, resumed.JSON202)
		// Assert the failed epoch is no longer projected before readiness.
		assertStartingControls(t, snapshot().Chat, false)
		require.Equal(t, "native", connect().request.Request.BackendID)
		watch(0, "ready")
		return
	}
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
			checkInstructionHistory(t, ctx, daemon.Addr(), snapshot())
			return
		}
	} else if scenario == "output" {
		// Arrange a writer that rejects unnecessary controls changes during output.
		inject(`CREATE TRIGGER reject_controls BEFORE UPDATE OF controls ON managed_chats
 BEGIN SELECT RAISE(ABORT,'unchanged controls'); END`)
		// Act with adjacent deltas, including stale data that must not join this reply.
		stale := replyDelta("old handle")
		stale.HandleEpoch++
		for _, event := range []uc.DriverEvent{
			replyDelta("pa"), replyDelta("wrong attempt").ForAttempt(42), replyDelta("r"), stale, replyDelta("tial"),
		} {
			require.NoError(t, event.Publish(ctx, open.events))
		}
		require.NoError(t, barrier(uc.TurnAccepted))
		// Assert only eligible output is durable at the barrier.
		assertPartialReply(t, snapshot())
		inject(`DROP TRIGGER reject_controls`)
		// Act with a failed native tool whose name resembles a verified delegation action.
		native := execution.Progress{
			NestedTools: nil,
			Background:  false,
			ToolServer:  "foreign",
			ToolOutput:  "validation detail\n ",
			Kind:        execution.ToolResult,
			Text:        `{"error":"validation detail"}`,
			Tool:        delegation.Wait,
			ToolID:      "native-only",
			Subject:     "other tool",
			Args:        map[string]any{"key": "value"},
			Failed:      true,
		}
		require.NoError(t, uc.NewOutputEvent(1, native).ForAttempt(1).Publish(ctx, open.events))
		require.NoError(t, barrier(uc.TurnAccepted))
		assertNativeTool(t, ctx, daemon.db, id, native)
		assertPublicTool(t, snapshot(), native)
		submittedDone <- nil
		settled := uc.NewSettlementEvent(1, execution.Settlement{
			Response:     "[full](subfleet.yaml) [report](report.md)",
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
		}).ForAttempt(1)
		settled.ItemID = "reply"
		require.NoError(t, settled.Publish(ctx, open.events))
		watch(0, "ready")
	} else if scenario == "refusal" {
		submittedDone <- uc.RefusalError{Cause: errors.New("denied")}
		watch(0, "ready")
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
	require.Equal(t, view.Chat.Delivery, receipt.JSON200.Delivery)
	if scenario == "output" {
		require.Equal(t, "completed", receipt.JSON200.Disposition)
	} else {
		require.Equal(t, "failed", receipt.JSON200.Disposition)
		require.NotNil(t, receipt.JSON200.Error)
	}
	switch scenario {
	case "discovery", "lost", "prepare", "invalid", "rollback", "selection", "commands":
		require.Equal(t, "uncertain", *view.Chat.Delivery)
	case "refusal":
		require.Equal(t, "refused", *view.Chat.Delivery)
		require.Equal(t, new(input.Text), receipt.JSON200.Text)
	default:
		require.Equal(t, "acknowledged", *view.Chat.Delivery)
		require.Equal(t, "Hello", view.Task.Title)
		checkInstructionHistory(t, ctx, daemon.Addr(), view)
	}
	if scenario == "tool" || scenario == "restart" {
		require.Len(t, view.Sessions, 1)
		require.Equal(t, "failed", string(*view.Chat.Outcome))
		var instruction, call int64
		for _, ev := range view.Timeline {
			if ev.Kind == "ordinary_posted" {
				require.Zero(t, instruction)
				instruction = ev.Cursor
				require.Equal(t, input.Text, ev.Outgoing.Text)
			}
			if ev.Chat != nil && ev.Chat.TargetId != nil {
				call = ev.Cursor
				require.NotEmpty(t, *ev.Chat.CallId)
				require.Equal(t, view.Sessions[0].Id, *ev.Chat.TargetId)
			}
		}
		require.Positive(t, instruction)
		require.Greater(t, call, instruction)
	}
	if scenario == "tool" {
		// Act after the parent retired but before the child admitted the queued send.
		child := view.Sessions[0]
		err = daemon.executor.Send(ctx, mcpuc.SessionCall{
			Owner: id,
			ID:    mo.Some(delayed),
		}, child.LocalId, "stale")
		// Assert only the stale command failed. No fault, lost result or detached child.
		require.ErrorIs(t, err, mcpuc.ErrStaleCall)
		require.Equal(t, view.Sessions, snapshot().Sessions)
		checkReview(t, ctx, client, id, child.Id, dir, cfgPath)
		require.NoError(t, daemon.executor.Send(ctx, mcpuc.SessionCall{
			Owner: id,
			ID:    mo.None[string](),
		}, child.LocalId, "next"))
	}
	if scenario == "output" {
		verifyTaskStream(t, ctx, daemon, client, id, view)
		require.True(t, view.Chat.CanSend)
	}
	if scenario == "restart" {
		// Act by reopening the recovered chat without submitting input.
		resumed, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "resume"})
		require.NoError(t, e)
		require.NotNil(t, resumed.JSON202)
		assertIdleReopen()
		// Assert the idle composer does not offer Queue before an attempt is pending.
		assertStartingControls(t, snapshot().Chat, false)
		next := connect()
		require.Equal(t, "native", next.request.Request.BackendID)
		require.NotEqual(t, open.request.Proof, next.request.Proof)
		watch(0, "ready")
		held := snapshot()
		require.Len(t, held.Workflows, 1)
		require.True(t, held.Chat.Controls.Paused)
		require.Len(t, held.Chat.Controls.Queue, 1)
		last := held.Chat.Controls.Queue[0]
		removed, e := client.WithdrawMessageWithResponse(ctx, id, last.Id, &operator.WithdrawMessageParams{
			OperationId: "last",
			Revision:    last.Revision,
		})
		require.NoError(t, e)
		require.NotNil(t, removed.JSON202)
		require.False(t, snapshot().Chat.Controls.Paused)
	}
}
