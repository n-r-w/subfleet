//go:build integration

package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/app"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
)

// TestWorkbenchCodex exercises the generated client, daemon and bound stdio bridge against an app-server peer.
func TestWorkbenchCodex(t *testing.T) {
	t.Parallel()
	// Act and assert each scenario against its own daemon and native peer.
	for _, scenario := range []string{
		"tool-disconnect", "confirmation", "controls", "controls-malformed", "clamp", "resume",
		"wrong-thread", "inventory", "policy",
		"policy-reload", "approval", "steer-disconnect", "text-only", "refusal", "wrong-client", "interrupted",
		"active", "lost-reply", "catalog-hidden",
		"failed", "aborted", "switch", "initial-clamp", "internal", "malformed", "contradiction", "catalog-malformed",
	} {
		t.Run(scenario, func(t *testing.T) { t.Parallel(); checkWorkbenchCodex(t, scenario) })
	}
}

// TestCodexModelDiscovery checks that only unsupported catalogs fall back silently.
//
//nolint:paralleltest // These cases capture the process-wide default logger.
func TestCodexModelDiscovery(t *testing.T) {
	for _, scenario := range []string{"catalog-unsupported", "catalog-failed"} {
		t.Run(scenario, func(t *testing.T) {
			// Arrange a captured daemon log and a peer with a failing model/list.
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })

			// Act by opening and qualifying a thread without a model catalog.
			checkWorkbenchCodex(t, scenario)

			// Assert only actual provider failures retain a diagnostic, without credential values.
			if scenario == "catalog-unsupported" {
				require.NotContains(t, logs.String(), "model/list")
				return
			}
			for _, detail := range []string{"model/list", "-32603", "gateway unavailable", "refresh_failed"} {
				require.Contains(t, logs.String(), detail)
			}
			require.NotContains(t, logs.String(), "fixture-secret")
			require.Contains(t, logs.String(), "echo:[redacted]")
		})
	}
}

