//go:build integration

package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/config"
)

// Terminal WebSocket commands and control frames exercised by the app scenarios.
const (
	terminalReplayCommand   = "pwd; stty size; printf 'replay-%s\\n' marker\n"
	terminalExitCommand     = "stty size; printf 'last-%s\\n' output; exit 7\n"
	terminalLeaderCommand   = "printf 'leader-%s\\n' \"$$\"\n"
	terminalMalformedResize = `{"type":"resize","cols":"bad"}`
	terminalResizeFrame     = `{"type":"resize","cols":121,"rows":53}`
	terminalExitFrame       = `{"type":"exit","exit_code":7}`
	terminalReplayEndFrame  = `{"type":"replay_end"}`
	terminalErrorType       = "error"
)

// TestWebTerminalIO covers real shell I/O, resize, reconnection, and ordered exit.
func TestWebTerminalIO(t *testing.T) {
	// Arrange a known shell with no startup output so the first replay is empty.
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "/dev/null")
	t.Setenv("PS1", "")
	t.Setenv("PS2", "")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	daemon, stop := startWebMonitorDaemon(t, ctx, "server: {port: 0, state_dir: state, auto_archive_after_days: 0}\n")
	defer stop()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	seedTerminalTask(t, daemon, "terminal-chat", cwd)
	base := "http://" + daemon.Addr()
	client, err := operator.NewClientWithResponses(base)
	require.NoError(t, err)
	term := createTerminalTab(t, ctx, client, "terminal-chat")
	socket := terminalSocketURL(base, term.Id) + "?cols=99&rows=41"
	first := connectTerminalSocket(t, ctx, socket)
	defer func() { _ = first.CloseNow() }()

	// Act and assert invalid attachments receive control errors without replacing the live view.
	for _, url := range []string{terminalSocketURL(base, "unknown"), terminalSocketURL(base, term.Id) + "?cols=0"} {
		rejected := connectTerminalSocket(t, ctx, url)
		var detail map[string]any
		require.NoError(t, json.Unmarshal(readTerminalControl(t, ctx, rejected), &detail))
		require.Equal(t, terminalErrorType, detail["type"])
		_ = rejected.CloseNow()
	}

	// Act by running commands in that shell.
	require.NoError(
		t,
		first.Write(ctx, websocket.MessageBinary, []byte(terminalReplayCommand)),
	)

	// Assert an empty replay ends before live output, with the initial dimensions applied.
	requireTerminalReplayEnd(t, ctx, first)
	output := readTerminalUntil(t, ctx, first, "replay-marker")
	require.Contains(t, output, cwd+"\r\n")
	require.Contains(t, output, "41 99\r\n")

	// Act and assert a malformed resize is reported without losing the live shell.
	require.NoError(t, first.Write(ctx, websocket.MessageText, []byte(terminalMalformedResize)))
	data := readTerminalControl(t, ctx, first)
	var malformed map[string]any
	require.NoError(t, json.Unmarshal(data, &malformed))
	require.Equal(t, terminalErrorType, malformed["type"])

	// Act by taking over the existing PTY, then sending an interactive resize.
	second := connectTerminalSocket(t, ctx, socket)
	defer func() { _ = second.CloseNow() }()
	requireClosedTerminalSocket(t, ctx, first)
	require.Contains(t, readTerminalUntil(t, ctx, second, "replay-marker"), "replay-marker")
	requireTerminalReplayEnd(t, ctx, second)
	require.NoError(t, second.Write(ctx, websocket.MessageText, []byte(terminalResizeFrame)))
	require.NoError(
		t,
		second.Write(ctx, websocket.MessageBinary, []byte(terminalExitCommand)),
	)

	// Assert resized output and final marker arrive before the one exit frame.
	output = readTerminalUntil(t, ctx, second, "last-output")
	require.Contains(t, output, "53 121\r\n")
	data = readTerminalControl(t, ctx, second)
	require.JSONEq(t, terminalExitFrame, string(data))
	list, err := client.ListWebTerminalsWithResponse(ctx, "terminal-chat", nil)
	require.NoError(t, err)
	require.NotNil(t, list.JSON200)
	require.Len(t, list.JSON200.Sessions, 1)
	require.Equal(t, operator.WebTerminalStatusExited, list.JSON200.Sessions[0].Status)
	require.EqualValues(t, 7, *list.JSON200.Sessions[0].ExitCode)

	// Act and assert reattaching an exited tab still replays the output before its exit code.
	third := connectTerminalSocket(t, ctx, socket)
	defer func() { _ = third.CloseNow() }()
	require.Contains(t, readTerminalUntil(t, ctx, third, "last-output"), "last-output")
	requireTerminalReplayEnd(t, ctx, third)
	data = readTerminalControl(t, ctx, third)
	require.JSONEq(t, terminalExitFrame, string(data))
}

