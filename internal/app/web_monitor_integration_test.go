//go:build integration

package app

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
)

// webTasksPath is a Workbench route served by both listener configurations.
const webTasksPath = "/api/v1/web/tasks"

// TestWebMonitorDefaultLocalOnlyMode verifies default config reuses the primary loopback listener for Web UI and APIs.
func TestWebMonitorDefaultLocalOnlyMode(t *testing.T) {
	t.Parallel()

	// Arrange a daemon started without server.web so it reuses the primary loopback socket.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	daemon, stop := startWebMonitorDaemon(t, ctx, "server: {port: 0, state_dir: state}\n")
	defer stop()

	// Assert startup access metadata reports local mode on the primary address.
	require.Equal(t, config.WebModeLocal, daemon.WebMode())
	require.Equal(t, daemon.Addr(), daemon.WebAddr())

	baseURL := "http://" + daemon.Addr()
	client := newTestHTTPClient(t)

	// Act and Assert Web UI root, Web API, and SSE stream are served on loopback.
	rootResp := doHTTPRequest(t, ctx, client, http.MethodGet, baseURL+"/", "", nil)
	defer closeBody(t, rootResp)
	require.Equal(t, http.StatusOK, rootResp.StatusCode)
	require.Contains(t, rootResp.Header.Get("Content-Type"), "text/html")
	require.NotEmpty(t, rootResp.Header.Get("Content-Security-Policy"))

	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	streamResp, reader := openSSEStream(t, streamCtx, baseURL+"/api/v1/web/stream", "", nil)
	defer func() {
		cancelStream()
		_ = streamResp.Body.Close()
	}()
	require.Equal(t, http.StatusOK, streamResp.StatusCode)
	require.Contains(t, streamResp.Header.Get("Content-Type"), "text/event-stream")
	requireSSEConnected(t, reader)

	// Act and Assert legacy health, Operator API, MCP, and 405 behavior remain intact on loopback.
	healthResp := doHTTPRequest(t, ctx, client, http.MethodGet, baseURL+"/health", "", nil)
	defer closeBody(t, healthResp)
	require.Equal(t, http.StatusOK, healthResp.StatusCode)

	agentsResp := doHTTPRequest(t, ctx, client, http.MethodGet, baseURL+"/api/v1/agents", "", nil)
	defer closeBody(t, agentsResp)
	require.Equal(t, http.StatusOK, agentsResp.StatusCode)

	hookGetResp := doHTTPRequest(t, ctx, client, http.MethodGet, baseURL+"/api/v1/hooks/session-start", "", nil)
	defer closeBody(t, hookGetResp)
	require.Equal(t, http.StatusMethodNotAllowed, hookGetResp.StatusCode)
	require.Equal(t, http.MethodPost, hookGetResp.Header.Get("Allow"))

	mcpSession := connectTestMCP(t, ctx, baseURL+mcpwire.Path)
	require.NoError(t, mcpSession.Close())
}

// TestWebMonitorDedicatedLoopbackListeners verifies dedicated IPv4 and IPv6 loopback admission and route isolation.
func TestWebMonitorDedicatedLoopbackListeners(t *testing.T) {
	t.Parallel()

	t.Run("ipv4", func(t *testing.T) {
		t.Parallel()

		// Arrange a daemon with a dedicated ephemeral IPv4 loopback web listener.
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		const yaml = "server:\n  port: 0\n  state_dir: state\n  web:\n    host: 127.0.0.1\n    port: 0\n"
		daemon, stop := startWebMonitorDaemon(t, ctx, yaml)
		defer stop()

		require.Equal(t, config.WebModeLocal, daemon.WebMode())
		require.NotEqual(t, daemon.Addr(), daemon.WebAddr())

		_, primaryPort, err := net.SplitHostPort(daemon.Addr())
		require.NoError(t, err)
		_, webPort, err := net.SplitHostPort(daemon.WebAddr())
		require.NoError(t, err)
		webURL := "http://" + daemon.WebAddr()
		client := newTestHTTPClient(t)

		// Act and Assert valid loopback Host/Origin succeed on the dedicated listener.
		okResp := doHTTPRequest(t, ctx, client, http.MethodGet, webURL+webTasksPath, "localhost:"+webPort,
			http.Header{"Origin": {"http://localhost:" + webPort}})
		defer closeBody(t, okResp)
		require.Equal(t, http.StatusOK, okResp.StatusCode)

		// Act and Assert non-loopback or wrong-port Host/Origin are rejected with 403.
		assertForbiddenAuthorities(t, ctx, client, webURL, []authorityCase{
			{host: "192.168.1.42:" + webPort, origin: ""},
			{host: "127.0.0.1:" + primaryPort, origin: ""},
			{host: "127.0.0.1:" + webPort, origin: "http://evil.example:" + webPort},
			{host: "127.0.0.1:" + webPort, origin: "http://127.0.0.1:" + primaryPort},
		})

		// Act and Assert non-web daemon routes return 404 on the dedicated web listener.
		for _, tc := range []struct {
			method string
			path   string
		}{
			{method: http.MethodPost, path: "/mcp"},
			{method: http.MethodPost, path: "/api/v1/hooks/session-start"},
			{method: http.MethodGet, path: "/api/v1/agents"},
			{method: http.MethodGet, path: "/health"},
		} {
			resp := doHTTPRequest(t, ctx, client, tc.method, webURL+tc.path, "", nil)
			closeBody(t, resp)
			require.Equal(t, http.StatusNotFound, resp.StatusCode, "%s %s", tc.method, tc.path)
		}
	})

	t.Run("ipv6", func(t *testing.T) {
		t.Parallel()

		// Probe host IPv6 loopback support before starting the daemon.
		probe, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp6", "[::1]:0")
		if err != nil {
			t.Skipf("host does not support IPv6 loopback bind: %v", err)
		}
		require.NoError(t, probe.Close())

		// Arrange a daemon with a dedicated ephemeral IPv6 loopback web listener.
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		const yaml = "server:\n  port: 0\n  state_dir: state\n  web:\n    host: \"::1\"\n    port: 0\n"
		daemon, stop := startWebMonitorDaemon(t, ctx, yaml)
		defer stop()

		require.Equal(t, config.WebModeLocal, daemon.WebMode())
		require.True(t, strings.HasPrefix(daemon.WebAddr(), "[::1]:"), "unexpected web addr %q", daemon.WebAddr())

		_, primaryPort, err := net.SplitHostPort(daemon.Addr())
		require.NoError(t, err)
		_, webPort, err := net.SplitHostPort(daemon.WebAddr())
		require.NoError(t, err)
		webURL := "http://" + daemon.WebAddr()
		client := newTestHTTPClient(t)

		// Act and Assert bracketed IPv6 Host and Origin succeed.
		okResp := doHTTPRequest(t, ctx, client, http.MethodGet, webURL+webTasksPath, "[::1]:"+webPort,
			http.Header{"Origin": {"http://[::1]:" + webPort}})
		defer closeBody(t, okResp)
		require.Equal(t, http.StatusOK, okResp.StatusCode)

		// Act and Assert non-loopback or wrong-port IPv6 Host/Origin are rejected with 403.
		assertForbiddenAuthorities(t, ctx, client, webURL, []authorityCase{
			{host: "evil.example:" + webPort, origin: ""},
			{host: "[::1]:" + primaryPort, origin: ""},
			{host: "[::1]:" + webPort, origin: "http://evil.example:" + webPort},
			{host: "[::1]:" + webPort, origin: "http://[::1]:" + primaryPort},
		})

		// Act and Assert non-web routes return 404 on the dedicated IPv6 listener.
		for _, tc := range []struct {
			method string
			path   string
		}{
			{method: http.MethodPost, path: "/mcp"},
			{method: http.MethodPost, path: "/api/v1/hooks/session-start"},
			{method: http.MethodGet, path: "/api/v1/agents"},
		} {
			resp := doHTTPRequest(t, ctx, client, tc.method, webURL+tc.path, "[::1]:"+webPort, nil)
			closeBody(t, resp)
			require.Equal(t, http.StatusNotFound, resp.StatusCode, "%s %s", tc.method, tc.path)
		}
	})
}

