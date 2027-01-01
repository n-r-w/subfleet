//go:build integration

package tests

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/n-r-w/itestkit/v2/httpkit"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Terminal protocol and fixture endpoints used by the public daemon scenarios.
const (
	terminalTaskID          = "terminal-chat"
	terminalSocketPath      = "/api/v1/web/terminals/%s/ws"
	terminalDeleteChat      = `{"method":"DELETE","path":"/api/v1/web/tasks/terminal-chat"}`
	terminalDedicatedConfig = "  web: {host: 127.0.0.1, port: 0}\n"
	terminalDaemonYAML      = "server:\n  port: 0\n  state_dir: %q\n%s"
	terminalForeignSite     = "http://evil.example"
)

// TestWebTerminalLifecycle covers an interactive shell from creation to explicit tab removal.
func TestWebTerminalLifecycle(t *testing.T) {
	t.Parallel()

	// Arrange a seeded chat in a real linked Git checkout.
	root, cwd := t.TempDir(), filepath.Join(t.TempDir(), "checkout")
	require.NoError(t, harness.InitCheckout(t.Context(), root, ""))
	require.NoError(t, harness.AddWorktree(t.Context(), root, cwd))
	cwd, err := filepath.EvalSymlinks(cwd)
	require.NoError(t, err)
	h := startTerminalDaemon(t, cwd, "")
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	client := terminalClient(t, h.daemon.Endpoint())

	// Act and assert the fresh scope has no terminals and can start a shell.
	empty := listTerminalTabs(t, ctx, client)
	require.Empty(t, empty.Sessions)
	require.Nil(t, empty.LaunchError)
	tab := createTerminalTab(t, ctx, client)
	socketURL := terminalWebSocketURL(h.daemon.Endpoint(), tab.Id)
	first := dialTerminal(t, ctx, socketURL)

	// Act by running commands whose distinctive output cannot match the input echo.
	const ioCommand = "pwd; echo from-shell > terminal-change.txt; echo workbench-\"echo\"\n"
	const echoLine = "workbench-echo\r\n"
	writeTerminalInput(t, ctx, first, ioCommand)

	// Assert an empty replay ends before the live shell outputs its working directory.
	requireTerminalReplayEnd(t, ctx, first)
	output := readTerminalOutput(t, ctx, first, echoLine)
	require.Contains(t, output, cwd+"\r\n")

	// Act by refreshing Changes while the shell is still attached.
	changes, err := client.GetChangesWithResponse(ctx, terminalTaskID, nil)
	require.NoError(t, err)

	// Assert the shell write belongs to this linked checkout, not the primary one.
	require.NotNil(t, changes.JSON200, string(changes.Body))
	require.Equal(t, cwd, changes.JSON200.Root)
	require.Len(t, changes.JSON200.Files, 1)
	require.Equal(t, "terminal-change.txt", changes.JSON200.Files[0].Path)
	require.NoFileExists(t, filepath.Join(root, "terminal-change.txt"))

	// Act by resizing over the WebSocket and asking the shell for its current dimensions.
	const resizeFrame = `{"type":"resize","cols":121,"rows":53}`
	const sizeCommand = "stty size; echo resized-\"end\"\n"
	require.NoError(t, first.Write(ctx, websocket.MessageText, []byte(resizeFrame)))
	writeTerminalInput(t, ctx, first, sizeCommand)

	// Assert stty reads the new rows and columns from the PTY.
	const sizeLine = "53 121\r\n"
	require.Contains(t, readTerminalOutput(t, ctx, first, "resized-end\r\n"), sizeLine)

	// Act by disconnecting before opening a fresh WebSocket, then send another command.
	require.NoError(t, first.Close(websocket.StatusNormalClosure, ""))
	second := dialTerminal(t, ctx, socketURL)
	const exitCommand = "printf 'final-%s\\n' output; exit 7\n"
	const finalLine = "final-output\r\n"
	writeTerminalInput(t, ctx, second, exitCommand)

	// Assert replay arrives before new output, which in turn arrives before the exit frame.
	replay := readTerminalOutput(t, ctx, second, "resized-end\r\n")
	require.Contains(t, replay, echoLine)
	require.Contains(t, replay, sizeLine)
	requireTerminalReplayEnd(t, ctx, second)
	output = readTerminalOutput(t, ctx, second, finalLine)
	require.NotContains(t, output, echoLine)
	require.JSONEq(t, `{"type":"exit","exit_code":7}`, readTerminalControl(t, ctx, second))
	retained := listTerminalTabs(t, ctx, client)
	require.Len(t, retained.Sessions, 1)
	require.Equal(t, tab.Id, retained.Sessions[0].Id)
	require.Equal(t, operator.WebTerminalStatusExited, retained.Sessions[0].Status)
	require.Equal(t, new(int32(7)), retained.Sessions[0].ExitCode)

	// Act and assert explicit close discards the retained tab.
	closed, err := client.CloseWebTerminalWithResponse(ctx, tab.Id)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, closed.StatusCode(), string(closed.Body))
	require.Empty(t, listTerminalTabs(t, ctx, client).Sessions)
}