// TestWebTerminalUnavailableAndOrigin covers dedicated loopback Origin checks and retained tabs after removal.
func TestWebTerminalUnavailableAndOrigin(t *testing.T) {
	// Arrange an actual linked checkout and a synthetic protected directory.
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	protected := t.TempDir()
	yaml := fmt.Sprintf(`server:
  port: 0
  state_dir: state
  auto_archive_after_days: 0
  web: {host: 127.0.0.1, port: 0}
backends:
  fixture: {type: acp, profile: antigravity, env: {GEMINI_CLI_HOME: %q}}
`, protected)
	daemon, stop := startWebMonitorDaemon(t, ctx, yaml)
	defer stop()
	require.Equal(t, config.WebModeLocal, daemon.WebMode())
	base := "http://" + daemon.WebAddr()
	require.NotEqual(t, daemon.Addr(), daemon.WebAddr())
	client, err := operator.NewClientWithResponses(base)
	require.NoError(t, err)
	root := t.TempDir()
	workspaceGit(t, root, "init")
	workspaceGit(
		t,
		root,
		"-c",
		"user.name=Test",
		"-c",
		"user.email=test@example.com",
		"commit",
		"--allow-empty",
		"-m",
		"initial",
	)
	checkout := filepath.Join(t.TempDir(), "linked")
	workspaceGit(t, root, "worktree", "add", "--detach", checkout)
	checkout, err = filepath.EvalSymlinks(checkout)
	require.NoError(t, err)
	seedTerminalTask(t, daemon, "removed-chat", checkout)
	seedTerminalTask(t, daemon, "protected-chat", protected)
	root, err = filepath.EvalSymlinks(root)
	require.NoError(t, err)
	seedTerminalTask(t, daemon, "main-chat", root)
	// Act through the main chat's live sibling rather than the recorded linked chat.
	create := operator.WebTerminalCreateRequest{
		WorktreePath: &checkout,
		SessionId:    nil,
		Cols:         nil,
		Rows:         nil,
	}
	opened, err := client.CreateWebTerminalWithResponse(ctx, "main-chat", create)
	require.NoError(t, err)
	require.NotNil(t, opened.JSON201, string(opened.Body))
	term := opened.JSON201
	params := &operator.ListWebTerminalsParams{
		WorktreePath: &checkout,
		SessionId:    nil,
	}
	live, err := client.ListWebTerminalsWithResponse(ctx, "main-chat", params)
	// Assert the verified sibling shares the physical terminal pool.
	require.NoError(t, err)
	require.NotNil(t, live.JSON200, string(live.Body))
	require.Len(t, live.JSON200.Sessions, 1)
	require.Equal(t, term.Id, live.JSON200.Sessions[0].Id)
	for _, tc := range []struct {
		path   string
		status int
	}{{protected, http.StatusForbidden}, {t.TempDir(), http.StatusConflict}} {
		// Act on a protected directory or a directory outside the live inventory.
		denied, denyErr := client.ListWebTerminalsWithResponse(ctx, "main-chat", &operator.ListWebTerminalsParams{
			WorktreePath: &tc.path,
			SessionId:    nil,
		})
		// Assert no session data is exposed.
		require.NoError(t, denyErr)
		require.Equal(t, tc.status, denied.StatusCode(), string(denied.Body))
	}

	// Act with a cross-origin handshake on the dedicated loopback listener.
	options := websocket.DialOptions{
		HTTPClient: nil, HTTPHeader: http.Header{"Origin": {"http://foreign.example"}}, Host: "",
		Subprotocols: nil, CompressionMode: websocket.CompressionDisabled, CompressionThreshold: 0,
		OnPingReceived: nil, OnPongReceived: nil,
	}
	connection, response, err := websocket.Dial(ctx, terminalSocketURL(base, term.Id), &options)

	// Assert the browser authority prevents attachment.
	require.Error(t, err)
	require.Nil(t, connection)
	require.NotNil(t, response)
	defer closeBody(t, response)
	require.Equal(t, http.StatusForbidden, response.StatusCode)

	// Act by removing the checkout, then list and attempt another launch.
	workspaceGit(t, root, "worktree", "remove", checkout)
	lost, err := client.ListWebTerminalsWithResponse(ctx, "main-chat", params)
	require.NoError(t, err)
	require.NotNil(t, lost.JSON422, string(lost.Body))
	require.Equal(t, operator.WebTerminalErrorCodeMissingDirectory, lost.JSON422.Code)
	refused, err := client.CreateWebTerminalWithResponse(ctx, "main-chat", create)
	require.NoError(t, err)
	require.NotNil(t, refused.JSON422, string(refused.Body))
	list, err := client.ListWebTerminalsWithResponse(ctx, "removed-chat", nil)
	require.NoError(t, err)
	require.NotNil(t, list.JSON200)
	require.NotNil(t, list.JSON200.LaunchError)
	require.Equal(t, operator.WebTerminalErrorCodeMissingDirectory, list.JSON200.LaunchError.Code)

	// Assert a removed checkout retains its old tab, rejects new shells, and still allows close.
	require.Len(t, list.JSON200.Sessions, 1)
	require.Equal(t, term.Id, list.JSON200.Sessions[0].Id)
	missing, err := client.CreateWebTerminalWithResponse(ctx, "removed-chat", operator.WebTerminalCreateRequest{})
	require.NoError(t, err)
	require.NotNil(t, missing.JSON422)
	require.Equal(t, operator.WebTerminalErrorCodeMissingDirectory, missing.JSON422.Code)
	closed, err := client.CloseWebTerminalWithResponse(ctx, term.Id)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, closed.StatusCode())

	// Act and assert the synthetic protected directory cannot launch a terminal.
	forbidden, err := client.CreateWebTerminalWithResponse(ctx, "protected-chat", operator.WebTerminalCreateRequest{})
	require.NoError(t, err)
	require.NotNil(t, forbidden.JSON403)
	require.Equal(t, operator.WebTerminalErrorCodeProtectedPath, forbidden.JSON403.Code)
}

