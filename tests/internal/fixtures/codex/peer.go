//go:build integration

package codex

import (
	"bufio"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/n-r-w/subfleet/tests/internal/harness"

	"github.com/stretchr/testify/require"
)

// RunPeer serves the scripted protocol only when launched by its private wrapper.
func RunPeer(t *testing.T) {
	// Arrange the native project and the private request transcript.
	scenario, err := os.ReadFile("scenario")
	require.NoError(t, err)
	dir, err := os.Getwd()
	require.NoError(t, err)
	if string(scenario) == "workspace" {
		dir, err = filepath.EvalSymlinks(dir)
		require.NoError(t, err)
	}
	log, err := os.OpenFile("codex-requests", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, log.Close()) })
	thread := filepath.Base(dir) + "-" + os.Getenv("SUBFLEET_SESSION_ID")
	nativeState := filepath.Join(os.Getenv("CODEX_HOME"), thread+".thread")
	scanner := bufio.NewScanner(os.Stdin)
	var step, turn int
	var prompt, steerID, steerText string

	// Act on each app-server request, including responses and notifications emitted out of order.
	for scanner.Scan() {
		var request map[string]any
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &request))
		method, _ := request["method"].(string)
		params, _ := request["params"].(map[string]any)
		reply := func(result any) { codexFrame(t, map[string]any{"id": request["id"], "result": result}) }
		_, err := fmt.Fprintln(log, method)
		require.NoError(t, err)

		// Assert negotiation precedes acquisition and that requests carry their native identities.
		switch method {
		case "initialize":
			require.Zero(t, step)
			require.Equal(t, map[string]any{"experimentalApi": true}, params["capabilities"])
			if string(scenario) == "initialize-refusal" {
				codexFrame(t, map[string]any{"id": request["id"], "error": map[string]any{
					"code": -32001, "message": "unsupported handshake!\nsecond line.",
				}})
			} else {
				reply(map[string]any{"userAgent": "fixture"})
			}
		case "initialized":
			require.Equal(t, 1, step)
			require.NotContains(t, request, "id")
		case "thread/start", "thread/resume":
			codexRecordInstructions(t, method, params["developerInstructions"])
			require.Equal(t, 2, step)
			require.Equal(t, dir, params["cwd"])
			require.Equal(t, "never", params["approvalPolicy"])
			require.Equal(t, "read-only", params["sandbox"])
			if string(scenario) == "cli-model" {
				require.NotContains(t, params, "model")
			} else {
				require.Equal(t, "fixture-model", params["model"])
			}
			returned := thread
			if method == "thread/resume" {
				require.Equal(t, thread, params["threadId"])
				require.Equal(t, true, params["excludeTurns"])
				_, stateErr := os.Stat(nativeState)
				require.NoError(t, stateErr)
				turn = 100
				if string(scenario) == "wrong-resume" {
					returned = "foreign-thread"
				}
			} else {
				require.NoError(t, os.WriteFile(nativeState, nil, 0o600))
			}
			reply(map[string]any{"thread": map[string]any{"id": returned}})
		case "turn/start":
			require.GreaterOrEqual(t, step, 3)
			require.Equal(t, thread, params["threadId"])
			require.Equal(t, dir, params["cwd"])
			require.Equal(t, "never", params["approvalPolicy"])
			require.Equal(t, "high", params["effort"])
			if string(scenario) == "cli-model" {
				require.NotContains(t, params, "model")
			}
			require.Equal(t, map[string]any{"type": "readOnly", "networkAccess": false}, params["sandboxPolicy"])
			prompt = harness.Task(codexInput(t, params))
			if prompt == "alpha" {
				codexApproval(t, scanner)
			}
			turn++
			id := strconv.Itoa(turn)
			codexTerminal(t, "foreign-thread", id, "completed", "wrong thread")
			codexTerminal(t, thread, "foreign-turn", "completed", "wrong turn")
			switch prompt {
			case "hold", "refuse-steer", "wrong-steer", "exit-on-steer", "exit-on-stop", "lose-on-stop",
				"stop-pending-delivery", "natural-pending-delivery", "fault-pending-delivery",
				"correlate-before", "correlate-after", "no-correlation", "stale-summary", "internal-steer-error", "watch-tools",
				"inactive-before-terminal", "terminal-before-refusal", "independent-refusal", "inactive-no-terminal":
				if prompt == "correlate-before" {
					codexItem(t, "item/started", thread, id, codexMessage("open-old", "", "final_answer"))
				}
				if prompt == "watch-tools" {
					codexItem(t, "item/started", thread, id, watchCommand(dir))
					codexItem(t, "item/started", thread, id, watchSearch(""))
				}
				codexTerminal(t, thread, id, "inProgress", "not a terminal response")
				reply(map[string]any{"turn": map[string]any{"id": id}})
			case "malformed-start":
				codexTerminal(t, thread, id, "completed", "not accepted")
				reply(map[string]any{"turn": map[string]any{"id": ""}})
			case "provider-fails":
				reply(map[string]any{"turn": map[string]any{"id": id}})
				codexTerminal(t, thread, id, "failed", "")
			case "structured-error":
				reply(map[string]any{"turn": map[string]any{"id": id}})
				codexStructuredError(t, thread, id)
			case "interrupted-error":
				reply(map[string]any{"turn": map[string]any{"id": id}})
				codexInterruptedError(t, thread, id)
			case "phases", "commentary-only", "unphased":
				reply(map[string]any{"turn": map[string]any{"id": id}})
				codexPhases(t, thread, id, prompt)
			default:
				answer := prompt
				if prompt == "cold" {
					previous, stateErr := os.ReadFile(nativeState)
					require.NoError(t, stateErr)
					answer += " after " + string(previous)
				}
				require.NoError(t, os.WriteFile(nativeState, []byte(prompt), 0o600))
				if string(scenario) == "context-usage" {
					used := 12345
					totalTokens, inputTokens, outputTokens, cachedTokens := 99999, 80000, 19999, 45000
					if prompt == "zero" {
						used = 0
						totalTokens, inputTokens, outputTokens, cachedTokens = 112000, 90000, 22000, 50000
					}
					codexFrame(t, map[string]any{
						"method": "thread/tokenUsage/updated",
						"params": map[string]any{
							"threadId": thread,
							"tokenUsage": map[string]any{
								"last": map[string]any{"totalTokens": used},
								"total": map[string]any{
									"totalTokens":       totalTokens,
									"inputTokens":       inputTokens,
									"outputTokens":      outputTokens,
									"cachedInputTokens": cachedTokens,
								},
								"modelContextWindow": 128000,
							},
						},
					})
				}
				codexText(t, thread, id, "early "+prompt)
				codexTerminal(t, thread, id, "completed", answer)
				reply(map[string]any{"turn": map[string]any{"id": id}})
			}
		case "turn/steer":
			require.NotContains(t, params, "cwd")
			id := strconv.Itoa(turn)
			require.Equal(t, thread, params["threadId"])
			require.Equal(t, id, params["expectedTurnId"])
			message := codexInput(t, params)
			switch prompt {
			case "refuse-steer":
				codexText(t, thread, id, "prior progress")
				codexTerminal(t, thread, id, "completed", "prior result")
				codexFrame(t, map[string]any{"id": request["id"], "error": map[string]any{
					"code":    -32000,
					"message": "no active turn!\nsecond line.",
					"data":    map[string]any{"detail": "original!"},
				}})
			case "exit-on-steer":
				codexText(t, thread, id, "prior progress before loss")
				require.NoError(t, os.Stdin.Close())
				codexFrame(
					t,
					map[string]any{"id": "pending-approval", "method": "item/commandExecution/requestApproval"},
				)
				fmt.Fprintln(os.Stderr, "exited before steer acknowledgment!\nsecond line.")
				os.Exit(25)
			case "internal-steer-error":
				codexText(t, thread, id, "prior progress before internal error")
				codexFrame(t, map[string]any{"id": request["id"], "error": map[string]any{
					"code": -32603, "message": "failed to steer turn: routing reply lost!\nsecond line.",
				}})
				codexTerminal(t, thread, id, "completed", "no proven delivery")
			case "stop-pending-delivery", "natural-pending-delivery", "fault-pending-delivery":
				steerID, _ = params["clientUserMessageId"].(string)
				require.NotEmpty(t, steerID)
				steerText = message
				codexAssistant(t, thread, id, codexMessage("prior", "prior final answer", "final_answer"))
				reply(map[string]any{"turnId": id})
				codexGateSteer(t, scanner)
			case "wrong-steer":
				codexText(t, thread, id, "prior progress before wrong reply")
				reply(map[string]any{"turnId": "foreign-turn"})
				codexTerminal(t, thread, id, "completed", "not attributable")
			default:
				clientID, _ := params["clientUserMessageId"].(string)
				codexSteer(t, thread, id, prompt, message, clientID, func() { reply(map[string]any{"turnId": id}) })
			}
		case "turn/interrupt":
			id := strconv.Itoa(turn)
			require.Equal(t, thread, params["threadId"])
			require.Equal(t, id, params["turnId"])
			if prompt == "exit-on-stop" {
				reply(map[string]any{})
				fmt.Fprintln(os.Stderr, "original process stderr!\nsecond line.")
				os.Exit(24)
			}
			if prompt == "lose-on-stop" {
				require.NoError(t, os.Stdout.Close())
				continue
			}
			switch prompt {
			case "inactive-before-terminal", "terminal-before-refusal", "independent-refusal", "inactive-no-terminal":
				codexStopCrossing(t, thread, id, prompt, request["id"])
			case "stop-pending-delivery", "natural-pending-delivery", "fault-pending-delivery":
				codexUserItem(t, thread, id, steerID, steerText)
				codexAssistant(t, thread, id, codexMessage("unowned", "unconfirmed output", "final_answer"))
				codexStopPendingDelivery(t, thread, id, prompt, request["id"])
			default:
				codexText(t, thread, id, "drained text")
				codexTerminal(t, thread, id, "interrupted", "")
				reply(map[string]any{})
			}
		default:
			t.Fatalf("unexpected app-server request: %s", scanner.Bytes())
		}
		step++
	}
	require.NoError(t, scanner.Err())
}