// TestWebMonitorOptInLANListenerIsolation verifies SCN.07 LAN access, CSRF checks, 404 isolation, and loopback parity.
func TestWebMonitorOptInLANListenerIsolation(t *testing.T) {
	t.Parallel()

	// Arrange a daemon in LAN mode with one durable project and session seeded in SQLite.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const yaml = "server:\n  port: 0\n  state_dir: state\n  web:\n    host: 0.0.0.0\n    port: 0\n"
	daemon, stop := startWebMonitorDaemon(t, ctx, yaml)
	defer stop()

	require.Equal(t, config.WebModeLAN, daemon.WebMode())
	require.NotEqual(t, daemon.Addr(), daemon.WebAddr())

	projectDir := t.TempDir()
	sessionID := createReloadHistory(t, ctx, daemon, projectDir)

	_, webPort, err := net.SplitHostPort(daemon.WebAddr())
	require.NoError(t, err)
	lanDialBase := "http://" + net.JoinHostPort(config.Loopback, webPort)
	lanHost := net.JoinHostPort("192.168.1.42", webPort)
	client := newTestHTTPClient(t)

	// Act and Assert Web UI, Web APIs, SSE stream, and safe/same-origin reload succeed with a LAN Host header.
	rootResp := doHTTPRequest(t, ctx, client, http.MethodGet, lanDialBase+"/", lanHost, nil)
	defer closeBody(t, rootResp)
	require.Equal(t, http.StatusOK, rootResp.StatusCode)

	// Act through the dedicated listener’s generated task routes.
	projectKey := projectid.Key("", projectDir)
	tasksURL := lanDialBase + webTasksPath
	taskList := doHTTPRequest(
		t,
		ctx,
		client,
		http.MethodGet,
		tasksURL+"?project_sort=name&project="+projectKey,
		lanHost,
		nil,
	)
	var page webapi.WebTasksResponse
	require.NoError(t, json.UnmarshalRead(taskList.Body, &page))
	closeBody(t, taskList)

	// Assert the same direct link works independently of navigation and external work grants no web controls.
	require.Len(t, page.Tasks, 1)
	require.Equal(t, projectKey, page.Tasks[0].GroupKey)
	require.Equal(t, webapi.WebTaskKindExternal, page.Tasks[0].Task.Kind)
	require.Equal(t, 1, page.Tasks[0].Task.ActiveCount)
	require.Equal(t, projectDir, *page.Tasks[0].Task.PhysicalCwd)
	taskURL := tasksURL + "/" + page.Tasks[0].Task.Id
	taskResp := doHTTPRequest(t, ctx, client, http.MethodGet, taskURL+"?limit=1", lanHost, nil)
	var snapshot webapi.WebTaskResponse
	require.NoError(t, json.UnmarshalRead(taskResp.Body, &snapshot))
	closeBody(t, taskResp)
	require.Len(t, snapshot.Sessions, 1)
	require.Equal(t, sessionID, snapshot.Sessions[0].Id)
	require.Equal(t, snapshot.Task.Id, snapshot.Sessions[0].RootOrchestratorId)
	require.Nil(t, snapshot.Chat)
	// Act through the same listener using an observed origin, then select its actual session.
	rootChanges := doHTTPRequest(t, ctx, client, http.MethodGet, taskURL+"/changes", lanHost, nil)
	require.Equal(t, http.StatusUnprocessableEntity, rootChanges.StatusCode)
	var unavailable webapi.WebReviewError
	require.NoError(t, json.UnmarshalRead(rootChanges.Body, &unavailable))
	closeBody(t, rootChanges)
	// Assert an inferred directory grants no access, but its member can still be selected.
	require.Equal(t, webapi.WebReviewErrorCodeUnknownDirectory, unavailable.Code)
	require.Len(t, *unavailable.Workspaces, 1)
	require.Nil(t, (*unavailable.Workspaces)[0].SessionId)
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "member.txt"), []byte("member"), 0o600))
	member := doHTTPRequest(t, ctx, client, http.MethodGet, taskURL+"/mentions?session_id="+sessionID, lanHost, nil)
	require.Equal(t, http.StatusOK, member.StatusCode)
	var suggestions webapi.WebMentions
	require.NoError(t, json.UnmarshalRead(member.Body, &suggestions))
	closeBody(t, member)
	require.Equal(t, projectDir, suggestions.BasePath)
	require.Len(t, suggestions.Items, 1)
	require.Equal(t, filepath.Join(projectDir, "member.txt"), suggestions.Items[0].AbsPath)
	// Act on the observed task without an explicit session.
	tree := doHTTPRequest(t, ctx, client, http.MethodGet, taskURL+"/files/tree", lanHost, nil)
	// Assert an observed directory cannot become a registered Project scope.
	var browserError webapi.WebFileBrowserError
	require.Equal(t, http.StatusUnprocessableEntity, tree.StatusCode)
	require.NoError(t, json.UnmarshalRead(tree.Body, &browserError))
	closeBody(t, tree)
	require.Equal(t, webapi.WebFileBrowserErrorNoWorkingDirectory, browserError.Code)

	// Act with a valid managed command against an external task on the trusted LAN.
	media, body := upload.Body(t, map[string]string{"operation_id": "external", "text": "ignored"})
	send, err := http.NewRequestWithContext(ctx, http.MethodPost, taskURL+"/messages", body)
	require.NoError(t, err)
	send.Host = lanHost
	send.Header.Set("Content-Type", media)
	blocked, err := client.Do(send)
	require.NoError(t, err)
	closeBody(t, blocked)
	// Assert the command reaches the web handler but cannot control an observed owner.
	require.Equal(t, http.StatusConflict, blocked.StatusCode)
	// Act on the actual Stop preview route for both the external owner and its live delegate.
	for _, suffix := range []string{"", "?session_id=" + sessionID} {
		denied := doHTTPRequest(t, ctx, client, http.MethodGet, taskURL+"/stop-scope"+suffix, lanHost, nil)
		// Assert a typed refusal from Workbench, not just a missing route on the LAN mux.
		var detail webapi.WebCommandError
		require.Equal(t, http.StatusNotFound, denied.StatusCode)
		require.NoError(t, json.UnmarshalRead(denied.Body, &detail))
		closeBody(t, denied)
		require.NotEmpty(t, detail.Error)
	}
	// Assert there are no task-local Stop aliases.
	for _, path := range []string{taskURL + "/stops", tasksURL + "/" + sessionID + "/stops"} {
		denied := doHTTPRequest(t, ctx, client, http.MethodPost, path, lanHost, nil)
		closeBody(t, denied)
		require.Equal(t, http.StatusNotFound, denied.StatusCode)
	}

	// Act and assert invalid filters and page bounds never silently select a different page.
	for _, suffix := range []string{
		"?project_sort=other", "?limit=0", "?offset=-1", "/missing?before=0", "/missing?limit=201",
	} {
		invalid := doHTTPRequest(t, ctx, client, http.MethodGet, tasksURL+suffix, lanHost, nil)
		closeBody(t, invalid)
		require.Equal(t, http.StatusBadRequest, invalid.StatusCode, suffix)
	}
	missing := doHTTPRequest(t, ctx, client, http.MethodGet, tasksURL+"/missing", lanHost, nil)
	closeBody(t, missing)
	require.Equal(t, http.StatusNotFound, missing.StatusCode)

	detailResp := doHTTPRequest(
		t, ctx, client, http.MethodGet, lanDialBase+"/api/v1/sessions/"+sessionID, lanHost, nil,
	)
	defer closeBody(t, detailResp)
	require.Equal(t, http.StatusOK, detailResp.StatusCode)
	var detail webapi.SessionDetailResponse
	require.NoError(t, json.UnmarshalRead(detailResp.Body, &detail))
	require.Equal(t, sessionID, detail.Session.Id)

	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	streamResp, reader := openSSEStream(t, streamCtx, lanDialBase+"/api/v1/web/stream", lanHost, nil)
	defer func() {
		cancelStream()
		_ = streamResp.Body.Close()
	}()
	require.Equal(t, http.StatusOK, streamResp.StatusCode)
	requireSSEConnected(t, reader)

	for _, headers := range []http.Header{
		nil,
		{"Origin": {"http://" + lanHost}},
	} {
		reloadResp := doHTTPRequest(t, ctx, client, http.MethodPost, lanDialBase+"/api/v1/reload", lanHost, headers)
		var result webapi.ReloadResult
		decodeErr := json.UnmarshalRead(reloadResp.Body, &result)
		closeBody(t, reloadResp)
		require.Equal(t, http.StatusOK, reloadResp.StatusCode)
		require.NoError(t, decodeErr)
		require.True(t, bool(result.Applied))
	}

	// Act and Assert cross-site browser POSTs to /api/v1/reload are rejected with 403 by CrossOriginProtection.
	for _, headers := range []http.Header{
		{"Sec-Fetch-Site": {"cross-site"}, "Origin": {"http://evil.example"}},
		{"Origin": {"http://evil.example"}},
	} {
		denied := doHTTPRequest(t, ctx, client, http.MethodPost, lanDialBase+"/api/v1/reload", lanHost, headers)
		closeBody(t, denied)
		require.Equal(t, http.StatusForbidden, denied.StatusCode)
	}

	// Act and Assert non-web daemon routes are fail-closed with 404 on the LAN listener.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/mcp"},
		{method: http.MethodPost, path: "/mcp"},
		{method: http.MethodPost, path: "/api/v1/hooks/session-start"},
		{method: http.MethodPost, path: "/api/v1/hooks/restore"},
		{method: http.MethodGet, path: "/api/v1/agents"},
		{method: http.MethodGet, path: "/api/v1/sessions"},
		{method: http.MethodGet, path: "/api/v1/workflow-runs"},
		{method: http.MethodGet, path: "/api/v1/workflow-errors"},
		{method: http.MethodGet, path: "/health"},
	} {
		resp := doHTTPRequest(t, ctx, client, tc.method, lanDialBase+tc.path, lanHost, nil)
		closeBody(t, resp)
		require.Equal(t, http.StatusNotFound, resp.StatusCode, "%s %s", tc.method, tc.path)
	}

	// Act and Assert the primary loopback listener still serves MCP, hooks, Operator APIs, and Web UI.
	loopbackBase := "http://" + daemon.Addr()
	for _, path := range []string{"/health", "/api/v1/agents", "/api/v1/sessions", "/", webTasksPath} {
		resp := doHTTPRequest(t, ctx, client, http.MethodGet, loopbackBase+path, "", nil)
		closeBody(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, "GET %s", path)
	}
	hookMethodResp := doHTTPRequest(t, ctx, client, http.MethodGet, loopbackBase+"/api/v1/hooks/session-start", "", nil)
	closeBody(t, hookMethodResp)
	require.Equal(t, http.StatusMethodNotAllowed, hookMethodResp.StatusCode)
	require.Equal(t, http.MethodPost, hookMethodResp.Header.Get("Allow"))

	mcpSession := connectTestMCP(t, ctx, loopbackBase+mcpwire.Path)
	require.NoError(t, mcpSession.Close())
}