// TestWebTerminalCleanup verifies permanent deletion and daemon shutdown reap active shells.
func TestWebTerminalCleanup(t *testing.T) {
	// Arrange two chats and keep both WebSockets attached through the respective teardown.
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	path := prepareWebMonitorConfig(t, "server: {port: 0, state_dir: state, auto_archive_after_days: 0}\n")
	daemon, done, stop := serveWebMonitorDaemon(t, ctx, path)
	defer stop()
	base := "http://" + daemon.Addr()
	client, err := operator.NewClientWithResponses(base)
	require.NoError(t, err)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	other, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	seedTerminalTask(t, daemon, "delete-chat", cwd)
	seedTerminalTask(t, daemon, "shutdown-chat", other)
	deletedTerm := createTerminalTab(t, ctx, client, "delete-chat")
	shutdownTerm := createTerminalTab(t, ctx, client, "shutdown-chat")
	deleted := connectTerminalSocket(t, ctx, terminalSocketURL(base, deletedTerm.Id))
	defer func() { _ = deleted.CloseNow() }()
	shutdown := connectTerminalSocket(t, ctx, terminalSocketURL(base, shutdownTerm.Id))
	defer func() { _ = shutdown.CloseNow() }()
	deletedPID := terminalPID(t, ctx, deleted)
	shutdownPID := terminalPID(t, ctx, shutdown)

	// Act by permanently deleting one chat.
	result, err := client.DeleteTaskWithResponse(ctx, "delete-chat", nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, result.StatusCode(), string(result.Body))

	// Assert the removed scope and tab are gone and its shell leader is reaped.
	requireClosedTerminalSocket(t, ctx, deleted)
	require.ErrorIs(t, unix.Kill(deletedPID, 0), unix.ESRCH)
	missing, err := client.ListWebTerminalsWithResponse(ctx, "delete-chat", nil)
	require.NoError(t, err)
	require.NotNil(t, missing.JSON404)

	// Act by stopping the daemon with the second socket and shell still active.
	stop()
	select {
	case err = <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("daemon shutdown did not finish")
	}

	// Assert shutdown revoked the WebSocket and reaped the remaining shell.
	requireClosedTerminalSocket(t, ctx, shutdown)
	require.ErrorIs(t, unix.Kill(shutdownPID, 0), unix.ESRCH)
}

