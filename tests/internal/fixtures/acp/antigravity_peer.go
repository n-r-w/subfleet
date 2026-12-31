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
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
)

const (
	// AntigravityPeerDispatchEnv enables the Antigravity ACP peer entry point inside the test binary.
	AntigravityPeerDispatchEnv = "ACP_ANTIGRAVITY_FIXTURE_PEER"

	// Fixture filenames written inside the peer working directory for observations.
	agyArgsFile          = "acp-args"
	agyEnvFile           = "acp-env"
	agyLogPathFile       = "acp-log-paths"
	agyProbeEnvLog       = "probe-env.log"
	agyProofFile         = "acp-last-proof"
	agyStartupGateMarker = "startup_gate_ready"

	// Catalog scenarios distinguish an empty catalog from a logged transport failure.
	agyCatalogRecovers         = "catalog-recovers"
	agyCatalogDown             = "catalog-down"
	agyEmptyCatalogRecovers    = "catalog-empty-recovers"
	agyEmptyCatalogDown        = "catalog-empty-down"
	agyResumeCatalogRecovers   = "resume-catalog-recovers"
	agyResumeCatalogDown       = "resume-catalog-down"
	agyManagedRetryStatusStage = "managed-startup-retry-status"

	// Placeholder scenario notices exercise a turn failure without poisoning the session.
	agyPlaceholderRecovers = "placeholder-recovers"
	agyPlaceholderNotice   = "⚠ failed to construct executor: unknown model key MODEL_PLACEHOLDER_M532: model not found"
	agyPlaceholderAnswer   = "recovered after placeholder"

	// Stop scenarios hold a turn until the peer receives session/cancel.
	agyHoldAndCancel     = "hold-and-cancel"
	agyManagedStopResume = "managed-stop-resume"

	// Delegated steering scenarios exercise real agy 1.6.4 timings, synthetic reverse order, and cancel drain.
	agySteerLegacy       = "steer"
	agySteerEarlyEndTurn = "steer-early-end-turn"
	agySteerAfterUsage   = "steer-after-usage"
	agySteerReverseOrder = "steer-reverse-order"
	agySteerCancelBoth   = "steer-cancel-both"

	// Fixture session IDs and ACP assistant update kind.
	agySessionID           = "agy-sess-1"
	agyAssistantChunk      = "agent_message_chunk"
	agyIncompleteSessionID = "not-ready"
)