// TestWebMonitorLiveSSEUpdatesAndReconnect verifies SCN.05 and SCN.09 live SSE delivery and Last-Event-ID resume.
func TestWebMonitorLiveSSEUpdatesAndReconnect(t *testing.T) {
	t.Parallel()

	// Arrange a live daemon configured with a fast fake pi_rpc CLI and a real MCP client.
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	bin := writeFakePiCLI(t, t.TempDir())
	workDir := t.TempDir()
	flows := t.TempDir()
	const definition = "description: Audit\nstages: [{id: work, initial: true, final: true, goal: Review, prompt: Check}]"
	for _, name := range []string{"audit.yml", "review.yml"} {
		require.NoError(t, os.WriteFile(filepath.Join(flows, name), []byte(definition), 0o600))
	}
	yaml := fmt.Sprintf(`workflows_dir: %q
server:
  port: 0
  state_dir: state
backends:
  fake-pi:
    type: pi
    bin: %q
agents:
  worker:
    backend: fake-pi
    description: Test worker
  auditor:
    backend: fake-pi
    description: Assigned worker
    workflows: [audit]
    initial_workflow: audit
`, flows, bin)
	daemon, stop := startWebMonitorDaemon(t, ctx, yaml)
	defer stop()

	baseURL := "http://" + daemon.Addr()
	mcpSession := connectTestMCP(t, ctx, baseURL+mcpwire.Path)
	defer func() { _ = mcpSession.Close() }()

	// Act by initializing the external orchestrator via MCP.
	initOut := callMCPTool(t, ctx, mcpSession, "init", map[string]any{})
	token, ok := initOut["orchestrator_token"].(string)
	require.True(t, ok)
	require.NotEmpty(t, token)

	// Assert registration alone is not work.
	client, err := operator.NewClientWithResponses(baseURL)
	require.NoError(t, err)
	empty, err := client.GetTasksWithResponse(ctx, &operator.GetTasksParams{})
	require.NoError(t, err)
	require.NotNil(t, empty.JSON200)
	require.Zero(t, empty.JSON200.Total)
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	require.Equal(t, new(filepath.Clean(home)), empty.JSON200.HomePath)

	// Act while watching only the fleet, before any delegation.
	fleetCtx, cancelFleet := context.WithCancel(ctx)
	defer cancelFleet()
	resp, reader := openSSEStream(t, fleetCtx, baseURL+"/api/v1/web/stream", "", nil)
	defer func() { _ = resp.Body.Close() }()
	requireSSEConnected(t, reader)

	// Assert the fleet-only handoff announces the daemon without a replay cursor or task confirmation.
	opening := readSSEFrame(t, reader)
	require.Equal(t, "stream_synced", opening.event)
	require.Empty(t, opening.id)
	var sync operator.WebStreamSynced
	require.NoError(t, json.Unmarshal([]byte(opening.data), &sync))
	require.NotEmpty(t, sync.BootId)
	require.Nil(t, sync.TaskSynced)

	// Act by activating the first workflow after the handoff.
	run := callMCPTool(t, ctx, mcpSession, "workflow_activate", map[string]any{
		"orchestrator_token": token, "workflow_id": "audit", "cwd": workDir, "description": "Standalone plan",
	})

	// Assert standalone activation wakes the browser and exposes only observed work.
	fleetChanged := readSSEFrame(t, reader)
	require.Equal(t, "fleet_changed", fleetChanged.event)
	require.Empty(t, fleetChanged.id)
	require.JSONEq(t, `{}`, fleetChanged.data)
	cancelFleet()
	before, err := client.GetTaskWithResponse(ctx, "orch-1", &operator.GetTaskParams{})
	require.NoError(t, err)
	require.NotNil(t, before.JSON200)
	require.Equal(t, operator.WebTaskKindExternal, before.JSON200.Task.Kind)
	require.Equal(t, "Standalone plan", before.JSON200.Task.Title)
	require.Equal(t, workDir, *before.JSON200.Task.PhysicalCwd)
	require.Empty(t, before.JSON200.Sessions)
	require.Len(t, before.JSON200.Timeline, 1)
	require.Equal(t, run["run_id"], before.JSON200.Timeline[0].Workflow.RunId)
	require.Equal(t, before.JSON200.Cursor, before.JSON200.Timeline[0].Cursor)

	// Arrange a task subscription before any action, starting after the standalone activation.
	taskStream, taskReader := openSSEStream(t, ctx, baseURL+"/api/v1/web/stream?task=orch-1", "",
		http.Header{"Last-Event-ID": {fmt.Sprint(before.JSON200.Cursor)}})
	defer func() { _ = taskStream.Body.Close() }()
	requireSSEConnected(t, taskReader)

	// Act by replacing the run and starting a delegate under that same owner.
	next := callMCPTool(t, ctx, mcpSession, "workflow_activate", map[string]any{
		"orchestrator_token": token, "workflow_id": "review", "run_id": run["run_id"], "revision": 1,
	})
	startOut := callMCPTool(t, ctx, mcpSession, "subagent_start", map[string]any{
		"orchestrator_token": token,
		"subagent":           "worker",
		"prompt":             "first prompt",
		"cwd":                workDir,
		"description":        "SSE live test",
	})
	sessionID, ok := startOut["session_id"].(string)
	require.True(t, ok)
	require.NotEmpty(t, sessionID)

	_ = callMCPTool(t, ctx, mcpSession, "subagent_wait", map[string]any{
		"orchestrator_token": token,
		"session_ids":        []string{sessionID},
	})

	// Assert the child settlement has its own cursor and never finishes the external workflow.
	after, err := client.GetTaskWithResponse(ctx, "orch-1", &operator.GetTaskParams{})
	require.NoError(t, err)
	require.NotNil(t, after.JSON200)
	require.Len(t, after.JSON200.Sessions, 1)
	require.Zero(t, after.JSON200.Task.ActiveCount)
	require.Equal(t, "active", string(after.JSON200.Task.Workflow.Status))
	require.Equal(t, next["run_id"], after.JSON200.Task.Workflow.RunId)
	timeline := after.JSON200.Timeline
	require.GreaterOrEqual(t, len(timeline), 5)
	require.Equal(t, "replace", string(timeline[1].Workflow.Kind))
	require.Equal(t, next["run_id"], timeline[2].Workflow.RunId)
	require.Equal(t, after.JSON200.Sessions[0].Id, *timeline[3].SessionId)
	// Assert the start is represented once, with the wait at its invocation
	// position whether it began before or after the child settled.
	require.Len(t, timeline, 6)
	require.Equal(t, "tool_call", timeline[3].Kind)
	var settlement int64
	for _, item := range timeline[3:] {
		if item.Outcome != nil {
			require.Equal(t, "completed", string(*item.Outcome))
			settlement = item.Cursor
		}
	}
	require.Positive(t, settlement)
	checkActionReplay(t, ctx, client, taskReader, after.JSON200)

	// Act by reading the unfiltered outcome summary after the delegation settles.
	outcomes, err := client.GetTaskOutcomesWithResponse(ctx)
	// Assert delegate success advances checkout freshness without alerting the operator.
	require.NoError(t, err)
	require.NotNil(t, outcomes.JSON200)
	require.Len(t, outcomes.JSON200.Outcomes, 1)
	require.Equal(t, settlement, outcomes.JSON200.Outcomes[0].Cursor)
	require.Zero(t, outcomes.JSON200.Outcomes[0].AttentionCursor)
	require.Nil(t, outcomes.JSON200.Outcomes[0].FailureCursor)
	require.Nil(t, outcomes.JSON200.Outcomes[0].AlertCursor)

	// Act through the owning external MCP client, not the web listener.
	callMCPTool(t, ctx, mcpSession, "workflow_exit", map[string]any{
		"orchestrator_token": token, "run_id": next["run_id"], "revision": 1, "reason": "review finished",
	})
	closed, err := client.GetTaskWithResponse(ctx, "orch-1", &operator.GetTaskParams{})

	// Assert the external root exit advances both checkout freshness and attention without changing session history.
	require.NoError(t, err)
	require.NotNil(t, closed.JSON200)
	require.Equal(t, "exited", string(closed.JSON200.Task.Workflow.Status))
	require.Greater(t, closed.JSON200.Cursor, after.JSON200.Cursor)
	outcomes, err = client.GetTaskOutcomesWithResponse(ctx)
	require.NoError(t, err)
	require.Equal(t, closed.JSON200.Cursor, outcomes.JSON200.Outcomes[0].Cursor)
	require.Equal(t, closed.JSON200.Cursor, outcomes.JSON200.Outcomes[0].AttentionCursor)
	require.Equal(t, new(closed.JSON200.Cursor), outcomes.JSON200.Outcomes[0].AlertCursor)

	// Act by opening the unified SSE stream for the session from after_seq=0.
	streamCtx1, cancelStream1 := context.WithCancel(ctx)
	streamURL := baseURL + "/api/v1/web/stream?session=" + sessionID + "&after_seq=0"
	resp1, reader1 := openSSEStream(t, streamCtx1, streamURL, "", nil)
	defer func() {
		cancelStream1()
		_ = resp1.Body.Close()
	}()
	require.Equal(t, http.StatusOK, resp1.StatusCode)
	requireSSEConnected(t, reader1)

	// Assert catch-up transcript_patches (with id:) arrive before the initial session_updated (without id:).
	var turn1LastSeq int64
	var sawInitialSummary bool
	for !sawInitialSummary {
		frame := readSSEFrame(t, reader1)
		switch frame.event {
		case "transcript_patches":
			seq := parsePatchSeq(t, frame)
			require.Greater(t, seq, turn1LastSeq)
			turn1LastSeq = seq
		case "session_updated":
			require.Empty(t, frame.id)
			sawInitialSummary = true
		}
	}
	require.Positive(t, turn1LastSeq)

	// Act by sending turn 2 while the SSE stream is open and waiting for completion.
	_ = callMCPTool(t, ctx, mcpSession, "subagent_send", map[string]any{
		"orchestrator_token": token,
		"session_id":         sessionID,
		"message":            "second prompt",
	})
	_ = callMCPTool(t, ctx, mcpSession, "subagent_wait", map[string]any{
		"orchestrator_token": token,
		"session_ids":        []string{sessionID},
	})

	// Assert live transcript_patches (with id:), fleet_changed (without id:), and session_updated (without id:) arrive.
	turn2LastSeq := turn1LastSeq
	var sawTurn2Patch, sawFleetChanged, sawLiveSessionUpdated bool
	for !(sawTurn2Patch && sawFleetChanged && sawLiveSessionUpdated) {
		frame := readSSEFrame(t, reader1)
		switch frame.event {
		case "transcript_patches":
			seq := parsePatchSeq(t, frame)
			require.Greater(t, seq, turn2LastSeq)
			turn2LastSeq = seq
			sawTurn2Patch = true
		case "fleet_changed":
			require.Empty(t, frame.id)
			sawFleetChanged = true
		case "session_updated":
			require.Empty(t, frame.id)
			sawLiveSessionUpdated = true
		}
	}
	cancelStream1()
	_ = resp1.Body.Close()

	// Act by reloading the session after the follow-up settled.
	detail, err := client.GetSessionDetailWithResponse(ctx, sessionID, nil)
	require.NoError(t, err)
	require.NotNil(t, detail.JSON200)
	// Assert each prompt and result retain their order and original entry references.
	var prompts []string
	var previous int64
	for _, item := range detail.JSON200.History {
		require.GreaterOrEqual(t, item.Cursor, previous)
		previous = item.Cursor
		if item.Entry != nil {
			entry := item.Entry
			if entry.Kind == operator.TranscriptEntryPrompt {
				prompts = append(prompts, *entry.Text)
			}
		}
		if item.Entry == nil {
			require.Nil(t, item.Outcome, "completed own markers are suppressed")
		}
	}
	require.Equal(t, []string{"first prompt", "second prompt"}, prompts)
	require.GreaterOrEqual(t, detail.JSON200.Cursor, previous)
	// Act by reloading the parent after the same delegate completed twice.
	second, err := client.GetTaskWithResponse(ctx, "orch-1", &operator.GetTaskParams{})
	require.NoError(t, err)
	require.NotNil(t, second.JSON200)
	// Assert a send points to the new prompt, not the original start or a duplicate session.
	require.Len(t, second.JSON200.Sessions, 1)
	var sends int
	var finished []int64
	for _, item := range second.JSON200.Timeline {
		if child := item.ChildSettlement; child != nil {
			require.Equal(t, operator.WebSessionOutcomeCompleted, child.Outcome)
			finished = append(finished, child.PromptNumber)
		}
		if item.Action != nil && item.Action.Tool == operator.SubagentSend {
			sends++
			require.Equal(t, sessionID, *item.Action.TargetId)
			require.EqualValues(t, 2, *item.Action.TargetPrompt)
			require.Greater(t, *item.Action.TargetSeq, turn1LastSeq)
		}
	}
	require.Equal(t, 1, sends)
	require.Equal(t, []int64{1, 2}, finished)

	// Act by committing turn 3 while disconnected, then reconnecting with Last-Event-ID.
	_ = callMCPTool(t, ctx, mcpSession, "subagent_send", map[string]any{
		"orchestrator_token": token,
		"session_id":         sessionID,
		"message":            "third prompt",
	})
	_ = callMCPTool(t, ctx, mcpSession, "subagent_wait", map[string]any{
		"orchestrator_token": token,
		"session_ids":        []string{sessionID},
	})

	streamCtx2, cancelStream2 := context.WithCancel(ctx)
	defer cancelStream2()
	reconnectURL := baseURL + "/api/v1/web/stream?session=" + sessionID
	resp2, reader2 := openSSEStream(t, streamCtx2, reconnectURL, "", http.Header{
		"Last-Event-ID": {strconv.FormatInt(turn2LastSeq, 10)},
	})
	defer func() {
		cancelStream2()
		_ = resp2.Body.Close()
	}()
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	requireSSEConnected(t, reader2)

	// Assert reconnect delivers only new transcript_patches with seq > turn2LastSeq (zero duplicates) and session_updated.
	prevSeq := turn2LastSeq
	var reconnectPatches int
	var sawReconnectSummary bool
	for !sawReconnectSummary {
		frame := readSSEFrame(t, reader2)
		switch frame.event {
		case "transcript_patches":
			seq := parsePatchSeq(t, frame)
			require.Greater(t, seq, prevSeq)
			prevSeq = seq
			reconnectPatches++
		case "session_updated":
			require.Empty(t, frame.id)
			sawReconnectSummary = true
		}
	}
	require.Positive(t, reconnectPatches)

	// Act by assigning a workflow in another session on the same task.
	auditor := callMCPTool(t, ctx, mcpSession, "subagent_start", map[string]any{
		"orchestrator_token": token, "subagent": "auditor", "prompt": "review",
		"cwd": workDir, "description": "Workflow history",
	})
	auditorID, ok := auditor["session_id"].(string)
	require.True(t, ok)
	_ = callMCPTool(t, ctx, mcpSession, "subagent_wait", map[string]any{
		"orchestrator_token": token, "session_ids": []string{auditorID},
	})
	// Assert the root stream excludes the child's workflow through the known root wait return.
	for {
		event := nextTaskActivity(t, taskReader)
		if event.Workflow != nil {
			require.Nil(t, event.SessionId)
		}
		if a := event.Action; a != nil && a.Tool == "subagent_wait" && a.Returned != nil &&
			len(a.Targets) == 1 && a.Targets[0].SessionId != nil && *a.Targets[0].SessionId == auditorID {
			break
		}
	}
	// Assert the owner session emits and persists the workflow at its own position.
	direct, directReader := openSSEStream(t, ctx, baseURL+"/api/v1/web/stream?session="+auditorID, "", nil)
	defer func() { _ = direct.Body.Close() }()
	requireSSEConnected(t, directReader)
	var observed *operator.WorkflowEvent
	for observed == nil {
		frame := readSSEFrame(t, directReader)
		if frame.event != "transcript_patches" {
			continue
		}
		var patch operator.WebStreamTranscriptPatches
		require.NoError(t, json.Unmarshal([]byte(frame.data), &patch))
		for _, item := range patch.Patches {
			if item.Entry.Workflow != nil && item.Entry.Workflow.WorkflowId == "audit" {
				observed = item.Entry.Workflow
				break
			}
		}
	}
	reloaded, err := client.GetSessionDetailWithResponse(ctx, auditorID, nil)
	require.NoError(t, err)
	require.NotNil(t, reloaded.JSON200)
	var assigned bool
	for _, row := range reloaded.JSON200.History {
		if row.Entry != nil && row.Entry.Workflow != nil && row.Entry.Workflow.RunId == observed.RunId {
			require.Equal(t, observed.Revision, row.Entry.Workflow.Revision)
			assigned = true
		}
	}
	require.True(t, assigned)
	root, err := client.GetTaskWithResponse(ctx, "orch-1", &operator.GetTaskParams{})
	require.NoError(t, err)
	require.NotNil(t, root.JSON200)
	for _, row := range root.JSON200.Timeline {
		if row.Workflow != nil {
			require.NotEqual(t, observed.RunId, row.Workflow.RunId)
		}
	}
	require.True(t, slices.ContainsFunc(root.JSON200.Workflows, func(run operator.WebTaskWorkflow) bool {
		return run.RunId == observed.RunId
	}))
}

