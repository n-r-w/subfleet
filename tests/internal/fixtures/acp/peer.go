//go:build integration

package acp

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/n-r-w/subfleet/tests/internal/harness"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
)

// fixtureFrameBuffer bounds only the scripted peers' stdin readers.
const fixtureFrameBuffer = 16 << 20

// RunPeer executes the fake standard ACP JSON-RPC 2.0 peer on stdin/stdout.
func RunPeer(t *testing.T) {
	t.Helper()
	scenarioBytes, _ := os.ReadFile(scenarioFile)
	scenario := strings.TrimSpace(string(scenarioBytes))

	// Emit a non-JSON startup banner to verify non-JSON stdout tolerance.
	_, _ = fmt.Fprintln(os.Stdout, "ACP fixture peer banner: starting")

	var writeMu sync.Mutex
	plainStdout := struct{ io.Writer }{Writer: os.Stdout}
	send := func(msg any) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = framing.WriteFrame(t.Context(), plainStdout, msg)
	}

	var cancelMu sync.Mutex
	cancelCh := make(chan struct{}, 1)
	var pendingPermMu sync.Mutex
	permReplyCh := make(chan framing.Envelope, 4)

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(nil, fixtureFrameBuffer)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var env framing.Envelope
		if err := json.Unmarshal(line, &env); err != nil {
			continue
		}
		if env.IsResponse() {
			pendingPermMu.Lock()
			select {
			case permReplyCh <- env:
			default:
			}
			pendingPermMu.Unlock()
			continue
		}
		if env.Method == framing.MethodSessionCancel {
			recordLine(requestsFile, framing.MethodSessionCancel)
			if scenario == "stall-cancel" {
				_, _ = fmt.Fprintln(os.Stderr, "peer stalled on cancel")
				continue
			}
			cancelMu.Lock()
			select {
			case cancelCh <- struct{}{}:
			default:
			}
			cancelMu.Unlock()
			continue
		}
		recordLine(requestsFile, env.Method)
		switch env.Method {
		case framing.MethodInitialize:
			if scenario == "stall-init" {
				_, _ = fmt.Fprintln(os.Stderr, "upstream unreachable during initialize")
				select {}
			}
			handleInitialize(send, env.ID, scenario)
		case framing.MethodSessionNew:
			if scenario == "stall-open" {
				_, _ = fmt.Fprintln(os.Stderr, "upstream unreachable during session/new")
				select {}
			}
			if scenario == managedCompactionScenario || scenario == "managed-catalog" {
				discoverGenericManaged(t, env.Params)
			}
			handleSessionNew(send, env.ID, env.Params, scenario)
		case framing.MethodSessionResume:
			if scenario == "stall-resume" {
				_, _ = fmt.Fprintln(os.Stderr, "upstream unreachable during session/resume")
				select {}
			}
			handleSessionResume(send, env.ID)
		case framing.MethodSessionLoad:
			handleSessionLoad(send, env.ID)
		case framing.MethodSessionSetConfigOpt:
			handleSetConfigOpt(send, env.ID, env.Params)
		case framing.MethodSessionPrompt:
			go handlePrompt(t.Context(), send, env.ID, env.Params, scenario, cancelCh, permReplyCh)
		}
	}
}

// handleInitialize replies with protocolVersion 1 and scenario-specific agentCapabilities.
func handleInitialize(send func(any), id jsontext.Value, scenario string) {
	agentCaps := map[string]any{
		"loadSession": true,
	}
	if scenario != "load-replay" {
		agentCaps["sessionCapabilities"] = map[string]any{
			"resume": map[string]any{},
		}
	}
	if scenario == "native-prompt" {
		agentCaps["sessionCapabilities"] = map[string]any{
			"resume":       map[string]any{},
			"systemPrompt": map[string]any{},
		}
	}
	send(framing.ResultResponse{
		Version: framing.RPCVersion,
		ID:      id,
		Result: map[string]any{
			"protocolVersion":   framing.ProtocolVersion,
			"agentCapabilities": agentCaps,
		},
	})
}

