//go:build integration

package tests

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// prepareCodex installs an executable that can only run the test-owned app-server peer.
func prepareCodex(_ context.Context, h *harness, _ struct{}) (any, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	native := filepath.Join(h.dir, "native")
	if err := os.Mkdir(native, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(native, "version"), []byte("codex-cli 0.172.0\n"), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(h.dir, codexInstructionFile), nil, 0o600); err != nil {
		return nil, err
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	const wrapper = `#!/bin/sh
set -eu
[ "$CODEX_HOME" = %s ]
if [ "$#" = 1 ] && [ "$1" = --version ]; then
  exec /bin/cat "$CODEX_HOME/version"
fi
[ "$#" = 4 ] && [ "$1" = -c ] && [ "$2" = fixture=true ] && [ "$3" = app-server ] && [ "$4" = --stdio ]
[ "$SUBFLEET_CALLER" = worker ] && [ "$SUBFLEET_DEPTH" = 1 ] && [ -n "$SUBFLEET_SESSION_ID" ]
printf '%%s\n' "$$" >> codex-pids
GORACE=atexit_sleep_ms=0 CODEX_FIXTURE_PEER=1 exec %s -test.run='^TestCodexFixturePeer$'
`
	return nil, os.WriteFile(filepath.Join(h.dir, "codex-fixture"),
		fmt.Appendf(nil, wrapper, quote(native), quote(exe)), 0o700)
}

// codexWorkdir creates a separate project directory and selects the peer's behavior.
func codexWorkdir(_ context.Context, h *harness, in struct {
	Scenario string `json:"scenario"`
},
) (any, error) {
	cwd, err := os.MkdirTemp(h.dir, "codex-project-")
	if err != nil {
		return nil, err
	}
	return map[string]string{"cwd": cwd}, os.WriteFile(filepath.Join(cwd, "scenario"), []byte(in.Scenario), 0o600)
}

// codexVersion changes the private executable's reported version before a cold launch.
func codexVersion(_ context.Context, h *harness, in struct {
	Version string `json:"version"`
},
) (any, error) {
	return nil, os.WriteFile(filepath.Join(h.dir, "native", "version"), []byte(in.Version+"\n"), 0o600)
}

// observeCodex reports native requests and whether all recorded leaders were released.
func observeCodex(_ context.Context, _ *harness, in struct {
	CWD           string `json:"cwd"`
	AwaitSteerAck bool   `json:"await_steer_ack"`
	AwaitRelease  bool   `json:"await_release"`
},
) (any, error) {
	if in.AwaitSteerAck {
		_, err := os.Stat(filepath.Join(in.CWD, codexSteerAck))
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(in.CWD, "codex-requests"))
	if err != nil {
		return nil, err
	}
	pids, err := os.ReadFile(filepath.Join(in.CWD, "codex-pids"))
	if err != nil {
		return nil, err
	}
	gone, err := allFixtureProcessesGone(string(pids))
	if err != nil {
		return nil, err
	}
	if in.AwaitRelease && !gone {
		return nil, errors.New("Codex fixture process has not been released")
	}
	return map[string]any{"requests": strings.Fields(string(data)), "gone": gone}, nil
}

// TestCodexFixturePeer serves the scripted protocol only when launched by its private wrapper.
func TestCodexFixturePeer(t *testing.T) {
	if os.Getenv("CODEX_FIXTURE_PEER") != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	// Arrange the native project and the private request transcript.
	scenario, err := os.ReadFile("scenario")
	require.NoError(t, err)
	dir, err := os.Getwd()
	require.NoError(t, err)
	log, err := os.OpenFile("codex-requests", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, log.Close()) })
	thread := filepath.Base(dir)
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
			require.Equal(t, "fixture-model", params["model"])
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
			require.Equal(t, map[string]any{"type": "readOnly", "networkAccess": false}, params["sandboxPolicy"])
			prompt = codexInput(t, params)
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
				"correlate-before", "correlate-after", "no-correlation", "stale-summary", "internal-steer-error",
				"inactive-before-terminal", "terminal-before-refusal", "independent-refusal", "inactive-no-terminal":
				if prompt == "correlate-before" {
					codexItem(t, "item/started", thread, id, codexMessage("open-old", "", "final_answer"))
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
				codexText(t, thread, id, "early "+prompt)
				codexTerminal(t, thread, id, "completed", answer)
				reply(map[string]any{"turn": map[string]any{"id": id}})
			}
		case "turn/steer":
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