// TestWebMonitorConcurrentShutdownWithActiveSSEClients verifies dual listeners drain concurrently with SSE clients.
func TestWebMonitorConcurrentShutdownWithActiveSSEClients(t *testing.T) {
	t.Parallel()

	t.Run("graceful cancel with active SSE clients on both listeners", func(t *testing.T) {
		t.Parallel()

		// Arrange a dual-listener daemon with active SSE streams open on both primary and dedicated web listeners.
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		const yaml = "server:\n  port: 0\n  state_dir: state\n  web:\n    host: 127.0.0.1\n    port: 0\n"
		daemon, serveDone, cancelServe := serveWebMonitorDaemon(t, ctx, prepareWebMonitorConfig(t, yaml))
		drained := false
		defer func() {
			cancelServe()
			if !drained {
				select {
				case <-serveDone:
				case <-ctx.Done():
				}
			}
		}()

		primaryResp, primaryReader := openSSEStream(t, ctx, "http://"+daemon.Addr()+"/api/v1/web/stream", "", nil)
		defer func() { _ = primaryResp.Body.Close() }()
		require.Equal(t, http.StatusOK, primaryResp.StatusCode)
		requireSSEConnected(t, primaryReader)

		webResp, webReader := openSSEStream(t, ctx, "http://"+daemon.WebAddr()+"/api/v1/web/stream", "", nil)
		defer func() { _ = webResp.Body.Close() }()
		require.Equal(t, http.StatusOK, webResp.StatusCode)
		requireSSEConnected(t, webReader)

		// Act by canceling Serve(ctx) while both SSE connections remain open.
		started := time.Now()
		cancelServe()

		// Assert Serve drains both servers cleanly well inside the 5s shutdown budget.
		select {
		case err := <-serveDone:
			drained = true
			require.NoError(t, err)
			require.Less(t, time.Since(started), shutdownTimeout)
		case <-ctx.Done():
			t.Fatal("daemon Serve did not return before deadline")
		}
	})

	t.Run("unexpected web listener failure shuts down both listeners", func(t *testing.T) {
		t.Parallel()

		// Arrange a running dual-listener daemon.
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		const yaml = "server:\n  port: 0\n  state_dir: state\n  web:\n    host: 127.0.0.1\n    port: 0\n"
		daemon, serveDone, cancelServe := serveWebMonitorDaemon(t, ctx, prepareWebMonitorConfig(t, yaml))
		defer cancelServe()

		// Wait until the dedicated web listener is actively serving requests before forcing its socket closed.
		client := newTestHTTPClient(t)
		resp := doHTTPRequest(t, ctx, client, http.MethodGet, "http://"+daemon.WebAddr()+webTasksPath, "", nil)
		closeBody(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode)

		// Act by closing the dedicated web listener unexpectedly.
		require.NoError(t, daemon.webListener.Close())

		// Assert Serve detects the listener exit, shuts down the primary listener too, and returns the failure.
		select {
		case err := <-serveDone:
			require.Error(t, err)
		case <-ctx.Done():
			t.Fatal("daemon Serve did not exit after web listener failure")
		}
	})
}

