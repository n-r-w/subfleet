//go:build integration

package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	configenv "github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

const (
	// agyManagedToolScenario emits namespaced MCP observations around real managed invocations.
	agyManagedToolScenario = "managed-tools"
	// agyManagedBridgeEnv supplies a CLI bridge for the in-process daemon's test executable.
	agyManagedBridgeEnv = "MANAGED_CLIENT"
	// agyManagedAlias represents the session-scoped name chosen by the mock ACP peer.
	agyManagedAlias = "subfleet_f5e7b250"
)

// managedCompactionScenario starts a managed peer for compaction capability checks.
const managedCompactionScenario = "managed-compaction"

// Workbench scenario identifiers and advertised ACP values.
const (
	agyWorkbenchScenario  = "managed-workbench"
	agyDefaultModel       = "default-model"
	agyAlternateModel     = "agy-model-2"
	agyLowThinking        = "low"
	agyHighThinking       = "high"
	agyModelOption        = "model"
	agyThinkingOption     = "thinking_level"
	agyWorkbenchImage     = "image-and-steer"
	agyImageRefusalPrompt = "reject attachment"
	agyImageRefusal       = "Attachment rejected: SVG input is not supported by this model."
	agyWorkbenchSkill     = "/fixture check skill"
	agyWorkbenchHold      = "hold"
	agyWorkbenchQueued    = "/fixture keep this paused"
	agyCompactPrompt      = "/compact"
	agyCompactSetup       = "begin workflow"
	agyCompactFollow      = "after idle compaction"
	agyCompactBusy        = "busy reply"
	agyCompactQueued      = "after busy compaction"
	agyCompactLimit       = 100000
	agyCompactPrior       = 72000
	agyCompactStale       = 81000
	agyCompactFresh       = 39000
)

// agyWorkbench scripts startup retries and prompts across managed peer processes.
type agyWorkbench struct {
	// model and thinking are the current select option values.
	model, thinking string
	// active is the prompt awaiting concurrent steer or cancellation.
	active jsontext.Value
	// drain controls the order of native responses on the held dual-ID reply.
	drain *os.File
	// resumed identifies a peer that completed the native resume handshake.
	resumed bool
	// compaction enables the managed native compaction scenario.
	compaction bool
	// bridge is the MCP session used to activate a real workflow.
	bridge *mcp.ClientSession
	// workflowRun identifies guidance that must survive native compaction.
	workflowRun string
	// compactions counts wire requests so the second request can model a refusal.
	compactions int
}

// options advertises the current configuration; failed opens omit the model.
func (w *agyWorkbench) options(empty bool) []map[string]any {
	choice := func(id, category, current, first, second string) map[string]any {
		return map[string]any{
			"type": "select", "id": id, "category": category, "currentValue": current,
			"options": []map[string]string{{"value": first}, {"value": second}},
		}
	}
	thinking := choice(agyThinkingOption, "thought_level", w.thinking, agyLowThinking, agyHighThinking)
	if empty {
		return []map[string]any{thinking}
	}
	return []map[string]any{
		choice(agyModelOption, agyModelOption, w.model, agyDefaultModel, agyAlternateModel),
		thinking,
	}
}

// requireRotatedAgyProof extracts the injected managed bridge proof and ensures each retry rotates it.
func requireRotatedAgyProof(t *testing.T, rawParams jsontext.Value, wantResume bool) {
	t.Helper()
	var params struct {
		Servers   []handshake.MCPServer `json:"mcpServers"`
		SessionID string                `json:"sessionId"`
	}
	require.NoError(t, json.Unmarshal(rawParams, &params))
	require.Len(t, params.Servers, 1)
	if wantResume {
		require.Equal(t, agySessionID, params.SessionID)
	}
	proof := ""
	for _, v := range params.Servers[0].Env {
		if v.Name == configenv.ManagedProofEnv {
			proof = v.Value
		}
	}
	require.NotEmpty(t, proof)
	if prevProof, _ := os.ReadFile(agyProofFile); string(prevProof) == proof {
		t.Fatal("startup retry did not rotate bridge proof")
	}
	require.NoError(t, os.WriteFile(agyProofFile, []byte(proof), 0o600))
}