// checkWorkbenchCodex runs a Codex scenario against an isolated daemon and peer.
func checkWorkbenchCodex(t *testing.T, scenario string) {
	t.Helper()
	// Arrange an isolated installation, an actual delegated process and a permitted initial workflow.
	dir := t.TempDir()
	stateSeed.Copy(t, dir)
	flows, worker := managedFixtures(t, dir)
	require.NoError(t, os.Link(filepath.Join(flows, "review.yaml"), filepath.Join(flows, "build.yaml")))
	exe, err := os.Executable()
	require.NoError(t, err)
	// Exercise the same controls on the route's verified release and a newer unknown release.
	version := "0.180.0"
	switch scenario {
	case "clamp":
		version = "0.179.0"
	case "controls", "controls-malformed":
		version = "0.181.0"
	}
	bin := filepath.Join(dir, "codex")
	const peerScriptFormat = `#!/bin/sh
if [ "$1" = --version ]; then echo 'codex-cli %s'; exit; fi
` + raceChildShell + `exec %q -test.run=^TestWorkbenchCodexPeer$ -- "$@"
`
	require.NoError(t, os.WriteFile(bin, fmt.Appendf(nil, peerScriptFormat, version, exe), 0o700))
	cfgPath := filepath.Join(dir, "config.yaml")
	writeConfig := func(grant string) {
		t.Helper()
		require.NoError(t, os.WriteFile(cfgPath, fmt.Appendf(nil, `workflows_dir: %q
server: {state_dir: %q, port: 0}
backends:
  fixture: {type: pi, bin: %q}
  root: {type: codex, bin: %q, codex_home: %q, env: {SCENARIO: %q, SUBFLEET_SESSION_ID: sf-99}}
agents:
  worker: {backend: fixture, description: Worker}
orchestrator:
  agents: [%s]
  workflows: [review, build]
  managed: {coding: {backend: root, model: fixture, thinking: high, instructions: Shared}}
`, flows, dir, worker, bin, dir, scenario, grant), 0o600))
	}
	if scenario == "policy-reload" {
		writeConfig("")
	} else {
		writeConfig("worker")
	}
	load := func() (config.Config, error) { return app.LoadConfig(cfgPath) }
	ctx, cancel := context.WithTimeout(t.Context(), managedScenarioTimeout)
	defer cancel()
	start := func() (*operator.ClientWithResponses, func()) {
		cfg, e := load()
		require.NoError(t, e)
		startup, cancelStartup := context.WithTimeout(ctx, managedOperationTimeout)
		defer cancelStartup()
		daemon, e := app.New(startup, cfg, load, new(slog.LevelVar), "test")
		require.NoError(t, e)
		serving, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- daemon.Serve(serving) }()
		client, e := managedOperatorClient("http://" + daemon.Addr())
		require.NoError(t, e)
		return client, func() { stop(); require.NoError(t, <-done) }
	}
	client, stop := start()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	// Act through reviewed creation. No first input is needed for either side of discovery.
	options, err := client.GetLaunchOptionsWithResponse(ctx)
	require.NoError(t, err)
	require.NotNil(t, options.JSON200)
	created, err := client.CreateTaskWithResponse(ctx, operator.WebCreateTask{
		WorktreeId:    nil,
		OperationId:   "launch",
		Configuration: "coding",
		Cwd:           dir,
		PhysicalCwd:   dir,
		Revision:      options.JSON200.Revision,
		Workflow:      new("review"),
		Model:         nil,
		Thinking:      nil,
	})
	require.NoError(t, err)
	require.NotNil(t, created.JSON202, string(created.Body))
	id := created.JSON202.TaskId
	waitFor := func(ready func(*operator.WebTaskResponse) bool) *operator.WebTaskResponse {
		t.Helper()
		stream, e := client.GetWebStream(ctx, &operator.GetWebStreamParams{
			Monitor:     nil,
			MonitorOnly: nil,
			Task:        &id,
			AfterSeq:    new(int64),
			Session:     nil,
			LastEventID: nil,
			TaskDigest:  nil,
			FleetCut:    nil,
			OutcomesCut: nil,
		})
		require.NoError(t, e)
		defer func() { _ = stream.Body.Close() }()
		scanner := bufio.NewScanner(stream.Body)
		for scanner.Scan() {
			if scanner.Text() != "event: task_changed" {
				continue
			}
			current, getErr := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
			require.NoError(t, getErr)
			require.NotNil(t, current.JSON200)
			if ready(current.JSON200) {
				return current.JSON200
			}
		}
		latest, readErr := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
		require.NoError(t, readErr)
		require.NotNil(t, latest.JSON200)
		t.Fatalf("missing workbench update: %v; latest task: %s", scanner.Err(), latest.Body)
		return nil
	}
	snapshot := func() *operator.WebTaskResponse {
		t.Helper()
		return waitFor(func(v *operator.WebTaskResponse) bool {
			return v.Chat.Status != "working" && v.Chat.Status != "starting"
		})
	}
	view := snapshot()
	require.Len(t, view.Workflows, 1)
	// Assert an unqualified thread fails before Send.
	rejected := map[string]string{
		"inventory": "subagent_start", "policy": "prompt", "approval": "on-request", "active": "active",
		"initial-clamp": "low", "catalog-malformed": "model/list",
	}
	if detail, ok := rejected[scenario]; ok {
		require.Equal(t, "failed", view.Chat.Status)
		require.False(t, view.Chat.CanSend)
		require.NotNil(t, view.Chat.Error)
		require.Contains(t, *view.Chat.Error, detail)
		return
	}
	if view.Chat.Error != nil {
		t.Fatal(*view.Chat.Error)
	}
	require.True(t, view.Chat.CanSend)
	if scenario == "catalog-hidden" {
		// Assert modalities on the effective thread survive exclusion from the model picker.
		controls := view.Chat.Controls
		require.Equal(t, "fixture", controls.Effective.Model)
		require.Len(t, controls.Models, 1)
		require.Equal(t, "next", controls.Models[0].Model)
		require.NotNil(t, controls.Images)
		require.NotNil(t, controls.SteerImages)
		return
	}
	if scenario == "catalog-unsupported" || scenario == "catalog-failed" {
		// Assert only effective settings survive a failed optional query.
		require.Empty(t, view.Chat.Controls.Models)
		require.Nil(t, view.Chat.Controls.Images)
		require.Equal(t, "fixture", view.Chat.Controls.Effective.Model)
		return
	}
	require.Len(t, view.Chat.Controls.Models, 2)
	require.Equal(t, "fixture", view.Chat.Controls.Effective.Model)
	require.Equal(t, "high", view.Chat.Controls.Effective.Thinking)
	require.Equal(t, "next", view.Chat.Controls.Models[1].Model)
	require.Equal(t, []string{"low"}, view.Chat.Controls.Models[1].Thinking)
	// Arrange a crash boundary immediately after the first native confirmation commit.
	var cutoff *sql.DB
	if scenario == "confirmation" {
		cutoff, err = sql.Open("sqlite", filepath.Join(dir, "subfleet.db"))
		require.NoError(t, err)
		defer func() { require.NoError(t, cutoff.Close()) }()
		_, err = cutoff.ExecContext(ctx, `CREATE TRIGGER cutoff BEFORE UPDATE ON managed_conversations
 WHEN OLD.native_id IS NOT NULL BEGIN SELECT RAISE(ABORT,'after confirmation'); END`)
		require.NoError(t, err)
	}
	// Act with a multiline instruction, keeping launch and workflow context out of the visible text.
	message := operator.WebMessage{
		Binding:            nil,
		OperationId:        "send",
		SteerAttempt:       nil,
		Command:            nil,
		Epoch:              nil,
		CapabilityRevision: nil,
		Text:               "  Hello\n\n**world**\n",
	}
	if scenario == "switch" {
		checkWorkflowSwitch(t, ctx, client, options.JSON200.Revision, view, message, snapshot)
		return
	}
	if scenario == "policy-reload" {
		// Act by granting the previously unavailable tool after a workflow-only launch.
		writeConfig("worker")
		reloaded, e := client.PostReloadWithResponse(ctx)
		require.NoError(t, e)
		require.NotNil(t, reloaded.JSON200, string(reloaded.Body))
	}
	var images [][]byte
	if scenario == "refusal" {
		images = append(images, screenshot(t, "jpeg"))
	}
	if scenario == "resume" {
		message.Text = ""
		images = append(images, screenshot(t, "png"))
	}
	sent, err := upload.SendMessage(ctx, t, client, id, message, images...)
	require.NoError(t, err)
	require.NotNil(t, sent.JSON202, string(sent.Body))
	if strings.HasPrefix(scenario, "controls") || scenario == "clamp" || scenario == "text-only" ||
		scenario == "steer-disconnect" {
		checkCodexControls(t, ctx, client, id, waitFor, scenario)
		if !strings.HasPrefix(scenario, "controls") {
			return
		}
		// Act after the selected model has been used, then reopen with launch defaults.
		stop()
		stop = nil
		client, stop = start()
		reopened, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "reopen"})
		require.NoError(t, e)
		require.NotNil(t, reopened.JSON202, string(reopened.Body))
		current := snapshot().Chat
		// Assert the next turn still targets the saved override, not the fresh handle's model.
		require.True(t, current.CanSend)
		require.Equal(t, "fixture", current.Controls.Effective.Model)
		require.Equal(t, "next", current.Controls.Desired.Model)
		require.True(t, current.Controls.Pending)

		// Act with a refusal after settings readback, followed by an accepted turn.
		for _, text := range []string{"reject", "accept"} {
			message.OperationId, message.Text = text, text
			result, sendErr := upload.SendMessage(ctx, t, client, id, message)
			require.NoError(t, sendErr)
			require.NotNil(t, result.JSON202, string(result.Body))
			current = snapshot().Chat
			// Assert only acceptance consumes the restored choice.
			require.Equal(t, "next", current.Controls.Effective.Model)
			require.Equal(t, map[string]string{"reject": "refused", "accept": "acknowledged"}[text], *current.Delivery)
			require.Equal(t, text == "reject", current.Controls.Pending)
		}
		return
	}
	view = snapshot()
	if scenario == "policy-reload" {
		// Assert the policy rejection preserves the submission without delivering it.
		require.NotNil(t, view.Chat.Error)
		require.Contains(t, *view.Chat.Error, "subagent_start")
		require.Contains(t, *view.Chat.Error, "prompt")
		var submissions int
		for _, event := range view.Timeline {
			if event.Kind == "ordinary_posted" {
				submissions++
				require.Equal(t, message.Text, event.Outgoing.Text)
				require.Equal(t, operator.WebOutgoingExceptionStatusNotDelivered, event.Outgoing.Exception.Status)
			}
		}
		require.Equal(t, 1, submissions)
		return
	}
	if scenario == "confirmation" {
		// Act by recovering the durable state with no opportunity for a second commit.
		require.NotNil(t, view.Chat.Error)
		require.Contains(t, *view.Chat.Error, "after confirmation")
		stop()
		stop = nil
		_, err = cutoff.ExecContext(ctx, "DROP TRIGGER cutoff")
		require.NoError(t, err)
		client, stop = start()
		view = snapshot()
	}
	// Assert that a negative reply, a foreign echo and an interrupted answer have distinct evidence.
	require.NotNil(t, view.Chat.Delivery)
	if scenario == "refusal" {
		// Assert a rejected image remains recoverable without accepting it as a message.
		receipt, e := client.GetOperationWithResponse(ctx, "send")
		require.NoError(t, e)
		require.NotNil(t, receipt.JSON200.Images)
		verifyPart(t, ctx, client, id, (*receipt.JSON200.Images)[0].Id, images[0])
	}
	if scenario == "internal" || scenario == "malformed" {
		// Assert an ambiguous reply without a matching user item cannot release the task for retry.
		require.Equal(t, "uncertain", *view.Chat.Delivery)
		require.False(t, view.Chat.CanSend)
		return
	}
	if scenario == "refusal" || scenario == "wrong-client" {
		require.Equal(t, "failed", string(*view.Chat.Outcome))
		require.Equal(t, scenario == "refusal", view.Chat.CanSend)
		require.Equal(t, scenario == "wrong-client", view.Chat.CanOpen)
		require.Equal(t, map[string]string{"refusal": "ready", "wrong-client": "failed"}[scenario], view.Chat.Status)
		require.Equal(
			t,
			map[string]string{"refusal": "refused", "wrong-client": "uncertain"}[scenario],
			*view.Chat.Delivery,
		)
		return
	}
	require.Equal(t, "acknowledged", *view.Chat.Delivery)
	var messages []string
	var instructions int
	for _, ev := range view.Timeline {
		if ev.Kind == "ordinary_posted" && scenario == "resume" {
			instructions++
			require.NotEmpty(t, ev.Outgoing.Images)
			require.Empty(t, ev.Outgoing.Text)
			require.NotEmpty(t, view.Task.Title)
			continue
		}
		if ev.Kind == "ordinary_posted" {
			instructions++
			require.Equal(t, message.Text, ev.Outgoing.Text)
		}
		if ev.Chat == nil || ev.Chat.Text == nil {
			continue
		}
		if ev.Chat.ItemId == "answer" {
			require.Equal(t, int64(1), ev.Chat.AttemptId)
			messages = append(messages, *ev.Chat.Text)
			require.Nil(t, ev.Chat.Delta)
			if ev.Kind == "turn_finished" {
				require.NotNil(t, ev.EndCursor)
				require.Greater(t, *ev.EndCursor, ev.Cursor)
			}
		}
	}
	require.Equal(t, 1, instructions)
	if scenario == "interrupted" || scenario == "lost-reply" || scenario == "contradiction" ||
		scenario == "failed" || scenario == "aborted" {
		require.Equal(t, "failed", string(*view.Chat.Outcome))
		if scenario == "failed" || scenario == "aborted" {
			require.Contains(t, *view.Chat.Error, "native failure")
			require.True(t, view.Chat.CanSend)
			require.Equal(t, "ready", view.Chat.Status)
		} else {
			require.True(t, view.Chat.CanOpen)
			require.Equal(t, "failed", view.Chat.Status)
		}
		require.Equal(t, []string{"part"}, messages)
		return
	}
	if scenario == "confirmation" || scenario == "tool-disconnect" {
		// Assert recovery recognizes execution without requiring subsequent output or a client echo.
		require.Equal(t, "failed", string(*view.Chat.Outcome))
		require.True(t, view.Chat.CanOpen)
		require.Empty(t, messages)
	} else {
		require.Equal(t, "ready", view.Chat.Status)
		require.Equal(t, "completed", string(*view.Chat.Outcome))
		require.Equal(t, []string{"complete"}, messages)
	}
	if scenario == "confirmation" {
		require.Empty(t, view.Sessions)
	} else {
		require.Len(t, view.Sessions, 1)
		stop()
		stop = nil
		client, stop = start()
	}
	// Act after restart with a new loopback address, excluding all replay from history.
	resumed, e := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "resume"})
	require.NoError(t, e)
	require.NotNil(t, resumed.JSON202, string(resumed.Body))
	after := snapshot()
	// Assert only verified native continuation restores a ready handle.
	if scenario == "wrong-thread" {
		require.Equal(t, "failed", after.Chat.Status)
		require.Contains(t, *after.Chat.Error, "wrong-id")
	} else {
		require.Equal(t, "ready", after.Chat.Status)
	}
	require.Equal(t, view.Workflows, after.Workflows)
	require.Len(t, after.Sessions, len(view.Sessions))
	for _, ev := range after.Timeline {
		if scenario == "resume" && ev.Kind == "ordinary_posted" {
			require.NotEmpty(t, ev.Outgoing.Images)
			verifyPart(t, ctx, client, id, ev.Outgoing.Images[0].Id, screenshot(t, "png"))
		}
		if ev.Chat != nil && ev.Chat.Text != nil {
			require.NotEqual(t, "replayed", *ev.Chat.Text)
		}
	}
}

