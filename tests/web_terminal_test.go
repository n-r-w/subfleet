//go:build integration

package tests

import (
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

	// Arrange an active shell and read its actual leader PID from the PTY.
	h := startTerminalDaemon(t, t.TempDir(), "")
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	client := terminalClient(t, h.daemon.Endpoint())
	tab := createTerminalTab(t, ctx, client)
	conn := dialTerminal(t, ctx, terminalWebSocketURL(h.daemon.Endpoint(), tab.Id))
	requireTerminalReplayEnd(t, ctx, conn)
	const pidCommand = "printf 'pid:%s:end\\n' \"$$\"\n"
	writeTerminalInput(t, ctx, conn, pidCommand)
	output := readTerminalOutput(t, ctx, conn, ":end\r\n")
	match := regexp.MustCompile(`pid:([1-9][0-9]*):end\r\n`).FindStringSubmatch(output)
	require.Len(t, match, 2, output)
	pid, err := strconv.Atoi(match[1])
	require.NoError(t, err)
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
		ctx, terminalTaskID, &operator.ListWebTerminalsParams{SessionId: new(member)},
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
	cwd, err = filepath.EvalSymlinks(cwd)
	require.NoError(t, err)
	h := newRuntimeCase(t, binary.Path)
	daemon := h.daemon
	memoryStateSeed.Copy(t, daemon.StateDir())
	const seedChat = `
INSERT INTO orchestrators(id, token_hash, initialized_at_ms, physical_cwd, managed_epoch) VALUES (?, ?, 1, ?, 1);
INSERT INTO managed_chats(orchestrator_id, configuration) VALUES (?, 'terminal-fixture');
INSERT INTO managed_conversations(owner, settings, revision, attempt_id, status) VALUES (?, '{}', 1, 1, 'ready');`
	db, release, err := h.daemon.AcquireSQLDB(ctx)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, seedChat, terminalTaskID, terminalTaskID, cwd, terminalTaskID, terminalTaskID)
	require.NoError(t, release())
	require.NoError(t, err)
	require.NoError(t, harness.WriteConfig(h.dir, fmt.Sprintf(terminalDaemonYAML, daemon.StateDir(), webConfig)))
	env := append(os.Environ(), binary.Env...)
	daemon.SetEnvironment(append(env, "SHELL=/bin/sh", "HOME="+h.dir, "ENV=/dev/null", "PS1=", "PS2="))
	_, err = daemon.Start(ctx)
	require.NoError(t, err)
	return h
}

// terminalClient uses the generated client against the daemon's bound HTTP listener.
func terminalClient(t *testing.T, base string) *operator.ClientWithResponses {
	t.Helper()
	client, err := operator.NewClientWithResponses(base)
	require.NoError(t, err)
	return client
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