// codexInput verifies the submitted shape and extracts the only text input.
func codexInput(t *testing.T, params map[string]any) string {
	t.Helper()
	input, ok := params["input"].([]any)
	require.True(t, ok)
	require.Len(t, input, 1)
	item, ok := input[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "text", item["type"])
	require.Equal(t, []any{}, item["text_elements"])
	text, ok := item["text"].(string)
	require.True(t, ok)
	return text
}

// codexApproval verifies that a server request is declined before the turn acknowledgment.
func codexApproval(t *testing.T, scanner *bufio.Scanner) {
	t.Helper()
	const id = "approval-request"
	codexFrame(
		t,
		map[string]any{"id": id, "method": "item/commandExecution/requestApproval", "params": map[string]any{}},
	)
	require.True(t, scanner.Scan())
	var reply map[string]any
	require.NoError(t, json.Unmarshal(scanner.Bytes(), &reply))
	require.Equal(t, map[string]any{"id": id, "jsonrpc": "2.0", "result": map[string]any{"decision": "decline"}}, reply)
}

// codexFrame writes one JSON-RPC record on the fixture's stdout.
func codexFrame(t *testing.T, record map[string]any) {
	t.Helper()
	data, err := json.Marshal(record)
	require.NoError(t, err)
	_, err = fmt.Fprintln(os.Stdout, string(data))
	require.NoError(t, err)
}

// codexText emits a completed assistant message for one native turn.
func codexText(t *testing.T, thread, turn, text string) {
	t.Helper()
	codexAssistant(t, thread, turn, codexMessage("text-"+turn+"-"+text, text, ""))
}

// codexTerminal emits a terminal snapshot, optionally with a final assistant message.
func codexTerminal(t *testing.T, thread, id, status, text string) {
	t.Helper()
	turn := map[string]any{"id": id, "status": status}
	if text != "" {
		turn["items"] = []any{codexMessage("snapshot-"+id, text, "")}
	}
	if status == "failed" {
		turn["error"] = map[string]any{"message": "provider failed!\nsecond line.", "additionalDetails": " details. "}
	}
	codexFrame(
		t,
		map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": thread, "turn": turn}},
	)
}