// TestWorkbenchCodexPeer substitutes only the external app-server and starts its configured bridge.
func TestWorkbenchCodexPeer(t *testing.T) {
	t.Parallel()
	if !slices.Contains(os.Args, "--") {
		return
	}
	// Arrange the same CLI overrides Codex applies before reading thread settings.
	if os.Getenv("SUBFLEET_MANAGED_PROOF") == "" {
		// One-shot quota probes launch app-server without managed chat bindings; report API-key mode.
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			var req struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
			}
			require.NoError(t, json.Unmarshal(scanner.Bytes(), &req))
			switch req.Method {
			case "initialize":
				_, err := fmt.Fprintf(os.Stdout, "{\"id\":%d,\"result\":{}}\n", req.ID)
				require.NoError(t, err)
			case "initialized":
			case "account/read":
				_, err := fmt.Fprintf(os.Stdout, "{\"id\":%d,\"result\":{\"account\":{\"type\":\"apiKey\"}}}\n", req.ID)
				require.NoError(t, err)
				return
			}
		}
		require.NoError(t, scanner.Err())
		return
	}
	scenario := os.Getenv("SCENARIO")
	require.Empty(t, os.Getenv("SUBFLEET_SESSION_ID"))
	require.NotEmpty(t, os.Getenv("SUBFLEET_MANAGED_PROOF"))
	require.Equal(t, []string{"app-server", "--stdio"}, os.Args[len(os.Args)-2:])
	var effective map[string]any
	for i, arg := range os.Args {
		if arg == "-c" && strings.HasPrefix(os.Args[i+1], "mcp_servers.subfleet=") {
			require.NoError(t, toml.Unmarshal([]byte(os.Args[i+1]), &effective))
		}
	}
	server := effective["mcp_servers"].(map[string]any)["subfleet"].(map[string]any)
	// Codex serializes duration fields as fractional seconds, even for whole seconds.
	server["tool_timeout_sec"] = jsontext.Value(`3600.0`)
	if scenario == "policy" || scenario == "policy-reload" {
		server["tools"] = map[string]any{"subagent_start": map[string]string{"approval_mode": "prompt"}}
	}
	line := func(s string) { _, err := fmt.Fprintln(os.Stdout, s); require.NoError(t, err) }
	write := func(v any) { data, e := json.Marshal(v); require.NoError(t, e); line(string(data)) }
	var client *mcp.ClientSession
	var previousRun string
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var req struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &req))
		reply := func(result any) { write(map[string]any{"id": req.ID, "result": result}) }
		p := req.Params
		switch req.Method {
		case "initialize":
			reply(struct{}{})
		case "initialized":
		case "config/read":
			reply(map[string]any{"config": effective})
		case "thread/start", "thread/resume":
			// Act by honoring the explicit registration, not a local setup file.
			require.NotEmpty(t, p["developerInstructions"])
			require.Equal(t, "never", p["approvalPolicy"])
			require.Equal(t, "danger-full-access", p["sandbox"])
			require.Equal(t, "fixture", p["model"])
			config := p["config"].(map[string]any)
			effort, _ := config["model_reasoning_effort"].(string)
			if effort == "" || scenario == "initial-clamp" {
				effort = "low"
			}
			entry := config["mcp_servers.subfleet"].(map[string]any)
			wire, err := json.Marshal(server)
			require.NoError(t, err)
			var expected map[string]any
			require.NoError(t, json.Unmarshal(wire, &expected))
			// The per-tool policies come from user config, not the thread request.
			delete(expected, "tools")
			require.Equal(t, expected, entry)
			client = connectCodexBridge(t, entry)
			if scenario == "switch" {
				// Assert only the operator's frozen instructions persist for the lifetime of the thread.
				require.Equal(t, "Shared", p["developerInstructions"])
				previousRun = activeRun(t, client)
			}
			native := "native"
			if req.Method == "thread/resume" {
				require.Equal(t, "native", p["threadId"])
				require.Equal(t, true, p["excludeTurns"])
				if scenario == "wrong-thread" {
					native = "wrong-id"
				}
				line(`{"method":"item/completed","params":{` +
					`"threadId":"native","turnId":"old",` +
					`"item":{"id":"past","type":"agentMessage","text":"replayed"}}}`)
			}
			status := "idle"
			if scenario == "active" {
				status = "active"
			}
			policy := "never"
			if scenario == "approval" {
				policy = "on-request"
			}
			reply(
				map[string]any{
					"thread": map[string]any{
						"id":     native,
						"cwd":    p["cwd"],
						"status": map[string]string{"type": status},
					},
					"approvalPolicy":  policy,
					"cwd":             p["cwd"],
					"sandbox":         map[string]string{"type": "dangerFullAccess"},
					"model":           "fixture",
					"modelProvider":   "fixture-provider",
					"reasoningEffort": effort,
				},
			)
		case "model/list", "thread/settings/update", "turn/steer":
			replyControl(t, scenario, req.ID, req.Method, p, reply, write, line)
			if scenario == "steer-disconnect" && req.Method == "turn/steer" {
				os.Exit(1)
			}
		case "mcpServerStatus/list":
			require.Equal(t, "native", p["threadId"])
			require.Equal(t, "subfleet", p["serverName"])
			tools := map[string]any{}
			for _, name := range inventory(t, t.Context(), client) {
				tools[name] = map[string]string{"name": name}
			}
			require.Contains(t, tools, "init")
			if scenario != "policy-reload" {
				require.Contains(t, tools, "subagent_start")
			}
			if scenario == "inventory" {
				delete(tools, "subagent_start")
			}
			reply(
				map[string]any{
					"data": []any{
						map[string]any{
							"name":          "subfleet",
							"runtimeStatus": "connected",
							"serverInfo":    client.InitializeResult().ServerInfo,
							"tools":         tools,
						},
					},
				},
			)
		case "turn/start":
			require.Equal(t, map[string]any{"type": "dangerFullAccess"}, p["sandboxPolicy"])
			text, _ := p["input"].([]any)[0].(map[string]any)["text"].(string)
			if text == "B" {
				assertNativeImage(t, p["input"].([]any)[1], "jpeg")
				assertNativeImage(t, p["input"].([]any)[2], "png")
			}
			turn := "second"
			if scenario == "switch" {
				additional := p["additionalContext"].(map[string]any)["subfleet"].(map[string]any)
				previousRun = checkReplacedRun(t, client, previousRun, additional["value"].(string))
				turn = p["clientUserMessageId"].(string)
			}
			if scenario == "switch" || text == "B" || text == "accept" || text == "reject" {
				if scenario == "text-only" || scenario == "switch" {
					require.Equal(t, "fixture", p["model"])
					require.Equal(t, "high", p["effort"])
				} else {
					require.Equal(t, "next", p["model"])
					require.Equal(t, "low", p["effort"])
				}
				if text == "reject" {
					write(map[string]any{"id": req.ID, "error": map[string]any{"code": -32602, "message": "denied"}})
					continue
				}
				reply(map[string]any{"turn": map[string]string{"id": turn, "status": "inProgress"}})
				write(
					map[string]any{
						"method": "item/started",
						"params": map[string]any{
							"threadId": "native",
							"turnId":   turn,
							"item": map[string]any{
								"type":     "userMessage",
								"id":       turn,
								"clientId": p["clientUserMessageId"],
								"content":  p["input"],
							},
						},
					},
				)
				if scenario == "text-only" || scenario == "switch" || text == "accept" {
					write(map[string]any{"method": "turn/completed", "params": map[string]any{
						"threadId": "native", "turn": map[string]string{"id": turn, "status": "completed"},
					}})
				}
				continue
			}
			// Assert content, client identity and current guidance travel on separate channels.
			require.Equal(t, "high", p["effort"])
			require.Equal(t, "never", p["approvalPolicy"])
			require.NotEmpty(t, p["additionalContext"])
			require.NotEmpty(t, p["clientUserMessageId"])
			if scenario == "resume" {
				require.Len(t, p["input"], 1)
				assertNativeImage(t, p["input"].([]any)[0], "png")
			} else {
				require.Equal(t, "  Hello\n\n**world**\n", p["input"].([]any)[0].(map[string]any)["text"])
			}
			if scenario == "refusal" || scenario == "internal" || scenario == "malformed" {
				replyInputFailure(req.ID, scenario, write)
				continue
			}
			if scenario == "resume" || scenario == "wrong-thread" || scenario == "tool-disconnect" {
				init := managedCall(t, t.Context(), client, "init", map[string]any{})
				require.Equal(t, "managed", init["orchestrator_token"])
				managedCall(
					t,
					t.Context(),
					client,
					"subagent_start",
					map[string]any{"subagent": "worker", "cwd": p["cwd"], "description": "Child", "prompt": "continue"},
				)
				if scenario == "tool-disconnect" {
					os.Exit(1)
				}
				managedCall(t, t.Context(), client, "subagent_wait", map[string]any{"session_ids": []string{"sf-1"}})
			}
			ack := func() { reply(map[string]any{"turn": map[string]string{"id": "turn", "status": "inProgress"}}) }
			if scenario == "failed" || scenario == "aborted" {
				ack()
			}
			id := p["clientUserMessageId"]
			if scenario == "wrong-client" {
				id = "foreign"
			}
			write(
				map[string]any{
					"method": "item/started",
					"params": map[string]any{
						"threadId": "native",
						"turnId":   "turn",
						"item": map[string]any{
							"id":       "u",
							"type":     "userMessage",
							"clientId": id,
							"content":  p["input"],
						},
					},
				},
			)
			line(`{"method":"item/agentMessage/delta","params":{` +
				`"threadId":"native","turnId":"turn","itemId":"answer","delta":"part"}}`)
			if scenario == "failed" || scenario == "aborted" {
				status := map[string]string{"failed": "failed", "aborted": "interrupted"}[scenario]
				line(`{"method":"turn/completed","params":{"threadId":"native",` +
					`"turn":{"id":"turn","status":"` + status + `","error":{"message":"native failure"}}}}`)
				continue
			}
			if scenario == "contradiction" {
				replyInputFailure(req.ID, "refusal", write)
				continue
			}
			if scenario == "lost-reply" {
				os.Exit(1)
			}
			ack()
			if strings.HasPrefix(scenario, "controls") || scenario == "clamp" || scenario == "text-only" ||
				scenario == "steer-disconnect" {
				continue
			}
			if scenario == "interrupted" {
				os.Exit(1)
			}
			line(`{"method":"item/completed","params":{` +
				`"threadId":"native","turnId":"turn",` +
				`"item":{"type":"agentMessage","phase":"final_answer","id":"answer","text":"complete"}}}`)
			line(`{"method":"turn/completed","params":{` +
				`"threadId":"native","turn":{"id":"turn","status":"completed","itemsView":"notLoaded"}}}`)
		default:
			t.Fatalf("unexpected method %s", req.Method)
		}
	}
}