// TestWebTerminalBackpressure verifies stopped stdin cannot hang the bridge or terminate the shell.
func TestWebTerminalBackpressure(t *testing.T) {
	// Arrange a verified shell and a PTY whose leader deliberately stops reading.
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	daemon, stop := startWebMonitorDaemon(t, ctx, "server: {port: 0, state_dir: state, auto_archive_after_days: 0}\n")
	defer stop()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	seedTerminalTask(t, daemon, "busy-chat", cwd)
	base := "http://" + daemon.Addr()
	client, err := operator.NewClientWithResponses(base)
	require.NoError(t, err)
	term := createTerminalTab(t, ctx, client, "busy-chat")
	url := terminalSocketURL(base, term.Id)
	first := connectTerminalSocket(t, ctx, url)
	defer func() { _ = first.CloseNow() }()
	pid := terminalPID(t, ctx, first)
	command := "stty -icanon -echo; printf 'pause-%s\\n' ready; kill -STOP $$; " +
		"stty icanon -echo; read line; printf 'resume-%s\\n' ready\n"
	require.NoError(t, first.Write(ctx, websocket.MessageBinary, []byte(command)))
	readTerminalUntil(t, ctx, first, "pause-ready")

	// Act by filling the wire-side input backlog while the PTY remains paused.
	paste := bytes.Repeat([]byte("x"), 256<<10)
	require.NoError(t, first.Write(ctx, websocket.MessageBinary, paste))
	for range 2 {
		if err := first.Write(ctx, websocket.MessageBinary, paste); err != nil {
			break
		}
	}

	// Assert the stalled connection reports an error and exits without killing the leader.
	var message map[string]any
	require.NoError(t, json.Unmarshal(readTerminalControl(t, ctx, first), &message))
	require.Equal(t, terminalErrorType, message["type"])
	requireClosedTerminalSocket(t, ctx, first)
	require.NoError(t, unix.Kill(pid, 0))

	// Act and assert a replacement connection can still use the same resumed shell.
	second := connectTerminalSocket(t, ctx, url)
	defer func() { _ = second.CloseNow() }()
	require.JSONEq(t, terminalReplayEndFrame, string(readTerminalControl(t, ctx, second)))
	require.NoError(t, unix.Kill(pid, unix.SIGCONT))
	require.NoError(t, second.Write(ctx, websocket.MessageBinary, []byte("\n")))
	readTerminalUntil(t, ctx, second, "resume-ready")
}