// TestWebTerminalChatDeletion verifies permanent chat deletion reaps the shell and removes the terminal ID.
func TestWebTerminalChatDeletion(t *testing.T) {
	t.Parallel()

	// Arrange an active shell in an unregistered directory. Seed after startup so project backfill does not claim it.
	h := startTerminalDaemon(t, "", "")
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	seedTerminalChat(t, ctx, h, terminalTaskID, t.TempDir())
	client := terminalClient(t, h.daemon.Endpoint())
	tab := createTerminalTab(t, ctx, client)
	conn := dialTerminal(t, ctx, terminalWebSocketURL(h.daemon.Endpoint(), tab.Id))
	pid := readTerminalPID(t, ctx, conn)
	require.NoError(t, unix.Kill(pid, 0), "shell must be alive before deletion")

	// Act by permanently deleting the chat through Workbench's public HTTP API.
	call := httpkit.NewCallHandler[*runtimeCase](operatorHTTPOptions()...)
	request, err := call.DecodeRequest([]byte(terminalDeleteChat))
	require.NoError(t, err)
	result, err := call.Invoke(ctx, h, request)
	require.NoError(t, err)
	response, ok := result.(*httpkit.Response)
	require.True(t, ok)
	require.Equal(t, http.StatusOK, response.Status, "%+v", response.Body)

	// Assert the deletion has committed and also removed the owned shell and tab.
	require.ErrorIs(t, unix.Kill(pid, 0), unix.ESRCH)
	missing, err := client.CloseWebTerminalWithResponse(ctx, tab.Id)
	require.NoError(t, err)
	require.NotNil(t, missing.JSON404, string(missing.Body))
	require.Equal(t, operator.WebTerminalErrorCodeUnknownTerminal, missing.JSON404.Code)
	db, release, err := h.daemon.AcquireSQLDB(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, release()) }()
	var exists bool
	const chatExists = "SELECT EXISTS(SELECT 1 FROM orchestrators WHERE id = ?)"
	require.NoError(t, db.QueryRowContext(ctx, chatExists, terminalTaskID).Scan(&exists))
	require.False(t, exists, "deleted chat must be absent from committed state")
}

// TestWebTerminalProjectSharing keeps the shell across chat deletion and reaps it on zero-chat project deletion.
func TestWebTerminalProjectSharing(t *testing.T) {
	t.Parallel()
	// Arrange a plain registered folder with no chats and open its project shell.
	h := startTerminalDaemon(t, "", "")
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	base := h.daemon.Endpoint()
	client := terminalClient(t, base)
	project := registerTerminalProject(t, ctx, client, t.TempDir())
	tab := createProjectTerminal(t, ctx, client, project.Key, nil)
	require.Equal(t, project.RootPath, tab.Cwd)
	conn := dialTerminal(t, ctx, terminalWebSocketURL(base, tab.Id))
	pid := readTerminalPID(t, ctx, conn)
	const run = "echo shared-\"shell\"\n"
	const marker = "shared-shell\r\n"
	writeTerminalInput(t, ctx, conn, run)
	readTerminalOutput(t, ctx, conn, marker)
	const other = "other-terminal-chat"
	seedTerminalChat(t, ctx, h, terminalTaskID, project.RootPath)
	seedTerminalChat(t, ctx, h, other, project.RootPath)

	// Act by finding the same tab from both chats and reattaching through its listed ID.
	for _, task := range []string{terminalTaskID, other} {
		listed, err := client.ListWebTerminalsWithResponse(ctx, task, nil)
		require.NoError(t, err)
		require.NotNil(t, listed.JSON200, string(listed.Body))
		require.Equal(t, []operator.WebTerminalSession{*tab}, listed.JSON200.Sessions)
	}
	replay := dialTerminal(t, ctx, terminalWebSocketURL(base, tab.Id))
	readTerminalOutput(t, ctx, replay, marker)
	requireTerminalReplayEnd(t, ctx, replay)

	// Act and assert deleting either chat preserves the shell while the project still owns its directory.
	for _, task := range []string{terminalTaskID, other} {
		deleted, err := client.DeleteTaskWithResponse(ctx, task, nil)
		require.NoError(t, err)
		require.NotNil(t, deleted.JSON200, string(deleted.Body))
		require.Equal(t, []string{task}, deleted.JSON200.DeletedIds)
	}
	require.Equal(
		t,
		[]operator.WebTerminalSession{*tab},
		listProjectTerminals(t, ctx, client, project.Key, nil).Sessions,
	)
	writeTerminalInput(t, ctx, replay, run)
	readTerminalOutput(t, ctx, replay, marker)

	// Act by deleting the registered project with no tasks left.
	deleted, err := client.DeleteProjectWithResponse(ctx, project.Key, &operator.DeleteProjectParams{
		RequireEmpty: new(true),
		Scope:        new(operator.All),
		StopActive:   nil,
	})

	// Assert the durable project is gone and the original PTY was reaped.
	require.NoError(t, err)
	require.NotNil(t, deleted.JSON200, string(deleted.Body))
	require.Empty(t, deleted.JSON200.DeletedIds)
	require.Equal(t, new(true), deleted.JSON200.ProjectDeleted)
	require.ErrorIs(t, unix.Kill(pid, 0), unix.ESRCH)
	missing, err := client.ListWebProjectTerminalsWithResponse(ctx, project.Key, nil)
	require.NoError(t, err)
	require.NotNil(t, missing.JSON404, string(missing.Body))
	require.Equal(t, operator.WebTerminalErrorCodeUnknownProject, missing.JSON404.Code)
}