// handleSessionNew records native instruction metadata and returns a session with advertised configOptions.
func handleSessionNew(send func(any), id, params jsontext.Value, scenario string) {
	var body struct {
		SystemPrompt *struct {
			Mode    string `json:"mode"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"systemPrompt"`
		Meta map[string]any `json:"_meta"`
	}
	if err := json.Unmarshal(params, &body); err == nil {
		if body.SystemPrompt != nil && body.SystemPrompt.Mode == "append" &&
			len(body.SystemPrompt.Content) > 0 && body.SystemPrompt.Content[0].Text != "" {
			recordLine(metaFile, "native_system_prompt_received")
		}
		if body.Meta != nil {
			recordLine(metaFile, "native_meta_received")
		}
	}
	send(
		map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params": map[string]any{
				"sessionId": "acp-sess-1",
				"update": map[string]any{
					"sessionUpdate":     "available_commands_update",
					"availableCommands": []any{map[string]any{"name": "fixture"}},
				},
			},
		},
	)
	configOptions := []map[string]any{
		{"id": "opt-model", "category": "model", "currentValue": "default"},
		{"id": "opt-think", "category": "thought_level", "currentValue": "low"},
		{"id": "opt-mode", "category": "mode", "currentValue": "default"},
	}
	if scenario == "managed-catalog" {
		configOptions = []map[string]any{
			{
				"type":         "select",
				"id":           "opt-model",
				"category":     "model",
				"currentValue": "generic-model-1",
				"options": []map[string]string{
					{"value": "generic-model-1"},
					{"value": "generic-model-2"},
				},
			},
			{
				"type":         "select",
				"id":           "opt-think",
				"category":     "thought_level",
				"currentValue": "low",
				"options": []map[string]string{
					{"value": "low"},
					{"value": "high"},
				},
			},
			{"id": "opt-mode", "category": "mode", "currentValue": "default"},
		}
	}
	send(framing.ResultResponse{
		Version: framing.RPCVersion,
		ID:      id,
		Result: map[string]any{
			"sessionId":     "acp-sess-1",
			"configOptions": configOptions,
		},
	})
}

// handleSessionResume acknowledges reopening the saved session identifier.
func handleSessionResume(send func(any), id jsontext.Value) {
	send(framing.ResultResponse{
		Version: framing.RPCVersion,
		ID:      id,
		Result: map[string]any{
			"sessionId": "acp-sess-1",
		},
	})
}

// handleSessionLoad replays one historical update before replying so tests verify replay suppression.
func handleSessionLoad(send func(any), id jsontext.Value) {
	// Replay historical updates before replying to session/load; driver must suppress them.
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": "acp-sess-1",
			"update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": "REPLAYED_HISTORY_MUST_NOT_APPEAR"},
			},
		},
	})
	send(framing.ResultResponse{
		Version: framing.RPCVersion,
		ID:      id,
		Result:  map[string]any{},
	})
}

// handleSetConfigOpt records applied config option values and acknowledges the update.
func handleSetConfigOpt(send func(any), id, params jsontext.Value) {
	var body struct {
		ConfigID string `json:"configId"`
		Value    string `json:"value"`
	}
	if err := json.Unmarshal(params, &body); err == nil {
		recordLine(metaFile, body.ConfigID+"="+body.Value)
	}
	send(framing.ResultResponse{
		Version: framing.RPCVersion,
		ID:      id,
		Result:  map[string]any{},
	})
}