// open verifies bridge rotation across an empty-catalog retry of either handshake method.
func (w *agyWorkbench) open(t *testing.T, send func(any), req framing.Envelope, empty bool) {
	t.Helper()
	requireRotatedAgyProof(t, req.Params, req.Method == framing.MethodSessionResume)
	// Each startup attempt runs in its own peer process; Subfleet tears down the failed process group before retrying.
	w.bridge = connectAgyBridge(t, req.Params, false)
	const bridgeBound = "bridge-bound:"
	recordLine(metaFile, bridgeBound+req.Method)
	if !empty {
		w.resumed = req.Method == framing.MethodSessionResume
	}
	// The empty command list from a failed handshake must not survive its retry.
	publish := func() {
		commands := []map[string]string{}
		if !empty {
			commands = append(commands, map[string]string{"name": "fixture", "description": "Run fixture"})
		}
		agyManagedToolUpdate(send, map[string]any{
			"sessionUpdate":     "available_commands_update",
			"availableCommands": commands,
		})
	}
	if w.resumed && !w.compaction {
		deferCommands(t, publish)
	} else {
		publish()
	}
	sendAgySession(send, req.ID, agySessionID, w.options(empty))
}

// openStartupStatusScenario logs a TLS timeout and spawns a tracked bridge on attempt 1,
// then gates attempt 2 on commandGate so E2E tests can observe live startup_status and reaped attempt-1 children.
func (w *agyWorkbench) openStartupStatusScenario(
	t *testing.T, send func(any), req framing.Envelope, logPath string, attempt int,
) {
	t.Helper()
	requireRotatedAgyProof(t, req.Params, false)
	if attempt == 1 {
		recordLine(logPath, `failed to get model config: `+
			`Post "https://daily-cloudcode-pa.googleapis.com/v1internal:loadCodeAssist": net/http: TLS handshake timeout`)
		w.bridge = connectAgyBridge(t, req.Params, true)
		recordLine(metaFile, "bridge-bound:"+req.Method)
		sendAgySession(send, req.ID, agyIncompleteSessionID, w.options(true))
		return
	}
	require.NoError(t, syscall.Mkfifo(commandGate, 0o600))
	gate, err := os.OpenFile(commandGate, os.O_RDWR, 0)
	require.NoError(t, err)
	recordLine(requestsFile, agyStartupGateMarker)
	_, readErr := gate.Read(make([]byte, 1))
	_ = gate.Close()
	require.NoError(t, readErr)
	w.bridge = connectAgyBridge(t, req.Params, false)
	recordLine(metaFile, "bridge-bound:"+req.Method)
	sendAgySession(send, req.ID, agySessionID, w.options(false))
}

// deferCommands allows the peer to serve setup requests until the case releases discovery.
func deferCommands(t *testing.T, publish func()) {
	t.Helper()
	require.NoError(t, syscall.Mkfifo(commandGate, 0o600))
	gate, err := os.OpenFile(commandGate, os.O_RDWR, 0)
	require.NoError(t, err)
	go func() {
		if _, readErr := gate.Read(make([]byte, 1)); readErr == nil {
			publish()
		}
		_ = gate.Close()
	}()
}

// setting applies ACP config selections and echoes the full authoritative readback.
func (w *agyWorkbench) setting(t *testing.T, send func(any), req framing.Envelope) {
	t.Helper()
	var params struct {
		ID    string `json:"configId"`
		Value string `json:"value"`
	}
	require.NoError(t, json.Unmarshal(req.Params, &params))
	switch params.ID {
	case agyModelOption:
		w.model = params.Value
	case agyThinkingOption:
		w.thinking = params.Value
	default:
		t.Fatalf("unexpected fixture setting %q", params.ID)
	}
	send(framing.ResultResponse{
		Version: framing.RPCVersion,
		ID:      req.ID,
		Result:  map[string]any{"configOptions": w.options(false)},
	})
}