// TestWebTerminalManagedWorktree drains root and descendant shells while leaving a sibling running.
func TestWebTerminalManagedWorktree(t *testing.T) {
	t.Parallel()
	// Arrange a real managed checkout, a chat in its subdirectory, and a chat in a sibling path.
	h := startTerminalDaemon(t, "", "")
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	base := h.daemon.Endpoint()
	client := terminalClient(t, base)
	project := registerTerminalGitProject(t, ctx, client)
	worktree := provisionTerminalWorktree(t, ctx, client, base, project.Key)
	sub, sibling := filepath.Join(worktree.Path, "sub"), worktree.Path+"-2"
	require.NoError(t, os.Mkdir(sub, 0o700))
	require.NoError(t, os.Mkdir(sibling, 0o700))
	seedTerminalChat(t, ctx, h, terminalTaskID, sub)
	const siblingTask = "terminal-sibling-chat"
	seedTerminalChat(t, ctx, h, siblingTask, sibling)
	rootTab := createProjectTerminal(t, ctx, client, project.Key, worktree.Id)
	childTab := createTerminalTab(t, ctx, client)
	other, err := client.CreateWebTerminalWithResponse(ctx, siblingTask, operator.WebTerminalCreateRequest{})
	require.NoError(t, err)
	require.NotNil(t, other.JSON201, string(other.Body))
	rootPID := terminalPIDForTab(t, ctx, base, rootTab.Id)
	childPID := terminalPIDForTab(t, ctx, base, childTab.Id)
	otherPID := terminalPIDForTab(t, ctx, base, other.JSON201.Id)
	require.Equal(t, worktree.Path, rootTab.Cwd)
	require.Equal(t, sub, childTab.Cwd)
	require.Equal(
		t,
		[]operator.WebTerminalSession{*rootTab},
		listProjectTerminals(t, ctx, client, project.Key, worktree.Id).Sessions,
	)
	require.Empty(t, listProjectTerminals(t, ctx, client, project.Key, nil).Sessions)

	// Act by removing the managed checkout from disk.
	removed, err := client.RemoveManagedWorktreeWithResponse(ctx, project.Key, *worktree.Id, nil)

	// Assert the checkout and both owned shells are gone, but the sibling still accepts connections.
	require.NoError(t, err)
	require.NotNil(t, removed.JSON200, string(removed.Body))
	require.NoDirExists(t, worktree.Path)
	require.ErrorIs(t, unix.Kill(rootPID, 0), unix.ESRCH)
	require.ErrorIs(t, unix.Kill(childPID, 0), unix.ESRCH)
	require.NoError(t, unix.Kill(otherPID, 0))
	require.Equal(t, otherPID, terminalPIDForTab(t, ctx, base, other.JSON201.Id))
	missing, err := client.ListWebProjectTerminalsWithResponse(
		ctx,
		project.Key,
		&operator.ListWebProjectTerminalsParams{
			WorktreePath: nil,
			WorktreeId:   worktree.Id,
		},
	)
	require.NoError(t, err)
	require.NotNil(t, missing.JSON404, string(missing.Body))
	require.Equal(t, operator.WebTerminalErrorCodeUnknownWorktree, missing.JSON404.Code)
}