type authorityCase struct {
	host   string
	origin string
}

func newTestHTTPClient(t *testing.T) *http.Client {
	t.Helper()
	client := &http.Client{
		Transport:     nil,
		CheckRedirect: nil,
		Jar:           nil,
		Timeout:       15 * time.Second,
	}
	t.Cleanup(client.CloseIdleConnections)
	return client
}

func assertForbiddenAuthorities(
	t *testing.T,
	ctx context.Context,
	client *http.Client,
	webURL string,
	cases []authorityCase,
) {
	t.Helper()
	for _, tc := range cases {
		headers := http.Header{}
		if tc.origin != "" {
			headers.Set("Origin", tc.origin)
		}
		resp := doHTTPRequest(t, ctx, client, http.MethodGet, webURL+webTasksPath, tc.host, headers)
		closeBody(t, resp)
		require.Equal(t, http.StatusForbidden, resp.StatusCode, "host=%s origin=%s", tc.host, tc.origin)
	}
}

type sseFrame struct {
	id    string
	event string
	data  string
}

// startWebMonitorDaemon prepares fresh state and launches the web monitor daemon.
func startWebMonitorDaemon(t *testing.T, ctx context.Context, yaml string) (*Service, func()) {
	t.Helper()
	return startConfiguredWebMonitorDaemon(t, ctx, prepareWebMonitorConfig(t, yaml))
}