// prompt responds synchronously so overlapping prompts and cancellation have deterministic boundaries.
func (w *agyWorkbench) prompt(t *testing.T, send func(any), req framing.Envelope) {
	t.Helper()
	var params struct {
		Prompt []struct {
			Type string `json:"type"`
			Text string `json:"text"`
			MIME string `json:"mimeType"`
			Data []byte `json:"data"`
		} `json:"prompt"`
	}
	require.NoError(t, json.Unmarshal(req.Params, &params))
	var text string
	var textBlocks []string
	var instructionBlocks []string
	images := []harness.ImageDigest{}
	for i, block := range params.Prompt {
		switch block.Type {
		case "text":
			textBlocks = append(textBlocks, block.Text)
			if strings.Contains(block.Text, "<system_instructions>") {
				if len(textBlocks) > 1 {
					require.Positive(t, i, "system instructions must not precede user prompt")
					require.True(
						t,
						strings.HasPrefix(block.Text, "\n\n<system_instructions>\n"),
						"system instructions must be separated from preceding text by a blank line",
					)
				}
				instructionBlocks = append(instructionBlocks, block.Text)
				continue
			}
			text = harness.Task(block.Text)
		case "image":
			require.NotEmpty(t, block.Data)
			images = append(images, harness.DigestImage(block.MIME, block.Data))
		}
	}
	if w.drainPrompt(t, send, req.ID, text) {
		return
	}
	if w.compaction && w.compactionPrompt(t, send, req.ID, text, textBlocks, len(params.Prompt)) {
		return
	}
	if len(w.active) != 0 {
		const steerAnswer = "steered: "
		sendUsageUpdate(send, agySessionID)
		sendEndTurn(send, w.active, submission.StopReasonEndTurn)
		w.active = nil
		sendAgyChunk(send, agySessionID, agyAssistantChunk, steerAnswer+text)
		sendEndTurn(send, req.ID, submission.StopReasonEndTurn)
		return
	}
	switch text {
	case agyImageRefusalPrompt:
		require.Len(t, images, 1)
		require.Equal(t, "image/svg+xml", images[0].MediaType)
		send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32602, "message": agyImageRefusal}})
	case agyWorkbenchSkill:
		const (
			skillAnswer = "skill: "
			skillTrace  = "skill-offset-zero"
		)
		require.GreaterOrEqual(t, len(params.Prompt), 2)
		require.Equal(t, "text", params.Prompt[0].Type)
		require.Equal(t, agyWorkbenchSkill, params.Prompt[0].Text)
		require.Len(t, instructionBlocks, 1)
		recordLine(metaFile, skillTrace)
		sendAgyChunk(send, agySessionID, agyAssistantChunk, skillAnswer+text)
		sendEndTurn(send, req.ID, submission.StopReasonEndTurn)
	case agyWorkbenchImage, agyWorkbenchHold:
		w.active = req.ID.Clone()
		const imageAnswer, imageTrace = "images: %d", "image-digests:"
		if text == agyWorkbenchImage {
			raw, err := json.Marshal(images)
			require.NoError(t, err)
			recordLine(metaFile, imageTrace+string(raw))
		}
		sendAgyChunk(send, agySessionID, agyAssistantChunk, fmt.Sprintf(imageAnswer, len(images)))
	case agyWorkbenchQueued:
		require.True(t, w.resumed, "queued follow-up did not use a resumed peer")
		const resumedAnswer = "resumed peer completed queued follow-up"
		sendAgyChunk(send, agySessionID, agyAssistantChunk, resumedAnswer)
		sendEndTurn(send, req.ID, submission.StopReasonEndTurn)
	default:
		t.Fatalf("unexpected Workbench prompt %q", text)
	}
}

// compactionPrompt enforces bare command delivery and records native ordering and workflow continuity.
func (w *agyWorkbench) compactionPrompt(
	t *testing.T, send func(any), id jsontext.Value, text string, blocks []string, blockCount int,
) bool {
	t.Helper()
	var turnUsage map[string]any
	switch text {
	case agyCompactPrompt:
		require.Empty(t, w.active, "compaction reached the peer before the current reply settled")
		require.Equal(t, []string{agyCompactPrompt}, blocks)
		require.Equal(t, 1, blockCount)
		w.compactions++
		recordLine(metaFile, "bare-compact")
		turnUsage = map[string]any{
			"inputTokens": 100, "outputTokens": 50, "cachedReadTokens": 350,
			"cachedWriteTokens": 0, "thoughtTokens": 0, "totalTokens": 500,
		}
		agyCompactionUsage(send, agyCompactStale, 0.18, turnUsage)
		if w.compactions == 2 {
			const rejection = "Conversation is too short to compact."
			sendAgyChunk(send, agySessionID, agyAssistantChunk, rejection)
		}
	case agyCompactSetup:
		w.workflowRun = activateCompactionWorkflow(t, w.bridge)
		turnUsage = map[string]any{
			"inputTokens": 400, "outputTokens": 100, "cachedReadTokens": 1500,
			"cachedWriteTokens": 0, "thoughtTokens": 30, "totalTokens": 2000,
		}
		agyCompactionUsage(send, agyCompactPrior, 0.14, turnUsage)
		sendAgyChunk(send, agySessionID, agyAssistantChunk, "workflow started")
	case agyCompactFollow, agyCompactQueued:
		require.NotEmpty(t, w.workflowRun)
		require.True(t, slices.ContainsFunc(blocks, func(block string) bool {
			return harness.FindRunID(block) == w.workflowRun
		}), "the ordinary turn must carry current workflow guidance")
		if text == agyCompactQueued {
			require.Equal(t, 3, w.compactions, "queue reached the peer before busy compaction")
		}
		recordLine(metaFile, "guidance-continued")
		turnUsage = map[string]any{
			"inputTokens": 200, "outputTokens": 100, "cachedReadTokens": 700,
			"cachedWriteTokens": 0, "thoughtTokens": 0, "totalTokens": 1000,
		}
		agyCompactionUsage(send, agyCompactFresh, 0.25, turnUsage)
		sendAgyChunk(send, agySessionID, agyAssistantChunk, "continued: "+text)
	case agyCompactBusy:
		w.active = id.Clone()
		sendAgyChunk(send, agySessionID, agyAssistantChunk, "busy reply started")
		return true
	default:
		return false
	}
	sendEndTurnWithUsage(send, id, submission.StopReasonEndTurn, turnUsage)
	return true
}