// TestWebTerminalLiveCheckout scopes a shell to a live checkout without importing it.
func TestWebTerminalLiveCheckout(t *testing.T) {
	t.Parallel()
	// Arrange a linked checkout outside the registry.
	h := startTerminalDaemon(t, "", "")
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	client := terminalClient(t, h.daemon.Endpoint())
	project := registerTerminalGitProject(t, ctx, client)
	path := filepath.Join(t.TempDir(), "topic")
	_, err := harness.GitOutput(ctx, project.RootPath, "worktree", "add", "-qb", "topic", path)
	require.NoError(t, err)

	// Act through the same path for launch and discovery.
	created, err := client.CreateWebProjectTerminalWithResponse(
		ctx,
		project.Key,
		operator.WebProjectTerminalCreateRequest{
			WorktreePath: &path,
			WorktreeId:   nil,
			Cols:         nil,
			Rows:         nil,
		},
	)
	require.NoError(t, err)
	require.NotNil(t, created.JSON201, string(created.Body))
	params := &operator.ListWebProjectTerminalsParams{
		WorktreePath: &path,
		WorktreeId:   nil,
	}
	listed, err := client.ListWebProjectTerminalsWithResponse(ctx, project.Key, params)
	require.NoError(t, err)

	// Assert isolation from main and close the selected shell.
	require.Equal(t, path, created.JSON201.Cwd)
	require.NotNil(t, listed.JSON200, string(listed.Body))
	require.Equal(t, []operator.WebTerminalSession{*created.JSON201}, listed.JSON200.Sessions)
	require.Empty(t, listProjectTerminals(t, ctx, client, project.Key, nil).Sessions)
	closed, err := client.CloseWebTerminalWithResponse(ctx, created.JSON201.Id)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, closed.StatusCode(), string(closed.Body))
	listed, err = client.ListWebProjectTerminalsWithResponse(ctx, project.Key, params)
	require.NoError(t, err)
	require.NotNil(t, listed.JSON200, string(listed.Body))
	require.Empty(t, listed.JSON200.Sessions)
}

// TestWebTerminalForgetExternal reaps the forgotten root but leaves the descendant and disk alone.
func TestWebTerminalForgetExternal(t *testing.T) {
	t.Parallel()
	// Arrange an external checkout and a chat in its descendant, each with a separate shell.
	h := startTerminalDaemon(t, "", "")
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	base := h.daemon.Endpoint()
	client := terminalClient(t, base)
	project := registerTerminalGitProject(t, ctx, client)
	external := filepath.Join(t.TempDir(), "external")
	_, err := harness.GitOutput(ctx, project.RootPath, "worktree", "add", "-qb", "external", external)
	require.NoError(t, err)
	imported, err := client.ImportExternalWorktreeWithResponse(
		ctx,
		project.Key,
		operator.WebProjectPath{Path: external},
	)
	require.NoError(t, err)
	require.NotNil(t, imported.JSON201, string(imported.Body))
	worktreeID := imported.JSON201.Id
	require.NotNil(t, worktreeID)
	child := filepath.Join(imported.JSON201.Path, "child")
	require.NoError(t, os.Mkdir(child, 0o700))
	seedTerminalChat(t, ctx, h, terminalTaskID, child)
	rootTab := createProjectTerminal(t, ctx, client, project.Key, worktreeID)
	childTab := createTerminalTab(t, ctx, client)
	rootPID := terminalPIDForTab(t, ctx, base, rootTab.Id)
	childPID := terminalPIDForTab(t, ctx, base, childTab.Id)

	// Act and assert the same checkout ID is rejected under another project without falling back to its root.
	other := registerTerminalProject(t, ctx, client, t.TempDir())
	foreign, err := client.ListWebProjectTerminalsWithResponse(ctx, other.Key, &operator.ListWebProjectTerminalsParams{
		WorktreePath: nil,
		WorktreeId:   worktreeID,
	})
	require.NoError(t, err)
	require.NotNil(t, foreign.JSON404, string(foreign.Body))
	require.Equal(t, operator.WebTerminalErrorCodeUnknownWorktree, foreign.JSON404.Code)

	// Act and assert a disappeared checkout still lists its tabs but cannot create a new shell.
	moved := external + "-moved"
	require.NoError(t, os.Rename(external, moved))
	list := listProjectTerminals(t, ctx, client, project.Key, worktreeID)
	require.Equal(t, []operator.WebTerminalSession{*rootTab}, list.Sessions)
	require.NotNil(t, list.LaunchError)
	require.Equal(t, operator.WebTerminalErrorCodeMissingDirectory, list.LaunchError.Code)
	unavailable, err := client.CreateWebProjectTerminalWithResponse(
		ctx,
		project.Key,
		operator.WebProjectTerminalCreateRequest{
			WorktreePath: nil,
			WorktreeId:   worktreeID,
			Cols:         nil,
			Rows:         nil,
		},
	)
	require.NoError(t, err)
	require.NotNil(t, unavailable.JSON422, string(unavailable.Body))
	require.Equal(t, operator.WebTerminalErrorCodeMissingDirectory, unavailable.JSON422.Code)
	require.NoError(t, os.Rename(moved, external))

	// Act by forgetting the external checkout registration.
	forgotten, err := client.ForgetExternalWorktreeWithResponse(ctx, project.Key, *worktreeID)

	// Assert the registry no longer admits that ID, the root shell is gone, and the child still works.
	require.NoError(t, err)
	require.NotNil(t, forgotten.JSON200, string(forgotten.Body))
	require.FileExists(t, filepath.Join(external, ".git"))
	require.ErrorIs(t, unix.Kill(rootPID, 0), unix.ESRCH)
	require.Equal(t, childPID, terminalPIDForTab(t, ctx, base, childTab.Id))
	missing, err := client.CreateWebProjectTerminalWithResponse(
		ctx,
		project.Key,
		operator.WebProjectTerminalCreateRequest{
			WorktreePath: nil,
			WorktreeId:   worktreeID,
			Cols:         nil,
			Rows:         nil,
		},
	)
	require.NoError(t, err)
	require.NotNil(t, missing.JSON404, string(missing.Body))
	require.Equal(t, operator.WebTerminalErrorCodeUnknownWorktree, missing.JSON404.Code)
}