// handlePrompt executes one scenario turn including permission checks, streaming chunks, and settlement.
func handlePrompt(
	ctx context.Context,
	send func(any),
	id, params jsontext.Value,
	scenario string,
	cancelCh <-chan struct{},
	permReplyCh <-chan framing.Envelope,
) {
	var body struct {
		Prompt []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
	}
	_ = json.Unmarshal(params, &body)
	var userText string
	for i, block := range body.Prompt {
		if strings.Contains(block.Text, "<system_instructions>") {
			if i > 0 && strings.HasPrefix(block.Text, "\n\n<system_instructions>\n") {
				recordLine(metaFile, "first_prompt_instructions")
			}
			continue
		}
		userText = taskOrCommand(block.Text, "/fixture native turn")
	}

	switch scenario {
	case "hold-and-cancel":
		sendChunk(send, "agent_message_chunk", "working")
		<-cancelCh
		send(framing.ResultResponse{
			Version: framing.RPCVersion,
			ID:      id,
			Result:  map[string]any{"stopReason": submission.StopReasonCancelled},
		})
		return
	case "stall-cancel":
		sendChunk(send, "agent_message_chunk", "stalling")
		select {}
	case "spawn-child":
		spawnDetachedChild(ctx)
		sendChunk(send, "agent_message_chunk", "child spawned")
		send(framing.ResultResponse{
			Version: framing.RPCVersion,
			ID:      id,
			Result:  map[string]any{"stopReason": "end_turn"},
		})
		return
	}

	// Verify unknown server request gets -32601 without stalling.
	send(framing.Request{
		Version: framing.RPCVersion,
		ID:      9001,
		Method:  "vendor/unknown_rpc",
		Params:  map[string]any{},
	})
	unknownResp := <-permReplyCh
	if len(unknownResp.Error) != 0 {
		recordLine(metaFile, "unknown_rpc_rejected")
	}

	// Verify non-interactive permission request resolution.
	send(framing.Request{
		Version: framing.RPCVersion,
		ID:      9002,
		Method:  framing.MethodRequestPermission,
		Params: map[string]any{
			"sessionId": "acp-sess-1",
			"toolCall":  map[string]any{"toolCallId": "tc-1", "title": "bash"},
			"options": []map[string]any{
				{"optionId": "allow-1", "kind": "allow_once", "name": "Allow"},
			},
		},
	})
	permResp := <-permReplyCh
	if strings.Contains(string(permResp.Result), `"allow-1"`) {
		recordLine(metaFile, "permission_allowed")
	}

	// Stream coalesced thinking, tool_call, tool_result, and coalesced text.
	sendChunk(send, "agent_thought_chunk", "**plan ")
	sendChunk(send, "agent_thought_chunk", "ready**: _check_ **/*.go and *test*.go")
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": "acp-sess-1",
			"update": map[string]any{
				"sessionUpdate": "tool_call",
				"toolCallId":    "tc-1",
				"title":         "bash",
				"rawInput":      map[string]any{"command": "echo ok"},
			},
		},
	})
	completedTool := map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "tc-1",
		"status":        "completed",
		"rawOutput":     "ok",
		"content":       jsontext.Value(`[{"type":"content","content":{"type":"text","text":"preview"}}]`),
	}
	if userText == "hello acp" {
		// Vendor metadata makes this tool update large without changing its visible result.
		const metadataBytes = 16 << 20
		completedTool["_meta"] = map[string]string{"fixture/trace": strings.Repeat("x", metadataBytes)}
	}
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params:  map[string]any{"sessionId": "acp-sess-1", "update": completedTool},
	})
	// Interleave a delayed search query with an already completed patch replay.
	for _, update := range []string{
		`{"sessionUpdate":"tool_call","toolCallId":"search","title":"web_search","status":"in_progress"}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"search","rawInput":{"query":"late-query"}}`,
		`{"sessionUpdate":"tool_call","toolCallId":"patch","title":"apply_patch","status":"completed",` +
			`"content":[{"type":"diff","path":"a.go","oldText":"before-edit","newText":"after-edit"}]}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"search","status":"failed","content":[` +
			`{"type":"content","content":{"type":"text","text":"search-error"}},{"type":"terminal","terminalId":"term-42"}]}`,
	} {
		send(framing.Notification{
			Version: framing.RPCVersion,
			Method:  framing.MethodSessionUpdate,
			Params:  map[string]any{"sessionId": "acp-sess-1", "update": jsontext.Value(update)},
		})
	}
	sendChunk(send, "agent_message_chunk", "reply: ")
	sendChunk(send, "agent_message_chunk", userText)

	send(framing.ResultResponse{
		Version: framing.RPCVersion,
		ID:      id,
		Result:  map[string]any{"stopReason": "end_turn"},
	})

	// Send unsolicited idle update after settlement to verify idle suppression.
	sendChunk(send, "agent_message_chunk", "IDLE_NOISE_IGNORED")
}

// sendChunk emits one ACP session/update text or thinking chunk notification.
func sendChunk(send func(any), kind, text string) {
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": "acp-sess-1",
			"update": map[string]any{
				"sessionUpdate": kind,
				"content":       map[string]any{"type": "text", "text": text},
			},
		},
	})
}

// spawnDetachedChild starts a child process in a new session to verify launch-marker process-tree teardown.
func spawnDetachedChild(ctx context.Context) {
	exe := os.Getenv("ACP_FIXTURE_EXE")
	if exe == "" {
		return
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestACPFixtureChild$")
	cmd.Env = append(os.Environ(), ChildDispatchEnv+"=1", "GORACE=atexit_sleep_ms=0")
	//nolint:exhaustruct_v5 // The detached child inherits all OS attributes except its session.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return
	}
	recordLine(childPidsFile, strconv.Itoa(cmd.Process.Pid))
}

// recordLine appends one diagnostic line to a fixture observation file in the peer's working directory.
func recordLine(path, line string) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintln(f, line)
}

// taskOrCommand distinguishes a native command from ordinary input at the peer boundary.
func taskOrCommand(text, command string) string {
	task := harness.Task(text)
	if text != command && task == command {
		return "native command was modified"
	}
	return task
}