// TestWebTerminalMemberOrigin verifies a shared task path cannot bypass the member's recorded Git identity.
func TestWebTerminalMemberOrigin(t *testing.T) {
	// Arrange an unbound registered task and an owned session in a subdirectory with its own Git identity.
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	daemon, stop := startWebMonitorDaemon(t, ctx, "server: {port: 0, state_dir: state, auto_archive_after_days: 0}\n")
	defer stop()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	workspaceGit(t, cwd, "init")
	sub := filepath.Join(cwd, "sub")
	require.NoError(t, os.Mkdir(sub, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "note.txt"), []byte("member"), 0o600))
	seedTerminalTask(t, daemon, "member-task", cwd)
	seedTerminalTask(t, daemon, "different-task", cwd)
	require.NoError(t, daemon.db.Transact(ctx, func(tx *sql.Tx) error {
		const session = `INSERT INTO sessions
 (id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json,git_common_dir)
 VALUES('terminal-member','member-task','local','worker','fixture','pi_rpc','fixture',?,?,'','suspended',
 0,0,'h','1',1,1,1,'{}','{}',?)`
		_, err := tx.ExecContext(ctx, session, sub, sub, filepath.Join(cwd, ".git"))
		return err
	}))
	client, err := operator.NewClientWithResponses("http://" + daemon.Addr())
	require.NoError(t, err)
	member := "terminal-member"
	req := operator.WebTerminalCreateRequest{
		WorktreePath: nil,
		SessionId:    &member,
		Cols:         nil,
		Rows:         nil,
	}

	// Act on the member's exact Files root and on a foreign task with the same physical root.
	checkMemberFiles(t, client, member, sub)
	// Act by launching a tab for the verified member.
	created, err := client.CreateWebTerminalWithResponse(ctx, "member-task", req)
	require.NoError(t, err)
	require.NotNil(t, created.JSON201, string(created.Body))

	// Assert a different task cannot use that member ID.
	denied, err := client.CreateWebTerminalWithResponse(ctx, "different-task", req)
	require.NoError(t, err)
	require.NotNil(t, denied.JSON404)
	require.Equal(t, operator.WebTerminalErrorCodeUnknownSession, denied.JSON404.Code)

	// Act by moving the Git metadata aside while leaving the exact directory intact.
	require.NoError(t, os.Rename(filepath.Join(cwd, ".git"), filepath.Join(cwd, "old-git")))
	stale, err := client.CreateWebTerminalWithResponse(ctx, "member-task", req)
	require.NoError(t, err)
	require.NotNil(t, stale.JSON409, string(stale.Body))
	require.Equal(t, operator.WebTerminalErrorCodeStaleCheckout, stale.JSON409.Code)

	// Assert the original scope remains discoverable while member creation is blocked.
	list, err := client.ListWebTerminalsWithResponse(
		ctx,
		"member-task",
		&operator.ListWebTerminalsParams{
			WorktreePath: nil,
			SessionId:    &member,
		},
	)
	require.NoError(t, err)
	require.NotNil(t, list.JSON200)
	require.NotNil(t, list.JSON200.LaunchError)
	require.Len(t, list.JSON200.Sessions, 1)
	require.Equal(t, created.JSON201.Id, list.JSON200.Sessions[0].Id)
}