// TestWebTerminalDedicatedListenerOrigin verifies a dedicated loopback listener rejects a foreign WebSocket Origin.
func TestWebTerminalDedicatedListenerOrigin(t *testing.T) {
	t.Parallel()

	// Arrange a terminal on the dedicated loopback listener.
	h := startTerminalDaemon(t, t.TempDir(), terminalDedicatedConfig)
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	base := h.daemon.WebEndpoint()
	require.NotEmpty(t, base, "daemon must report its dedicated Workbench listener")
	require.NotEqual(t, h.daemon.Endpoint(), base)
	tab := createTerminalTab(t, ctx, terminalClient(t, base))
	address := terminalWebSocketURL(base, tab.Id)
	_ = dialTerminal(t, ctx, address)

	// Act with an ordinary GET, then assert the live listener requires an upgrade.
	handshake, err := terminalClient(t, base).GetWebTerminalSocketWithResponse(ctx, tab.Id, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusUpgradeRequired, handshake.StatusCode())
	require.Contains(t, handshake.HTTPResponse.Header.Get("Content-Type"), "text/plain")

	// Act by sending the same upgrade with a foreign browser Origin.
	options := websocket.DialOptions{
		HTTPClient: nil, HTTPHeader: http.Header{"Origin": {terminalForeignSite}}, Host: "",
		Subprotocols: nil, CompressionMode: websocket.CompressionDisabled, CompressionThreshold: 0,
		OnPingReceived: nil, OnPongReceived: nil,
	}
	conn, response, err := websocket.Dial(ctx, address, &options)
	if conn != nil {
		_ = conn.CloseNow()
	}
	if response != nil && response.Body != nil {
		defer func() { require.NoError(t, response.Body.Close()) }()
	}

	// Assert the attempt failed at the handshake, rather than after attaching to the shell.
	require.Error(t, err)
	require.Nil(t, conn)
	require.NotNil(t, response)
	require.Equal(t, http.StatusForbidden, response.StatusCode)
}