// RunAntigravityPeer executes a controlled Antigravity ACP JSON-RPC 2.0 peer on stdin/stdout.
func RunAntigravityPeer(t *testing.T) {
	t.Helper()
	scenarioBytes, _ := os.ReadFile(scenarioFile)
	scenario := strings.TrimSpace(string(scenarioBytes))
	logPath := os.Getenv("ACP_AGY_LOG_FILE")
	if logPath != "" {
		recordLine(agyLogPathFile, logPath)
	}

	var writeMu sync.Mutex
	plainStdout := struct{ io.Writer }{Writer: os.Stdout}
	send := func(msg any) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = framing.WriteFrame(t.Context(), plainStdout, msg)
	}

	cancelCh := make(chan struct{}, 2)
	permReplyCh := make(chan framing.Envelope, 4)
	steerCh := make(chan agyPromptReq, 2)
	var activePromptMu sync.Mutex
	activePrompt := false
	openAttempts, resumeAttempts := countPriorAgyOpens(requestsFile)
	placeholderPending := false
	var bridge *mcp.ClientSession
	workbench := agyWorkbench{
		compaction:  scenario == managedCompactionScenario,
		bridge:      nil,
		workflowRun: "",
		compactions: 0,
		model:       agyDefaultModel,
		thinking:    agyLowThinking,
		active:      nil,
		drain:       nil,
		resumed:     false,
	}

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
			select {
			case permReplyCh <- env:
			default:
			}
			continue
		}
		if env.Method == framing.MethodSessionCancel {
			recordLine(requestsFile, framing.MethodSessionCancel)
			if scenario == agyWorkbenchScenario || workbench.compaction {
				workbench.cancel(send)
				continue
			}
			if scenario == "stall-cancel" {
				_, _ = fmt.Fprintln(os.Stderr, "antigravity peer stalled on cancel")
				continue
			}
			select {
			case cancelCh <- struct{}{}:
			default:
			}
			continue
		}
		recordLine(requestsFile, env.Method)
		switch env.Method {
		case framing.MethodInitialize:
			if scenario == "stall-init" {
				_, _ = fmt.Fprintln(os.Stderr, "antigravity peer stalled on initialize")
				select {}
			}
			handleAgyInitialize(send, env.ID, env.Params, scenario)
		case framing.MethodSessionNew:
			openAttempts++
			if scenario == agyManagedRetryStatusStage {
				workbench.openStartupStatusScenario(t, send, env, logPath, openAttempts)
				continue
			}
			if scenario == agyWorkbenchScenario || workbench.compaction {
				workbench.open(t, send, env, openAttempts == 1)
				continue
			}
			withTLSFailure := scenario == agyCatalogDown || (scenario == agyCatalogRecovers && openAttempts == 1)
			if withTLSFailure || scenario == agyEmptyCatalogDown ||
				(scenario == agyEmptyCatalogRecovers && openAttempts == 1) {
				if withTLSFailure {
					recordLine(logPath, `failed to get model config: `+
						`Post "https://daily-cloudcode-pa.googleapis.com/v1internal:loadCodeAssist": net/http: TLS handshake timeout`)
				}
				sendAgySession(send, env.ID, agyIncompleteSessionID, agyConfigOptions(scenario)[1:])
				continue
			}
			placeholderPending = scenario == agyPlaceholderRecovers && openAttempts == 1
			handleAgySessionNew(send, env.ID, env.Params, agyConfigOptions(scenario))
			if (scenario == agyManagedToolScenario || scenario == agyManagedStopResume) && bridge == nil {
				bridge = connectAgyBridge(t, env.Params, false)
			}
		case framing.MethodSessionResume:
			if scenario == "stall-resume" {
				_, _ = fmt.Fprintln(os.Stderr, "antigravity peer stalled on resume")
				select {}
			}
			resumeAttempts++
			if scenario == agyWorkbenchScenario || workbench.compaction {
				workbench.open(t, send, env, resumeAttempts == 1)
				continue
			}
			options := agyConfigOptions(scenario)
			if scenario == agyResumeCatalogDown || (scenario == agyResumeCatalogRecovers && resumeAttempts == 1) {
				options = options[1:]
			}
			placeholderPending = false
			if scenario == agyPlaceholderRecovers {
				var params struct {
					SessionID string `json:"sessionId"`
				}
				require.NoError(t, json.Unmarshal(env.Params, &params))
				require.NotEmpty(t, params.SessionID)
				recordLine(metaFile, params.SessionID)
			}
			handleAgySessionResume(send, env.ID, env.Params, options)
			if scenario == agyManagedStopResume && bridge == nil {
				bridge = connectAgyBridge(t, env.Params, false)
			}
		case framing.MethodSessionSetConfigOpt:
			if scenario == agyWorkbenchScenario || workbench.compaction {
				workbench.setting(t, send, env)
				continue
			}
			handleSetConfigOpt(send, env.ID, env.Params)
		case framing.MethodSessionPrompt:
			if scenario == agyWorkbenchScenario || workbench.compaction {
				workbench.prompt(t, send, env)
				continue
			}
			req := agyPromptReq{
				id:          env.ID,
				params:      env.Params,
				placeholder: placeholderPending,
			}
			placeholderPending = false
			activePromptMu.Lock()
			if activePrompt && isAgySteerScenario(scenario) {
				activePromptMu.Unlock()
				steerCh <- req
				continue
			}
			activePrompt = true
			activePromptMu.Unlock()
			if scenario == agyManagedToolScenario && bridge != nil {
				runAgyManagedTools(t, send, req.id, bridge)
				activePromptMu.Lock()
				activePrompt = false
				activePromptMu.Unlock()
				continue
			}
			promptScenario := scenario
			if scenario == agyManagedStopResume && resumeAttempts == 0 {
				promptScenario = agyHoldAndCancel
			}
			go func(r agyPromptReq) {
				defer func() {
					activePromptMu.Lock()
					activePrompt = false
					activePromptMu.Unlock()
				}()
				handleAgyPrompt(t.Context(), send, r, promptScenario, logPath, cancelCh, permReplyCh, steerCh)
			}(req)
		}
	}
}