// connectCodexBridge opens the stdio MCP session described by the Codex fixture configuration.
func connectCodexBridge(t *testing.T, entry map[string]any) *mcp.ClientSession {
	t.Helper()
	require.Equal(t, true, entry["required"])
	require.Equal(t, "approve", entry["default_tools_approval_mode"])
	require.Equal(t, []any{"SUBFLEET_MANAGED_PROOF"}, entry["env_vars"])
	args := entry["args"].([]any)
	require.Len(t, args, 3)
	require.Equal(t, "mcp", args[0])
	require.Equal(t, "--url", args[1])
	cmd := exec.CommandContext(
		t.Context(),
		entry["command"].(string),
		"-test.run=^TestCLIErrorOutput$",
		"--",
		args[0].(string),
		args[1].(string),
		args[2].(string),
	)
	cmd.Env = []string{"SUBFLEET_MANAGED_PROOF=" + os.Getenv("SUBFLEET_MANAGED_PROOF"), raceChildEnv()}
	//nolint:exhaustruct_v5 // The SDK defaults optional client metadata.
	sdk := mcp.NewClient(&mcp.Implementation{Name: "peer", Version: "1"}, nil)
	client, err := sdk.Connect(
		t.Context(),
		&mcp.CommandTransport{Command: cmd, TerminateDuration: 0, MaxLineLength: 0},
		nil,
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client
}