// TestWebTerminalLaunchVerificationFailure verifies an existing tab stays listed with the original Git diagnostic.
func TestWebTerminalLaunchVerificationFailure(t *testing.T) {
	t.Parallel()
	const (
		member         = "terminal-member"
		dotGit         = ".git"
		invalidGitfile = "not a gitfile\n"
	)
	// Arrange a running shell in an unbound task root shared with a member that recorded Git identity.
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	h := startTerminalDaemon(t, cwd, "")
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	client := terminalClient(t, h.daemon.Endpoint())
	tab := createTerminalTab(t, ctx, client)
	db, release, err := h.daemon.AcquireSQLDB(ctx)
	require.NoError(t, err)
	const seedMember = `INSERT INTO sessions
 (id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json,git_common_dir)
 VALUES(?,?,'local','worker','fixture','pi_rpc','fixture',?,?,'','suspended',0,0,'h','1',1,1,1,'{}','{}',?)`
	gitfile := filepath.Join(cwd, dotGit)
	_, err = db.ExecContext(ctx, seedMember, member, terminalTaskID, cwd, cwd, gitfile)
	require.NoError(t, release())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(gitfile, []byte(invalidGitfile), 0o600))

	// Act by listing the member scope while Git cannot read its invalid checkout marker.
	state, err := client.ListWebTerminalsWithResponse(
		ctx, terminalTaskID, &operator.ListWebTerminalsParams{
			WorktreePath: nil,
			SessionId:    new(member),
		},
	)

	// Assert successful discovery retains the shell and reports verification failure, not a missing directory.
	require.NoError(t, err)
	require.NotNil(t, state.JSON200, string(state.Body))
	require.Len(t, state.JSON200.Sessions, 1)
	require.Equal(t, tab.Id, state.JSON200.Sessions[0].Id)
	require.NotNil(t, state.JSON200.LaunchError)
	require.Equal(t, operator.WebTerminalErrorCodeLaunchUnavailable, state.JSON200.LaunchError.Code)
	require.Contains(t, state.JSON200.LaunchError.Error, gitfile)
}

// TestWebTerminalMissingDirectory verifies that a removed checkout cannot start a shell.
func TestWebTerminalMissingDirectory(t *testing.T) {
	t.Parallel()

	// Arrange a recorded chat directory that has been removed on disk.
	cwd := t.TempDir()
	h := startTerminalDaemon(t, cwd, "")
	require.NoError(t, os.Remove(cwd))
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	client := terminalClient(t, h.daemon.Endpoint())

	// Act by requesting a shell in the missing directory.
	result, err := client.CreateWebTerminalWithResponse(ctx, terminalTaskID, operator.WebTerminalCreateRequest{})

	// Assert admission rejects the path cleanly and does not publish a shell.
	require.NoError(t, err)
	require.NotNil(t, result.JSON422, string(result.Body))
	require.Equal(t, operator.WebTerminalErrorCodeMissingDirectory, result.JSON422.Code)
	state := listTerminalTabs(t, ctx, client)
	require.Empty(t, state.Sessions)
	require.NotNil(t, state.LaunchError)
	require.Equal(t, operator.WebTerminalErrorCodeMissingDirectory, state.LaunchError.Code)
}

// startTerminalDaemon starts a real daemon process with a private chat and a predictable host shell.
func startTerminalDaemon(t *testing.T, cwd, webConfig string) *runtimeCase {
	t.Helper()
	binary, err := clientBinary(t.Context())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	h := newRuntimeCase(t, binary.Path)
	daemon := h.daemon
	memoryStateSeed.Copy(t, daemon.StateDir())
	if cwd != "" {
		seedTerminalChat(t, ctx, h, terminalTaskID, cwd)
	}
	require.NoError(t, harness.WriteConfig(h.dir, fmt.Sprintf(terminalDaemonYAML, daemon.StateDir(), webConfig)))
	env := append(os.Environ(), binary.Env...)
	daemon.SetEnvironment(append(env, "SHELL=/bin/sh", "HOME="+h.dir, "ENV=/dev/null", "PS1=", "PS2="))
	_, err = daemon.Start(ctx)
	require.NoError(t, err)
	return h
}

// seedTerminalChat registers a ready fixture chat without making provider requests.
func seedTerminalChat(t *testing.T, ctx context.Context, h *runtimeCase, id, cwd string) {
	t.Helper()
	cwd, err := filepath.EvalSymlinks(cwd)
	require.NoError(t, err)
	const seedChat = `
INSERT INTO orchestrators(id, token_hash, initialized_at_ms, physical_cwd, managed_epoch) VALUES (?, ?, 1, ?, 1);
INSERT INTO managed_chats(orchestrator_id, configuration) VALUES (?, 'terminal-fixture');
INSERT INTO managed_conversations(owner, settings, revision, attempt_id, status) VALUES (?, '{}', 1, 1, 'ready');`
	db, release, err := h.daemon.AcquireSQLDB(ctx)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, seedChat, id, id, cwd, id, id)
	require.NoError(t, release())
	require.NoError(t, err)
}