// seedTerminalTask inserts a visible, inactive chat with a registered directory.
func seedTerminalTask(t *testing.T, daemon *Service, id, cwd string) {
	t.Helper()
	require.NoError(t, daemon.db.Transact(t.Context(), func(tx *sql.Tx) error {
		const root = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd,managed_epoch)
 VALUES (?,?,1,?,1)`
		if _, err := tx.ExecContext(t.Context(), root, id, id, cwd); err != nil {
			return err
		}
		const chat = `INSERT INTO managed_chats(orchestrator_id,configuration) VALUES (?,'test')`
		if _, err := tx.ExecContext(t.Context(), chat, id); err != nil {
			return err
		}
		const managed = `INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status)
 VALUES (?,'{}',1,1,'ready')`
		_, err := tx.ExecContext(t.Context(), managed, id)
		return err
	}))
}

// createTerminalTab creates one terminal via the generated public HTTP client.
func createTerminalTab(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
	taskID string,
) operator.WebTerminalSession {
	t.Helper()
	result, err := client.CreateWebTerminalWithResponse(ctx, taskID, operator.WebTerminalCreateRequest{})
	require.NoError(t, err)
	require.NotNil(t, result.JSON201, string(result.Body))
	return *result.JSON201
}

// terminalSocketURL builds the URL for attaching to a tab.
func terminalSocketURL(base, id string) string {
	return "ws" + strings.TrimPrefix(base, "http") + "/api/v1/web/terminals/" + id + "/ws"
}

// connectTerminalSocket upgrades a connection to a daemon terminal.
func connectTerminalSocket(t *testing.T, ctx context.Context, url string) *websocket.Conn {
	t.Helper()
	conn, resp, err := websocket.Dial(ctx, url, nil)
	if resp != nil && resp.Body != nil {
		closeBody(t, resp)
	}
	require.NoError(t, err)
	return conn
}

// requireTerminalReplayEnd asserts the next frame is the replay boundary.
func requireTerminalReplayEnd(t *testing.T, ctx context.Context, conn *websocket.Conn) {
	t.Helper()
	kind, data, err := conn.Read(ctx)
	require.NoError(t, err)
	require.Equal(t, websocket.MessageText, kind, "expected replay boundary, got %q", data)
	require.JSONEq(t, terminalReplayEndFrame, string(data))
}

// readTerminalUntil collects stdout until the marker or fails if a control frame arrives first.
func readTerminalUntil(t *testing.T, ctx context.Context, conn *websocket.Conn, marker string) string {
	t.Helper()
	var output strings.Builder
	for {
		kind, data, err := conn.Read(ctx)
		require.NoError(t, err)
		if kind == websocket.MessageText {
			var diagnostic map[string]any
			_ = json.Unmarshal(data, &diagnostic)
			t.Fatalf("received %v before stdout marker %q; output: %q", diagnostic, marker, output.String())
		}
		output.Write(data)
		if strings.Contains(output.String(), marker) {
			return output.String()
		}
	}
}

// terminalPID reads the live leader PID reported from inside the shell.
func terminalPID(t *testing.T, ctx context.Context, conn *websocket.Conn) int {
	t.Helper()
	require.JSONEq(t, terminalReplayEndFrame, string(readTerminalControl(t, ctx, conn)))
	require.NoError(t, conn.Write(ctx, websocket.MessageBinary, []byte(terminalLeaderCommand)))
	var output strings.Builder
	pattern := regexp.MustCompile(`leader-([0-9]+)\r?\n`)
	for {
		kind, data, err := conn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, websocket.MessageBinary, kind)
		output.Write(data)
		match := pattern.FindStringSubmatch(output.String())
		if len(match) > 0 {
			pid, err := strconv.Atoi(match[1])
			require.NoError(t, err)
			require.Positive(t, pid)
			return pid
		}
	}
}

// readTerminalControl consumes trailing binary chunks until a control frame arrives.
func readTerminalControl(t *testing.T, ctx context.Context, conn *websocket.Conn) []byte {
	t.Helper()
	for {
		kind, data, err := conn.Read(ctx)
		require.NoError(t, err)
		if kind == websocket.MessageText {
			return data
		}
	}
}

// requireClosedTerminalSocket allows already-buffered output but requires peer disconnect before the deadline.
func requireClosedTerminalSocket(t *testing.T, ctx context.Context, conn *websocket.Conn) {
	t.Helper()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			require.NoError(t, ctx.Err())
			return
		}
	}
}