// agyCompactionUsage publishes a scripted footprint, cumulative cost, and live turnUsage
// for native compaction verification.
func agyCompactionUsage(send func(any), used int, costUSD float64, turnUsage map[string]any) {
	agyManagedToolUpdate(send, map[string]any{
		"sessionUpdate": "usage_update",
		"used":          used,
		"size":          agyCompactLimit,
		"cost":          map[string]any{"amount": costUSD, "currency": "USD"},
		"_meta": map[string]any{
			"antigravity": map[string]any{
				"turnUsage": turnUsage,
			},
		},
	})
}

// activateCompactionWorkflow binds a real workflow to the managed test session.
func activateCompactionWorkflow(t *testing.T, bridge *mcp.ClientSession) string {
	t.Helper()
	call := func(name string, args map[string]any) map[string]any {
		result, err := bridge.CallTool(t.Context(), &mcp.CallToolParams{
			Meta: mcp.Meta{}, Name: name, Arguments: args, InputResponses: nil, RequestState: "",
		})
		require.NoError(t, err)
		require.False(t, result.IsError, "%v", result.GetError())
		out, ok := result.StructuredContent.(map[string]any)
		require.True(t, ok)
		return out
	}
	init := call("init", map[string]any{})
	run := call("workflow_activate", map[string]any{
		"orchestrator_token": init["orchestrator_token"], "workflow_id": "sample",
	})
	id, ok := run["run_id"].(string)
	require.True(t, ok)
	return id
}

// cancel concludes the active prompt without closing the fixture process.
func (w *agyWorkbench) cancel(send func(any)) {
	if len(w.active) != 0 {
		sendEndTurn(send, w.active, submission.StopReasonCancelled)
		w.active = nil
	}
}