// terminalClient uses the generated client against the daemon's bound HTTP listener.
func terminalClient(t *testing.T, base string) *operator.ClientWithResponses {
	t.Helper()
	client, err := operator.NewClientWithResponses(base)
	require.NoError(t, err)
	return client
}

// registerTerminalProject adds an explicit directory through the public project API.
func registerTerminalProject(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
	dir string,
) *operator.WebProject {
	t.Helper()
	res, err := client.AddProjectWithResponse(ctx, operator.WebAddProject{
		Path:        dir,
		DisplayName: nil,
		GroupIds:    nil,
	})
	require.NoError(t, err)
	require.NotNil(t, res.JSON201, string(res.Body))
	return res.JSON201
}

// registerTerminalGitProject creates a real main checkout and registers it through the public project API.
func registerTerminalGitProject(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
) *operator.WebProject {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, harness.InitCheckout(ctx, root, "main"))
	_, err := harness.GitOutput(ctx, root, "-c", "user.name=Terminal Fixture", "-c", "user.email=terminal@example.test",
		"commit", "-qm", "Initial checkout", "--allow-empty")
	require.NoError(t, err)
	return registerTerminalProject(t, ctx, client, root)
}

// provisionTerminalWorktree waits for workspace notifications before observing the durable operation.
func provisionTerminalWorktree(
	t *testing.T, ctx context.Context, client *operator.ClientWithResponses, base, key string,
) *operator.WebWorktree {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/web/stream", nil)
	require.NoError(t, err)
	request.Header.Set("Accept", "text/event-stream")
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer func() { require.NoError(t, response.Body.Close()) }()
	require.Equal(t, http.StatusOK, response.StatusCode)

	const operation = "terminal-checkout"
	started, err := client.CreateWorktreeWithResponse(ctx, operator.WebCreateWorktree{
		BaseRef:           "refs/heads/main",
		OperationId:       operation,
		BranchName:        new("terminal/topic"),
		ProjectKey:        &key,
		ProjectPath:       nil,
		CheckoutDirectly:  nil,
		FetchBeforeCreate: nil,
		RunSetupScript:    nil,
	})
	require.NoError(t, err)
	require.NotNil(t, started.JSON202, string(started.Body))
	scan := bufio.NewScanner(response.Body)
	for scan.Scan() {
		if scan.Text() != "event: workspace_changed" {
			continue
		}
		status, statusErr := client.GetWorktreeOperationWithResponse(ctx, operation)
		require.NoError(t, statusErr)
		require.NotNil(t, status.JSON200, string(status.Body))
		switch status.JSON200.Status {
		case operator.WebWorktreeProvisionOperationStatusRunning:
			continue
		case operator.WebWorktreeProvisionOperationStatusSucceeded:
			require.NotNil(t, status.JSON200.Worktree)
			require.NotNil(t, status.JSON200.Worktree.Id)
			return status.JSON200.Worktree
		case operator.WebWorktreeProvisionOperationStatusFailed, operator.WebWorktreeProvisionOperationStatusCanceled:
			t.Fatalf("worktree provision failed: %s", status.Body)
		}
	}
	t.Fatalf("workspace update stream ended before worktree provision completed: %v", scan.Err())
	return nil
}

// listProjectTerminals reads the selected registered checkout's current terminal state through Workbench.
func listProjectTerminals(
	t *testing.T, ctx context.Context, client *operator.ClientWithResponses, key string, worktreeID *string,
) *operator.WebTerminalListResponse {
	t.Helper()
	res, err := client.ListWebProjectTerminalsWithResponse(
		ctx,
		key,
		&operator.ListWebProjectTerminalsParams{
			WorktreePath: nil,
			WorktreeId:   worktreeID,
		},
	)
	require.NoError(t, err)
	require.NotNil(t, res.JSON200, string(res.Body))
	return res.JSON200
}

// createProjectTerminal starts a host shell for the selected registered checkout through Workbench.
func createProjectTerminal(
	t *testing.T, ctx context.Context, client *operator.ClientWithResponses, key string, worktreeID *string,
) *operator.WebTerminalSession {
	t.Helper()
	res, err := client.CreateWebProjectTerminalWithResponse(ctx, key, operator.WebProjectTerminalCreateRequest{
		WorktreePath: nil,
		WorktreeId:   worktreeID,
		Cols:         nil,
		Rows:         nil,
	})
	require.NoError(t, err)
	require.NotNil(t, res.JSON201, string(res.Body))
	return res.JSON201
}