// startConfiguredWebMonitorDaemon starts a daemon using previously prepared state.
func startConfiguredWebMonitorDaemon(t *testing.T, ctx context.Context, path string) (*Service, func()) {
	t.Helper()
	daemon, serveDone, cancelServe := serveWebMonitorDaemon(t, ctx, path)
	stop := func() {
		cancelServe()
		select {
		case err := <-serveDone:
			require.NoError(t, err)
		case <-time.After(shutdownTimeout + time.Second):
			t.Fatal("daemon did not shut down cleanly")
		}
	}
	return daemon, stop
}

// prepareWebMonitorConfig seeds the state directory once, before any daemon starts.
func prepareWebMonitorConfig(t *testing.T, yaml string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "subfleet.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	stateSeed.Copy(t, cfg.StateDir)
	return path
}

// serveWebMonitorDaemon loads the config for each run without replacing existing state.
func serveWebMonitorDaemon(
	t *testing.T,
	ctx context.Context,
	path string,
) (*Service, <-chan error, context.CancelFunc) {
	t.Helper()
	load := func() (config.Config, error) { return LoadConfig(path) }
	cfg, err := load()
	require.NoError(t, err)
	daemon, err := New(ctx, cfg, load, new(slog.LevelVar), "test")
	require.NoError(t, err)

	serveCtx, cancelServe := context.WithCancel(ctx)
	serveDone := make(chan error, 1)
	go func() { serveDone <- daemon.Serve(serveCtx) }()
	return daemon, serveDone, cancelServe
}