// connectAgyBridge discovers tools via the stdio bridge supplied by the session handshake.
// When recordChildPID is true, the spawned bridge PID is written to childPidsFile for teardown assertions.
func connectAgyBridge(t *testing.T, params jsontext.Value, recordChildPID bool) *mcp.ClientSession {
	t.Helper()
	var session struct {
		Servers []handshake.MCPServer `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal(params, &session))
	if len(session.Servers) == 0 {
		return nil
	}
	require.Len(t, session.Servers, 1)
	spec := session.Servers[0]
	require.Equal(t, "subfleet", spec.Name)
	command := os.Getenv(agyManagedBridgeEnv)
	require.NotEmpty(t, command)
	cmd := exec.CommandContext(t.Context(), command, spec.Args...)
	cmd.Env = cmd.Environ()
	for _, variable := range spec.Env {
		cmd.Env = append(cmd.Env, variable.Name+"="+variable.Value)
	}
	sdk := mcp.NewClient(
		&mcp.Implementation{
			Name:        "antigravity-fixture",
			Version:     "1",
			Title:       "",
			WebsiteURL:  "",
			Icons:       nil,
			Description: "",
		},
		nil,
	)
	bridge, err := sdk.Connect(t.Context(), &mcp.CommandTransport{
		Command: cmd, TerminateDuration: 0, MaxLineLength: 0,
	}, nil)
	require.NoError(t, err)
	if recordChildPID && cmd.Process != nil {
		recordLine(childPidsFile, strconv.Itoa(cmd.Process.Pid))
	}
	t.Cleanup(func() { _ = bridge.Close() })
	_, err = bridge.ListTools(t.Context(), nil)
	require.NoError(t, err)
	return bridge
}

// runAgyManagedTools echoes successful live MCP calls in Antigravity's lazy ACP format.
func runAgyManagedTools(t *testing.T, send func(any), id jsontext.Value, bridge *mcp.ClientSession) {
	t.Helper()
	call := func(tool string, args map[string]any) map[string]any {
		agyManagedToolUpdate(send, map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    tool,
			"title":         "MCP Tool " + tool,
			"kind":          "execute",
			"status":        "in_progress",
			"rawInput": map[string]any{
				"ServerName": agyManagedAlias,
				"ToolName":   "mcp_" + agyManagedAlias + "_" + tool,
				"Arguments":  args,
			},
		})
		result, err := bridge.CallTool(t.Context(), &mcp.CallToolParams{
			Meta: mcp.Meta{}, Name: tool, Arguments: args, InputResponses: nil, RequestState: "",
		})
		require.NoError(t, err)
		require.False(t, result.IsError, "%s failed: %v", tool, result.GetError())
		agyManagedToolUpdate(send, map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    tool,
			"status":        "completed",
			"rawOutput":     result,
		})
		payload, ok := result.StructuredContent.(map[string]any)
		require.True(t, ok)
		return payload
	}
	cwd, err := os.Getwd()
	require.NoError(t, err)
	init := call("init", map[string]any{})
	token := init["orchestrator_token"]
	run := call("workflow_activate", map[string]any{"orchestrator_token": token, "workflow_id": "sample"})
	child := call("subagent_start", map[string]any{
		"orchestrator_token": token, "subagent": "instructed", "cwd": cwd,
		"description": "managed child", "prompt": "say done",
	})
	call("subagent_wait", map[string]any{
		"orchestrator_token": token, "session_ids": []any{child["session_id"]}, "timeout_seconds": 5,
	})
	call("workflow_exit", map[string]any{
		"orchestrator_token": token, "run_id": run["run_id"], "revision": run["revision"], "reason": "done",
	})
	sendAgyMemoryObservations(send)
	sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "managed tools done")
	sendUsageUpdate(send, "agy-sess-1")
	sendEndTurn(send, id, submission.StopReasonEndTurn)
}

// sendAgyMemoryObservations emits representative native spellings with unique result canaries.
func sendAgyMemoryObservations(send func(any)) {
	for _, call := range []struct {
		id, title, result string
		input             map[string]any
	}{
		{
			id: "memory-recall", title: "mcp_subfleet_memory_recall", result: "EAGER_MEMORY_RESULT_CANARY",
			input: map[string]any{"query": "eagermarker"},
		},
		{
			id: "memory-scan", title: "MCP Tool memory_scan", result: "ALIAS_MEMORY_RESULT_CANARY",
			input: map[string]any{
				"ServerName": agyManagedAlias, "ToolName": "mcp_" + agyManagedAlias + "_memory_scan",
				"Arguments": map[string]any{"query": "aliasmarker"},
			},
		},
		{
			id: "memory-get", title: "MCP Tool memory_get", result: "CANONICAL_MEMORY_RESULT_CANARY",
			input: map[string]any{
				"ServerName": "subfleet", "ToolName": "memory_get",
				"Arguments": map[string]any{"target_id": "canonicalmarker"},
			},
		},
	} {
		agyManagedToolUpdate(send, map[string]any{
			"sessionUpdate": "tool_call", "toolCallId": call.id, "title": call.title,
			"kind": "execute", "status": "in_progress", "rawInput": call.input,
		})
		agyManagedToolUpdate(send, map[string]any{
			"sessionUpdate": "tool_call_update", "toolCallId": call.id, "status": "completed",
			"rawOutput": map[string]any{"content": []map[string]string{{"type": "text", "text": call.result}}},
		})
	}
}

// agyManagedToolUpdate sends a tool observation for the managed fixture session.
func agyManagedToolUpdate(send func(any), update map[string]any) {
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params:  map[string]any{"sessionId": "agy-sess-1", "update": update},
	})
}