// countPriorAgyOpens counts prior session/new and session/resume calls recorded in the cross-process request trace.
func countPriorAgyOpens(path string) (opens, resumes int) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		switch strings.TrimSpace(line) {
		case framing.MethodSessionNew:
			opens++
		case framing.MethodSessionResume:
			resumes++
		}
	}
	return opens, resumes
}

// agyPromptReq holds one incoming ACP session/prompt JSON-RPC request for scenario handling.
type agyPromptReq struct {
	// id is the JSON-RPC request identifier echoed in the prompt result.
	id jsontext.Value
	// params holds the raw session/prompt parameters from the daemon.
	params jsontext.Value
	// placeholder marks the first prompt of a newly created session, never a resumed session.
	placeholder bool
}

// handleAgyInitialize checks headless clientCapabilities and advertises Antigravity systemPrompt.append.
func handleAgyInitialize(send func(any), id, params jsontext.Value, scenario string) {
	var body struct {
		ClientCapabilities struct {
			FS struct {
				ReadTextFile  bool `json:"readTextFile"`
				WriteTextFile bool `json:"writeTextFile"`
			} `json:"fs"`
			Terminal bool `json:"terminal"`
		} `json:"clientCapabilities"`
	}
	if err := json.Unmarshal(params, &body); err == nil {
		if !body.ClientCapabilities.FS.ReadTextFile &&
			!body.ClientCapabilities.FS.WriteTextFile &&
			!body.ClientCapabilities.Terminal {
			recordLine(metaFile, "headless_caps_ok")
		}
	}
	agentCaps := map[string]any{
		"loadSession": true,
		"sessionCapabilities": map[string]any{
			"resume": map[string]any{},
		},
	}
	if scenario == agyWorkbenchScenario {
		agentCaps["promptCapabilities"] = map[string]bool{"image": true}
	}
	if scenario != "no-meta-append" {
		agentCaps["_meta"] = map[string]any{
			"antigravity": map[string]any{
				"systemPrompt": map[string]any{
					"append": true,
				},
			},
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

// handleAgySessionNew records Antigravity _meta.antigravity.systemPrompt.append and returns configOptions.
func handleAgySessionNew(send func(any), id, params jsontext.Value, options []map[string]any) {
	var body struct {
		SystemPrompt jsontext.Value `json:"systemPrompt"`
		Meta         struct {
			Antigravity struct {
				SystemPrompt struct {
					Append string `json:"append"`
				} `json:"systemPrompt"`
			} `json:"antigravity"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(params, &body); err == nil {
		if body.Meta.Antigravity.SystemPrompt.Append != "" {
			recordLine(metaFile, "agy_meta_append")
		} else {
			recordLine(metaFile, "no_agy_meta_append")
		}
		if len(body.SystemPrompt) == 0 || body.SystemPrompt.Kind() == jsontext.KindNull {
			recordLine(metaFile, "no_std_system_prompt")
		}
	}
	sendAgySession(send, id, agySessionID, options)
}

// handleAgySessionResume records whether _meta was omitted on resume and returns configOptions for re-application.
func handleAgySessionResume(send func(any), id, params jsontext.Value, options []map[string]any) {
	var body struct {
		Meta jsontext.Value `json:"_meta"`
	}
	if err := json.Unmarshal(params, &body); err == nil {
		if len(body.Meta) == 0 || body.Meta.Kind() == jsontext.KindNull {
			recordLine(metaFile, "no_meta_on_resume")
		} else {
			recordLine(metaFile, "meta_sent_on_resume")
		}
	}
	sendAgySession(send, id, agySessionID, options)
}

// sendAgySession responds to session/new or session/resume with the scenario's advertised options.
func sendAgySession(send func(any), id jsontext.Value, sessionID string, options []map[string]any) {
	send(framing.ResultResponse{
		Version: framing.RPCVersion,
		ID:      id,
		Result:  map[string]any{"sessionId": sessionID, "configOptions": options},
	})
}

// agyConfigOptions returns Antigravity's advertised model, thinking_level (category thought_level), and mode options.
func agyConfigOptions(scenario string) []map[string]any {
	const defaultModel, selectType = "default-model", "select"
	model := map[string]any{"id": "model", "category": "model", "currentValue": defaultModel}
	if scenario == agyManagedStopResume {
		model["type"] = selectType
		model["options"] = []map[string]string{
			{"value": defaultModel, "name": "Default model"},
			{"value": "alternate-model", "name": "Alternate model"},
		}
	}
	return []map[string]any{
		model,
		{"id": "thinking_level", "category": "thought_level", "currentValue": "low"},
		{"id": "mode", "category": "mode", "currentValue": "default"},
	}
}

// handleAgyPrompt executes one Antigravity ACP prompt scenario.
func handleAgyPrompt(
	ctx context.Context,
	send func(any),
	req agyPromptReq,
	scenario, logPath string,
	cancelCh <-chan struct{},
	permReplyCh <-chan framing.Envelope,
	steerCh <-chan agyPromptReq,
) {
	promptText := extractPromptText(req.params)
	switch scenario {
	case agyHoldAndCancel, "stall-cancel":
		sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "working")
		select {
		case <-cancelCh:
			sendEndTurn(send, req.id, submission.StopReasonCancelled)
		case <-ctx.Done():
		}
	case "spawn-child-hold":
		spawnDetachedChild(ctx)
		recordLine(requestsFile, "child_spawned")
		sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "child running")
		select {
		case <-cancelCh:
			sendEndTurn(send, req.id, submission.StopReasonCancelled)
		case <-ctx.Done():
		}
	case agySteerLegacy:
		handleAgySteerPrompt(ctx, send, req, steerCh)
	case agySteerEarlyEndTurn:
		handleAgySteerEarlyEndTurn(ctx, send, req, permReplyCh, steerCh)
	case agySteerAfterUsage:
		handleAgySteerAfterUsage(ctx, send, req, steerCh)
	case agySteerReverseOrder:
		handleAgySteerReverseOrder(ctx, send, req, steerCh)
	case agySteerCancelBoth:
		handleAgySteerCancelBoth(ctx, send, req, cancelCh, permReplyCh, steerCh)
	case "permissions":
		handleAgyPermissionsPrompt(ctx, send, req.id, permReplyCh)
	case "context-usage":
		used := 18000
		costAmount := 0.14
		costCurrency := "USD"
		if promptText == "zero" {
			used = 0
			costAmount = 0.25
			costCurrency = "credits"
		}
		send(framing.Notification{
			Version: framing.RPCVersion,
			Method:  framing.MethodSessionUpdate,
			Params: map[string]any{
				"sessionId": "agy-sess-1",
				"update": map[string]any{
					"sessionUpdate": "usage_update",
					"used":          used,
					"size":          50000,
					"cost": map[string]any{
						"amount":   costAmount,
						"currency": costCurrency,
					},
				},
			},
		})
		sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "agy: "+promptText)
		sendEndTurn(send, req.id, submission.StopReasonEndTurn)
	case "antigravity-tokens":
		if promptText == "turn-1" {
			sendAgyTurnUsageUpdate(send, "agy-sess-1", 12000, 1000000, map[string]any{
				"inputTokens": 1000, "outputTokens": 200, "cachedReadTokens": 3000,
				"cachedWriteTokens": 100, "thoughtTokens": 50, "totalTokens": 4300,
			})
			turn1 := map[string]any{
				"inputTokens": 1500, "outputTokens": 500, "cachedReadTokens": 8000,
				"cachedWriteTokens": 200, "thoughtTokens": 120, "totalTokens": 10200,
			}
			sendAgyTurnUsageUpdate(send, "agy-sess-1", 15000, 1000000, turn1)
			sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "agy: "+promptText)
			sendEndTurnWithUsage(send, req.id, submission.StopReasonEndTurn, turn1)
			return
		}
		turn2 := map[string]any{
			"inputTokens": 500, "outputTokens": 300, "cachedReadTokens": 4000,
			"cachedWriteTokens": 0, "thoughtTokens": 80, "totalTokens": 4800,
		}
		sendAgyTurnUsageUpdate(send, "agy-sess-1", 21000, 1000000, turn2)
		sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "agy: "+promptText)
		sendEndTurnWithUsage(send, req.id, submission.StopReasonEndTurn, turn2)
	case "retry-ok":
		sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "⚠ Model produced invalid output.")
		sendUsageUpdate(send, "agy-sess-1")
		sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "recovered answer")
		sendEndTurn(send, req.id, submission.StopReasonEndTurn)
	case "quota-error":
		sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "⚠ Individual quota reached for this model.")
		sendEndTurn(send, req.id, submission.StopReasonEndTurn)
	case "verification-required":
		if logPath != "" {
			f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
			if err == nil {
				_, _ = f.WriteString(
					`{"error":"VALIDATION_REQUIRED",` +
						`"validation_url":"https:\/\/accounts.google.com\/verify?code=abc\u0026s=1"}` + "\n",
				)
				_ = f.Close()
			}
		}
		sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "⚠ Verification Required")
		sendEndTurn(send, req.id, submission.StopReasonEndTurn)
	case agyPlaceholderRecovers:
		text := agyPlaceholderAnswer
		if req.placeholder {
			text = agyPlaceholderNotice
		}
		sendAgyChunk(send, agySessionID, agyAssistantChunk, text)
		sendEndTurn(send, req.id, submission.StopReasonEndTurn)
	case "poisoned":
		sendAgyChunk(
			send,
			"agy-sess-1",
			"agent_message_chunk",
			"⚠ INVALID_ARGUMENT (code 400): INVALID_THINKING_SIGNATURE",
		)
		sendEndTurn(send, req.id, submission.StopReasonEndTurn)
	default:
		handleAgyLifecyclePrompt(send, req.id, promptText)
	}
}

// handleAgyLifecyclePrompt emits normalized mixed-case tool calls, coalesced text, and idle background noise.
func handleAgyLifecyclePrompt(send func(any), id jsontext.Value, promptText string) {
	sendAgyChunk(send, "agy-sess-1", "agent_thought_chunk", "\n\nthinking ")
	sendAgyChunk(send, "agy-sess-1", "agent_thought_chunk", "step\n\n")
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": "agy-sess-1",
			"update": map[string]any{
				"sessionUpdate": "tool_call",
				"toolCallId":    "agy-tc-1",
				"title":         "run_command",
				"kind":          "execute",
				"status":        "in_progress",
				"rawInput": map[string]any{
					"CommandLine":      "echo agy-ok",
					"WorkingDirectory": "/repo",
					"obsolete":         "ACP_OBSOLETE_INPUT",
				},
			},
		},
	})
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": "agy-sess-1",
			"update": map[string]any{
				"sessionUpdate": "tool_call_update",
				"toolCallId":    "agy-tc-1",
				"status":        "completed",
				"rawInput": map[string]any{
					"commandLine": "echo agy-ok",
					"Cwd":         "/repo",
					"options":     map[string]any{"orchestrator_token": "sfo_acp_owner"},
				},
				"rawOutput": map[string]any{
					"combinedOutput": "agy-ok",
					"exitCode":       0,
					"content":        []any{},
					"isError":        true,
				},
			},
		},
	})
	if promptText == "hello agy" {
		// Descriptive search titles and MCP-owned aliases travel through the same session.
		for _, update := range []map[string]any{
			{
				"sessionUpdate": "tool_call", "toolCallId": "search", "kind": "search",
				"title": `"\"repo\" rerank" on Web`, "rawInput": map[string]any{"query": `"repo" rerank`},
			},
			{"sessionUpdate": "tool_call_update", "toolCallId": "search", "title": "Done", "status": "completed"},
			{
				"sessionUpdate": "tool_call", "toolCallId": "foreign", "title": "MCP Tool find", "status": "completed",
				"rawInput": map[string]any{
					"ServerName": "foreign", "ToolName": "find",
					"Arguments": map[string]any{"command": "A", "command_line": "B"},
				},
			},
		} {
			send(framing.Notification{
				Version: framing.RPCVersion,
				Method:  framing.MethodSessionUpdate,
				Params:  map[string]any{"sessionId": "agy-sess-1", "update": update},
			})
		}
	}
	sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "agy: ")
	sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", promptText)
	sendEndTurn(send, id, submission.StopReasonEndTurn)

	// Emit unsolicited idle updates and vendor child_update after settlement; both must be ignored.
	sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "IDLE_NOISE_MUST_BE_IGNORED")
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  "antigravity/session/child_update",
		Params: map[string]any{
			"rootSessionId":  "agy-sess-1",
			"childSessionId": "child-1",
			"state":          "running",
		},
	})
}

// handleAgySteerPrompt waits for a concurrent steer prompt, emits usage_update, and settles the steered prompt.
func handleAgySteerPrompt(
	ctx context.Context, send func(any), first agyPromptReq, steerCh <-chan agyPromptReq,
) {
	sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "pre-steer")
	select {
	case steered := <-steerCh:
		sendUsageUpdate(send, "agy-sess-1")
		sendEndTurn(send, first.id, submission.StopReasonEndTurn)
		steerText := extractPromptText(steered.params)
		sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "steered: "+steerText)
		sendEndTurn(send, steered.id, submission.StopReasonEndTurn)
	case <-ctx.Done():
	}
}

// sendAgyChunk emits one ACP session/update text or thought chunk for sessionID.
func sendAgyChunk(send func(any), sessionID, updateKind, text string) {
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": sessionID,
			"update": map[string]any{
				"sessionUpdate": updateKind,
				"content": map[string]any{
					"type": "text",
					"text": text,
				},
			},
		},
	})
}

// extractPromptText extracts the user text block from a session/prompt request and records trailing instructions.
func extractPromptText(params jsontext.Value) string {
	var body struct {
		Prompt []struct {
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if err := json.Unmarshal(params, &body); err != nil || len(body.Prompt) == 0 {
		return ""
	}
	var userText string
	for i, block := range body.Prompt {
		if strings.Contains(block.Text, "<system_instructions>") {
			if i > 0 && strings.HasPrefix(block.Text, "\n\n<system_instructions>\n") {
				recordLine(metaFile, "first_prompt_instructions")
			}
			continue
		}
		userText = taskOrCommand(block.Text, "/compact")
	}
	return userText
}

// sendUsageUpdate emits an ACP usage_update step boundary notification.
func sendUsageUpdate(send func(any), sessionID string) {
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": sessionID,
			"update": map[string]any{
				"sessionUpdate": "usage_update", "used": 0, "size": 50000,
			},
		},
	})
}

// sendAgyTurnUsageUpdate emits an Antigravity usage_update with _meta.antigravity.turnUsage and no cost.
func sendAgyTurnUsageUpdate(send func(any), sessionID string, used, size int, turnUsage map[string]any) {
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": sessionID,
			"update": map[string]any{
				"sessionUpdate": "usage_update",
				"used":          used,
				"size":          size,
				"_meta": map[string]any{
					"antigravity": map[string]any{
						"turnUsage": turnUsage,
					},
				},
			},
		},
	})
}

// sendEndTurn sends a session/prompt JSON-RPC result with stopReason.
func sendEndTurn(send func(any), id jsontext.Value, stopReason string) {
	sendEndTurnWithUsage(send, id, stopReason, nil)
}

// sendEndTurnWithUsage sends a session/prompt JSON-RPC result with stopReason and optional usage payload.
func sendEndTurnWithUsage(send func(any), id jsontext.Value, stopReason string, usage map[string]any) {
	result := map[string]any{
		"stopReason": stopReason,
	}
	if usage != nil {
		result["usage"] = usage
	}
	send(framing.ResultResponse{
		Version: framing.RPCVersion,
		ID:      id,
		Result:  result,
	})
}