func closeBody(t *testing.T, resp *http.Response) {
	t.Helper()
	_, _ = io.Copy(io.Discard, resp.Body)
	require.NoError(t, resp.Body.Close())
}

func doHTTPRequest(
	t *testing.T,
	ctx context.Context,
	client *http.Client,
	method, targetURL, host string,
	headers http.Header,
) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, targetURL, nil)
	require.NoError(t, err)
	if host != "" {
		req.Host = host
	}
	for k, vals := range headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	resp, err := client.Do(req)
	require.NoError(t, err)
	return resp
}

func openSSEStream(
	t *testing.T,
	ctx context.Context,
	targetURL, host string,
	headers http.Header,
) (*http.Response, *bufio.Reader) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	require.NoError(t, err)
	req.Header.Set("Accept", "text/event-stream")
	if host != "" {
		req.Host = host
	}
	for k, vals := range headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	resp, err := (&http.Client{}).Do(req)
	require.NoError(t, err)
	return resp, bufio.NewReader(resp.Body)
}

func requireSSEConnected(t *testing.T, reader *bufio.Reader) {
	t.Helper()
	line, err := reader.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, ": connected\n", line)
	blank, err := reader.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "\n", blank)
}

func readSSEFrame(t *testing.T, reader *bufio.Reader) sseFrame {
	t.Helper()
	for {
		var frame sseFrame
		var dataLines []string
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				if errors.Is(err, io.EOF) {
					t.Fatalf("unexpected EOF reading SSE frame: partial=%+v", frame)
				}
				require.NoError(t, err)
			}
			line = strings.TrimSuffix(line, "\n")
			line = strings.TrimSuffix(line, "\r")
			if line == "" {
				break
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			switch {
			case strings.HasPrefix(line, "id:"):
				frame.id = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
			case strings.HasPrefix(line, "event:"):
				frame.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		if frame.event == "" && len(dataLines) == 0 {
			continue
		}
		frame.data = strings.Join(dataLines, "\n")
		return frame
	}
}

func parsePatchSeq(t *testing.T, frame sseFrame) int64 {
	t.Helper()
	require.NotEmpty(t, frame.id)
	idSeq, err := strconv.ParseInt(frame.id, 10, 64)
	require.NoError(t, err)
	var body struct {
		Seq int64 `json:"seq"`
	}
	require.NoError(t, json.Unmarshal([]byte(frame.data), &body))
	require.Equal(t, idSeq, body.Seq)
	return idSeq
}

type bridgeTransport struct {
	base  http.RoundTripper
	proof string
}

func (b bridgeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
	if b.proof != "" {
		clone.Header.Set(mcpwire.ManagedProofHeader, b.proof)
	}
	return b.base.RoundTrip(clone)
}

func connectTestMCP(t *testing.T, ctx context.Context, endpoint string) *mcp.ClientSession {
	t.Helper()
	return connectManagedTestMCP(t, ctx, endpoint, "")
}

func connectManagedTestMCP(t *testing.T, ctx context.Context, endpoint, proof string) *mcp.ClientSession {
	t.Helper()
	//nolint:exhaustruct_v5 // Leave unrelated optional SDK implementation metadata at its defaults.
	client := mcp.NewClient(&mcp.Implementation{Name: "web-monitor-test", Version: "1.0.0"}, nil)
	//nolint:exhaustruct_v5 // Leave unrelated optional SDK transport metadata at its defaults.
	transport := &mcp.StreamableClientTransport{
		Endpoint: endpoint,
		HTTPClient: &http.Client{
			Transport: bridgeTransport{
				base:  http.DefaultTransport,
				proof: proof,
			},
			CheckRedirect: nil,
			Jar:           nil,
			Timeout:       0,
		},
	}
	session, err := client.Connect(ctx, transport, nil)
	require.NoError(t, err)
	return session
}

func callMCPTool(
	t *testing.T,
	ctx context.Context,
	session *mcp.ClientSession,
	name string,
	args map[string]any,
) map[string]any {
	t.Helper()
	//nolint:exhaustruct_v5 // Leave unrelated optional SDK request metadata at its defaults.
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.False(t, result.IsError, "tool %s failed: %+v", name, result.Content)
	require.Len(t, result.Content, 1)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(text.Text), &out))
	return out
}

func writeFakePiCLI(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "fake-pi")
	const script = `#!/bin/sh
if [ "$1" = "--version" ]; then
  printf '1.7.0\n'
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"prompt"'*)
      case "$line" in *hold-before-ack*) continue ;; esac
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      case "$line" in *hold-for-operator*) continue ;; esac
      printf '{"type":"message_end","message":{"role":"assistant",'
      printf '"content":[{"type":"text","text":"fake reply"}],"stopReason":"stop"}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
    *'"type":"abort"'*)
      printf '{"type":"response","id":"%s","command":"abort","success":true}\n' "$id"
      printf '{"type":"agent_settled","aborted":true}\n'
      ;;
  esac
done
`
	require.NoError(t, os.WriteFile(bin, []byte(script), 0o700))
	return bin
}