// terminalPIDForTab connects to a shell and reads its actual leader PID.
func terminalPIDForTab(t *testing.T, ctx context.Context, base, id string) int {
	t.Helper()
	conn := dialTerminal(t, ctx, terminalWebSocketURL(base, id))
	// A reattached shell can have replay bytes from the first connection before its replay boundary.
	require.JSONEq(t, `{"type":"replay_end"}`, readTerminalControl(t, ctx, conn))
	return terminalPIDAfterReplay(t, ctx, conn)
}

// readTerminalPID reads the leader PID of an attached shell with no retained output.
func readTerminalPID(t *testing.T, ctx context.Context, conn *websocket.Conn) int {
	t.Helper()
	requireTerminalReplayEnd(t, ctx, conn)
	return terminalPIDAfterReplay(t, ctx, conn)
}

// terminalPIDAfterReplay uses an output marker to read the shell's leader PID without sleeps.
func terminalPIDAfterReplay(t *testing.T, ctx context.Context, conn *websocket.Conn) int {
	t.Helper()
	const pidCommand = "printf 'pid:%s:end\\n' \"$$\"\n"
	writeTerminalInput(t, ctx, conn, pidCommand)
	output := readTerminalOutput(t, ctx, conn, ":end\r\n")
	match := regexp.MustCompile(`pid:([1-9][0-9]*):end\r\n`).FindStringSubmatch(output)
	require.Len(t, match, 2, output)
	pid, err := strconv.Atoi(match[1])
	require.NoError(t, err)
	return pid
}

// listTerminalTabs reads the chat's current terminal state through Workbench.
func listTerminalTabs(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
) *operator.WebTerminalListResponse {
	t.Helper()
	result, err := client.ListWebTerminalsWithResponse(ctx, terminalTaskID, nil)
	require.NoError(t, err)
	require.NotNil(t, result.JSON200, string(result.Body))
	return result.JSON200
}

// createTerminalTab starts the chat's host shell through Workbench.
func createTerminalTab(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
) *operator.WebTerminalSession {
	t.Helper()
	result, err := client.CreateWebTerminalWithResponse(ctx, terminalTaskID, operator.WebTerminalCreateRequest{})
	require.NoError(t, err)
	require.NotNil(t, result.JSON201, string(result.Body))
	require.NotEmpty(t, result.JSON201.Id)
	return result.JSON201
}

// terminalWebSocketURL resolves the streaming route using the same listener as the REST client.
func terminalWebSocketURL(base, id string) string {
	return "ws" + strings.TrimPrefix(base, "http") + fmt.Sprintf(terminalSocketPath, id)
}

// dialTerminal attaches a test connection that closes before daemon cleanup.
func dialTerminal(t *testing.T, ctx context.Context, address string) *websocket.Conn {
	t.Helper()
	conn, response, err := websocket.Dial(ctx, address, nil)
	if response != nil && response.Body != nil {
		require.NoError(t, response.Body.Close())
	}
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// writeTerminalInput sends keystrokes as a binary WebSocket frame.
func writeTerminalInput(t *testing.T, ctx context.Context, conn *websocket.Conn, input string) {
	t.Helper()
	require.NoError(t, conn.Write(ctx, websocket.MessageBinary, []byte(input)))
}

// requireTerminalReplayEnd asserts the next frame is the replay boundary.
func requireTerminalReplayEnd(t *testing.T, ctx context.Context, conn *websocket.Conn) {
	t.Helper()
	kind, data, err := conn.Read(ctx)
	require.NoError(t, err)
	require.Equal(t, websocket.MessageText, kind, "expected replay boundary, got %q", data)
	require.JSONEq(t, `{"type":"replay_end"}`, string(data))
}

// readTerminalOutput waits for a complete output marker, including across chunk boundaries.
func readTerminalOutput(t *testing.T, ctx context.Context, conn *websocket.Conn, marker string) string {
	t.Helper()
	var output strings.Builder
	for {
		kind, data, err := conn.Read(ctx)
		require.NoError(t, err, "waiting for %q after %q", marker, output.String())
		require.Equal(t, websocket.MessageBinary, kind, "control frame before %q: %s", marker, data)
		output.Write(data)
		if strings.Contains(output.String(), marker) {
			return output.String()
		}
	}
}

// readTerminalControl skips trailing PTY bytes and returns the first control frame.
func readTerminalControl(t *testing.T, ctx context.Context, conn *websocket.Conn) string {
	t.Helper()
	for {
		kind, data, err := conn.Read(ctx)
		require.NoError(t, err)
		if kind == websocket.MessageText {
			return string(data)
		}
	}
}
