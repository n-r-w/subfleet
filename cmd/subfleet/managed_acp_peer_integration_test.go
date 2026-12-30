//go:build integration

package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// checkACPWaitCeiling checks discovery and rejection through the peer's actual bound stdio bridge.
func checkACPWaitCeiling(t *testing.T, client *mcp.ClientSession, ceiling, rejected int) {
	t.Helper()
	const wait = "subagent_wait"
	list, err := client.ListTools(t.Context(), nil)
	require.NoError(t, err)
	i := slices.IndexFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == wait })
	require.NotEqual(t, -1, i)
	wire, err := json.Marshal(list.Tools[i].InputSchema)
	require.NoError(t, err)
	var schema struct {
		Properties map[string]struct {
			Default int `json:"default"`
			Maximum int `json:"maximum"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(wire, &schema))
	require.Equal(t, ceiling, schema.Properties["timeout_seconds"].Default)
	require.Equal(t, ceiling, schema.Properties["timeout_seconds"].Maximum)

	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{
		Meta: nil,
		Name: wait,
		Arguments: map[string]any{
			"orchestrator_token": "managed",
			"session_ids":        []string{"sf-1"},
			"timeout_seconds":    rejected,
		},
		InputResponses: nil,
		RequestState:   "",
	})
	require.NoError(t, err)
	require.True(t, result.IsError)
	require.Regexp(t, fmt.Sprintf(`timeout_seconds.*\b%d\b`, ceiling), result.Content[0].(*mcp.TextContent).Text)
}

// TestWorkbenchACPPeer checks native ACP frames and launches the injected bridge as a separate process.
func TestWorkbenchACPPeer(t *testing.T) {
	t.Parallel()
	if !slices.Contains(os.Args, "--") {
		return
	}
	// Arrange a headless versioned peer with mutable options and no local Subfleet registration.
	scenario := os.Getenv("SCENARIO")
	require.Empty(t, os.Getenv("SUBFLEET_SESSION_ID"))
	inherited, present := os.LookupEnv("SUBFLEET_MANAGED_PROOF")
	require.True(t, present)
	require.Empty(t, inherited)
	generic := slices.Contains(os.Args, "--headless")
	thinkingID := "thinking_level"
	if generic {
		require.NotContains(t, os.Args, "--dangerously-skip-permissions")
		thinkingID = "thought_level"
	} else {
		require.Contains(t, os.Args, "acp")
		require.Contains(t, os.Args, "--dangerously-skip-permissions")
	}
	var client *mcp.ClientSession
	cwd, err := os.Getwd()
	require.NoError(t, err)
	write := func(v any) {
		data, e := json.Marshal(v)
		require.NoError(t, e)
		_, e = fmt.Fprintln(os.Stdout, string(data))
		require.NoError(t, e)
	}
	update := func(payload any) {
		write(
			map[string]any{
				"method": "session/update",
				"params": map[string]any{"sessionId": "native", "update": payload},
			},
		)
	}
	text := func(s string) {
		update(map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]string{"type": "text", "text": s},
		})
	}
	thought := func(s string) {
		update(map[string]any{
			"sessionUpdate": "agent_thought_chunk",
			"content":       map[string]string{"type": "text", "text": s},
		})
	}
	var previousRun string
	sharedLow := generic
	model, thinking := "fixture", "low"
	options := func() []any {
		levels := []any{map[string]string{"value": "low"}, map[string]string{"value": "high"}}
		if model == "next" {
			levels = []any{map[string]string{"value": "off"}}
			if sharedLow {
				levels = append(levels, map[string]string{"value": "low"})
			}
		}
		return []any{
			map[string]any{
				"id": "vendor", "category": "model", "currentValue": model, "type": "select",
				"options": []any{map[string]string{"value": "fixture"}, map[string]string{"value": "next"}},
			},
			map[string]any{
				"id": thinkingID, "currentValue": thinking, "type": "select",
				"options": levels,
			},
		}
	}
	wait := func() {
		f, e := os.Open("release")
		require.NoError(t, e)
		defer func() { _ = f.Close() }()
		_, e = f.Read(make([]byte, 1))
		require.NoError(t, e)
	}
	scanner := bufio.NewScanner(os.Stdin)
	sent, resumed := false, false
	firstPromptID := 0
	startup := slices.Contains(
		[]string{"startup-retry", "startup-late", "startup-listed", "startup-cancel", "startup-retry-timeout"},
		scenario,
	)
	var replacement map[string]any
	for scanner.Scan() {
		var req struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &req))
		startupCallCount := 0
		if startup && (req.Method == "session/new" || req.Method == "session/prompt") {
			f, e := os.OpenFile("startup-calls", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			require.NoError(t, e)
			_, e = fmt.Fprintln(f, req.Method)
			require.NoError(t, e)
			require.NoError(t, f.Close())
			if recorded, readErr := os.ReadFile("startup-calls"); readErr == nil {
				startupCallCount = len(strings.Fields(string(recorded)))
			}
		}
		p := req.Params
		reply := func(result any) { write(map[string]any{"id": req.ID, "result": result}) }
		switch req.Method {
		case "initialize":
			caps := map[string]any{
				"loadSession": true,
				"_meta": map[string]any{
					"antigravity": map[string]any{"systemPrompt": map[string]bool{"append": true}},
				},
				"promptCapabilities": map[string]bool{
					"image": scenario == "controls" || scenario == "clamp" || scenario == "fixed" ||
						scenario == "steer" || scenario == "image-refusal",
				},
			}
			if scenario == "unsupported" {
				caps["loadSession"] = false
			} else if scenario != "load" {
				caps["sessionCapabilities"] = map[string]any{"resume": struct{}{}}
			}
			reply(map[string]any{"protocolVersion": 1, "agentCapabilities": caps})
		case "session/new", "session/resume", "session/load":
			// Act by using only the explicit stdio entry, not inherited CLI setup.
			require.Equal(t, cwd, p["cwd"])
			servers := p["mcpServers"].([]any)
			require.Len(t, servers, 1)
			if scenario == "echo" {
				variables := servers[0].(map[string]any)["env"].([]any)
				write(map[string]any{"id": req.ID, "error": map[string]any{
					"code":    -32602,
					"message": "bad server",
					"data":    "credential=" + variables[0].(map[string]any)["value"].(string),
				}})
				continue
			}
			transient := startup && startupCallCount == 1 && req.Method == "session/new"
			switch {
			case scenario == "startup-late" && transient:
				// Arrange an initialized bridge that has not listed tools yet and save its proof for retry checks.
				saveBridgeEntry(t, "startup-abandoned-bridge.json", servers[0].(map[string]any))
				client = connectACPBridge(t, servers[0].(map[string]any))
			case scenario == "startup-late" && req.Method == "session/new":
				// Act only once the replacement request has arrived: verify the abandoned proof is rejected.
				requireBridgeRejected(t, "startup-abandoned-bridge.json")
				replacement = servers[0].(map[string]any)
			case scenario == "startup-retry-timeout" && !transient && req.Method == "session/new":
				// Stall attempt 2's session/new until the daemon closes the timed-out peer subprocess.
				select {}
			case scenario != "ignored" && (!transient || scenario == "startup-listed"):
				if scenario == "startup-listed" && transient {
					saveBridgeEntry(t, "startup-abandoned-bridge.json", servers[0].(map[string]any))
				}
				if scenario == "startup-listed" && !transient {
					// Assert the earlier discovered bridge is revoked once startup retries with a rotated proof.
					requireBridgeRejected(t, "startup-abandoned-bridge.json")
				}
				client = connectACPBridge(t, servers[0].(map[string]any))
				require.Contains(t, inventory(t, t.Context(), client), "subagent_start")
				if scenario == "tool" {
					checkACPWaitCeiling(t, client, 150, 200)
				} else if generic && scenario == "controls" {
					checkACPWaitCeiling(t, client, 300, 301)
				}
			}
			if transient {
				// Act by returning a real session without the requested catalog before any input.
				pos := slices.Index(os.Args, "--log-file")
				require.NotEqual(t, -1, pos)
				require.NoError(
					t,
					os.WriteFile(os.Args[pos+1], []byte(":loadCodeAssist TLS handshake timeout\n"), 0o600),
				)
				reply(map[string]any{"sessionId": "abandoned", "configOptions": []any{}})
				if scenario == "startup-cancel" {
					require.NoError(t, os.WriteFile("release", []byte("x"), 0o600))
				}
				continue
			}
			if scenario == "approval" {
				write(map[string]any{
					"id": 77, "method": "session/request_permission",
					"params": map[string]any{"sessionId": "native"},
				})
				continue
			}
			id := "native"
			if req.Method == "session/new" {
				if !generic {
					require.NotNil(t, p["_meta"])
				}
				if scenario == "switch" {
					// Assert only the frozen configuration is installed persistently.
					previousRun = activeRun(t, client)
					meta := p["_meta"].(map[string]any)["antigravity"].(map[string]any)
					require.Equal(t, "Shared", meta["systemPrompt"].(map[string]any)["append"])
				}
			} else {
				require.Equal(t, "native", p["sessionId"])
				require.Equal(t, scenario == "load", req.Method == "session/load")
				if scenario == "wrong-id" {
					id = "foreign"
				}
				resumed = true
				text("replayed")
				require.Len(t, managedCall(t, t.Context(), client, "workflow_find", map[string]any{})["runs"], 1)
			}
			update(map[string]any{
				"sessionUpdate":     "available_commands_update",
				"availableCommands": []any{map[string]string{"name": "review"}, map[string]string{"name": "stop"}},
			})
			reply(map[string]any{"sessionId": id, "configOptions": options()})
		case "session/set_config_option":
			require.Equal(t, "native", p["sessionId"])
			switch p["configId"] {
			case "vendor":
				if scenario != "clamp" {
					model = p["value"].(string)
					if model == "next" {
						thinking = "off"
					}
				}
			default:
				if model == "next" {
					require.True(t, sharedLow, "only a peer supporting the level can accept it")
				}
				require.Equal(t, thinkingID, p["configId"])
				thinking = p["value"].(string)
			}
			if scenario == "missing-readback" {
				model = "other"
			}
			reply(map[string]any{"configOptions": options()})
			if replacement != nil {
				require.NoError(t, os.WriteFile("peer-ready", []byte("x"), 0o600))
				wait()
				client = connectACPBridge(t, replacement)
				require.Contains(t, inventory(t, t.Context(), client), "subagent_start")
				replacement = nil
			}
			if scenario == "ignored" {
				require.NoError(t, os.WriteFile("peer-ready", []byte("x"), 0o600))
				wait()
				os.Exit(1)
			}
		case "session/prompt":
			// Assert native command isolation and the exact ordinary text and image, once per attempt.
			require.Equal(t, "native", p["sessionId"])
			parts := p["prompt"].([]any)
			if scenario == "image-refusal" {
				var imageCount int
				for _, part := range parts {
					block := part.(map[string]any)
					if block["type"] == "image" {
						require.Equal(t, "image/svg+xml", block["mimeType"])
						require.Equal(t, base64.StdEncoding.EncodeToString([]byte(fixtureSVG)), block["data"])
						imageCount++
					}
				}
				require.Equal(t, 5, imageCount)
				write(map[string]any{"id": req.ID, "error": map[string]any{"code": -32602, "message": acpImageRefusal}})
				continue
			}
			standaloneReview := len(parts) == 1 && parts[0].(map[string]any)["text"] == "/review"
			promptBoundReview := len(parts) == 2 &&
				parts[0].(map[string]any)["text"] == "/review" &&
				strings.HasPrefix(parts[1].(map[string]any)["text"].(string), "\n\n<system_instructions>\n")
			if standaloneReview || promptBoundReview {
				require.Len(t, managedCall(t, t.Context(), client, "workflow_find", map[string]any{})["runs"], 1)
				if scenario == "command-failure" {
					reply(map[string]string{"stopReason": "refusal"})
					continue
				}
				after := options()
				if scenario == "fixed" {
					after = nil
				}
				update(map[string]any{"sessionUpdate": "config_option_update", "configOptions": after})
				update(map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{}})
				reply(map[string]string{"stopReason": "end_turn"})
				continue
			}
			if scenario == "switch" {
				require.Equal(t, "message", parts[0].(map[string]any)["text"])
				previousRun = checkReplacedRun(
					t, client, previousRun, parts[len(parts)-1].(map[string]any)["text"].(string),
				)
				reply(map[string]string{"stopReason": "end_turn"})
				continue
			}
			if scenario == "late-tool" && sent {
				require.Equal(t, "second", parts[0].(map[string]any)["text"])
				update(map[string]any{
					"sessionUpdate": "tool_call_update",
					"toolCallId":    "first",
					"status":        "completed",
					"rawOutput":     "late",
				})
				write(
					map[string]any{"id": req.ID, "error": map[string]any{"code": -32602, "message": "invalid request"}},
				)
				continue
			}
			if scenario == "steer" {
				if firstPromptID == 0 {
					require.Equal(t, "message", parts[0].(map[string]any)["text"])
					firstPromptID = req.ID
					text("working")
					continue
				}
				require.Len(t, parts, 2)
				require.Equal(t, map[string]any{"type": "text", "text": "steer now"}, parts[0])
				require.Equal(t, map[string]any{
					"type": "image", "mimeType": "image/png",
					"data": base64.StdEncoding.EncodeToString(screenshot(t, "png")),
				}, parts[1])
				update(map[string]any{"sessionUpdate": "usage_update"})
				write(map[string]any{"id": firstPromptID, "result": map[string]string{"stopReason": "end_turn"}})
				text("steered answer")
				reply(map[string]string{"stopReason": "end_turn"})
				continue
			}
			require.False(t, sent)
			sent = true
			require.True(
				t,
				strings.HasPrefix(parts[len(parts)-1].(map[string]any)["text"].(string), "\n\n<system_instructions>\n"),
			)
			if scenario == "controls" && resumed {
				// Assert the saved pair at the native prompt, before any acceptance evidence.
				require.Equal(t, "second", parts[0].(map[string]any)["text"])
				require.Equal(t, "next", model)
				require.Equal(t, "low", thinking)
				wait()
				text("accepted")
				wait()
				// Arrange a fresh model switch for the queued turn, now without the saved level.
				sharedLow = false
				model, thinking = "fixture", "high"
				update(map[string]any{"sessionUpdate": "config_option_update", "configOptions": options()})
				reply(map[string]string{"stopReason": "end_turn"})
				continue
			}
			if scenario == "load" && resumed {
				require.Equal(t, "second", parts[0].(map[string]any)["text"])
			} else {
				require.Equal(t, "message", parts[0].(map[string]any)["text"])
			}
			require.Equal(
				t,
				"managed",
				managedCall(t, t.Context(), client, "init", map[string]any{})["orchestrator_token"],
			)
			switch scenario {
			case "tool", "disconnect", "discovery":
				if scenario != "discovery" {
					managedCall(t, t.Context(), client, "subagent_start", map[string]any{
						"subagent": "worker", "cwd": cwd, "description": "child", "prompt": "continue",
					})
					managedCall(
						t,
						t.Context(),
						client,
						"subagent_wait",
						map[string]any{"session_ids": []string{"sf-1"}},
					)
				}
				wait()
				if scenario == "disconnect" {
					os.Exit(1)
				}
				update(map[string]any{"sessionUpdate": "config_option_update", "configOptions": options()})
				text("  ⚠ Veri")
				text("fication Required")
			case "late-tool":
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "first", "title": "read"})
			case "limit":
				text("partial reply")
				reply(map[string]string{"stopReason": "max_tokens"})
				continue
			case "refusal":
				write(map[string]any{"method": "session/update", "params": map[string]any{
					"sessionId": "another", "update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]string{"type": "text", "text": "old"},
					},
				}})
				write(
					map[string]any{"id": req.ID, "error": map[string]any{"code": -32602, "message": "invalid request"}},
				)
				continue
			case "controls", "fixed":
				if scenario == "controls" {
					require.Equal(t, "next", model)
					require.Equal(t, "off", thinking)
				}
				require.Equal(t, map[string]any{
					"type": "image", "mimeType": "image/png",
					"data": base64.StdEncoding.EncodeToString(screenshot(t, "png")),
				}, parts[1])
				if scenario == "fixed" {
					break
				}
				for _, chunk := range "part" {
					text(string(chunk))
				}
				wait()
				text("ial")
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tool", "title": "read"})
				text("after")
				thought("plan")
				thought("ning")
				text("more")
				thought("check")
				text("do")
				text("ne")
			case "clamp":
				t.Fatal("sent unconfirmed selection")
			}
			reply(map[string]string{"stopReason": "end_turn"})
		default:
			t.Fatalf("unexpected method %s", req.Method)
		}
	}
}

func activeRun(t *testing.T, client *mcp.ClientSession) string {
	t.Helper()
	runs := managedCall(t, t.Context(), client, "workflow_find", map[string]any{})["runs"].([]any)
	require.Len(t, runs, 1)
	return runs[0].(map[string]any)["run_id"].(string)
}

// checkReplacedRun verifies run identity independently of how the guidance is worded.
func checkReplacedRun(t *testing.T, client *mcp.ClientSession, previous, guidance string) string {
	t.Helper()
	current := activeRun(t, client)
	require.NotEqual(t, previous, current)
	require.Contains(t, guidance, current)
	require.NotContains(t, guidance, previous)
	return current
}

// saveBridgeEntry persists one ACP MCP server descriptor so a fresh retry process can verify proof revocation.
func saveBridgeEntry(t *testing.T, path string, entry map[string]any) {
	t.Helper()
	raw, err := json.Marshal(entry)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))
}

// requireBridgeRejected confirms that an abandoned attempt's bridge proof can neither connect nor list tools.
func requireBridgeRejected(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(raw, &entry))
	stale, err := dialACPBridge(t, entry)
	if err != nil {
		return
	}
	defer func() { _ = stale.Close() }()
	_, listErr := stale.ListTools(t.Context(), nil)
	require.Error(t, listErr)
}

// dialACPBridge opens the stdio MCP session and forwards the environment from the ACP server entry.
func dialACPBridge(t *testing.T, entry map[string]any) (*mcp.ClientSession, error) {
	t.Helper()
	require.Equal(t, "subfleet", entry["name"])
	args := entry["args"].([]any)
	require.Len(t, args, 3)
	require.Equal(t, []any{"mcp", "--url"}, args[:2])
	cmd := exec.CommandContext(t.Context(), entry["command"].(string),
		"-test.run=^TestCLIErrorOutput$", "--", "mcp", "--url", args[2].(string))
	for _, pair := range entry["env"].([]any) {
		v := pair.(map[string]any)
		cmd.Env = append(cmd.Env, v["name"].(string)+"="+v["value"].(string))
	}
	require.NotEmpty(t, cmd.Env)
	cmd.Env = append(cmd.Env, raceChildEnv())
	//nolint:exhaustruct_v5 // The SDK defaults optional client metadata.
	sdk := mcp.NewClient(&mcp.Implementation{Name: "peer", Version: "1"}, nil)
	return sdk.Connect(t.Context(),
		&mcp.CommandTransport{Command: cmd, TerminateDuration: 0, MaxLineLength: 0}, nil)
}

// connectACPBridge opens the stdio MCP session and forwards the environment from the ACP server entry.
func connectACPBridge(t *testing.T, entry map[string]any) *mcp.ClientSession {
	t.Helper()
	client, err := dialACPBridge(t, entry)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client
}
