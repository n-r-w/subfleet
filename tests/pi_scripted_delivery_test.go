//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// TestScriptedPiDelivery exercises real Pi's private delivery, mixed wake order, and parked Stop.
func TestScriptedPiDelivery(t *testing.T) {
	t.Parallel()
	scenarios := []string{
		"standalone", "subagent-first", "command-first", "steer", "steer-race", "stop", "spill", "spill-failure",
	}
	for _, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange a managed chat and one gated delegated turn, with a command source only for paired cases.
			paired := scenario != "standalone" && !strings.HasPrefix(scenario, "spill")
			h, peer, task := startScriptedPi(t, paired, scenario == "command-first")
			path := "/api/v1/web/tasks/" + task
			const stream = "task"
			openScriptedPiStream(t, h, stream, task, "")
			ready := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
				return view.Chat != nil && (view.Chat.CanSend || view.Chat.Error != nil)
			})
			require.Nil(t, ready.Chat.Error)
			for _, command := range ready.Chat.Controls.Commands {
				require.NotContains(t, command.Name, "subfleet-wake-")
			}

			// Act by delegating through the actual model-visible MCP tool and doing independent work.
			scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
				map[string]any{"operation_id": "send", "text": "Delegate a task"})
			parent := nextScriptCall(t, peer, pi.ModelPath)
			var input struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			}
			require.NoError(t, json.Unmarshal(parent.Input, &input))
			names := make([]string, 0, len(input.Tools))
			for _, tool := range input.Tools {
				names = append(names, tool.Name)
			}
			require.Contains(t, names, "mcp__subfleet__subagent_start")
			require.NotContains(t, names, "mcp__subfleet__subagent_wait")
			parent.Reply(scriptedReply(scriptedTool("delegate", "mcp__subfleet__subagent_start", map[string]any{
				"subagent":           "worker",
				"cwd":                h.dir,
				"description":        "Fixture child",
				"prompt":             "Produce the worker answer",
				"orchestrator_token": "managed",
			})))
			child := nextScriptCall(t, peer, pi.ChildPath)
			parent = nextScriptCall(t, peer, pi.ModelPath)
			var command pi.ScriptCall
			if paired {
				parent.Reply(
					scriptedReply(
						scriptedTool("background", "bash", map[string]any{"command": peer.Command, "background": true}),
					),
				)
				command = nextScriptCall(t, peer, pi.ShellPath)
				parent = nextScriptCall(t, peer, pi.ModelPath)
			}
			parent.Reply(scriptedReply(scriptedText("Independent work finished")))
			waiting := awaitScriptedPiTask(
				t,
				h,
				stream,
				path,
				func(view operator.WebTaskResponse) bool { return view.Task.Waiting },
			)
			require.EqualValues(t, 1, waiting.Task.Background.Subagents)
			if paired {
				require.EqualValues(t, 1, waiting.Task.Background.Commands)
			}
			if scenario == "stop" {
				assertScriptedPiStop(t, h, peer, task, path, stream, child, command)
				return
			}

			if scenario == "steer" {
				steerScriptedPi(t, h, peer, path, stream, waiting)
			}
			if scenario == "steer-race" {
				assertScriptedSteerRace(t, h, peer, path, stream, waiting, child, command)
				return
			}
			if strings.HasPrefix(scenario, "spill") {
				assertScriptedPiSpill(t, h, peer, path, stream, child, scenario == "spill-failure")
				return
			}

			if scenario == "standalone" {
				assertScriptedWaitRenewal(t, h, peer)
			}

			// Assert the first ready result reaches the model without releasing the other task.
			const childAnswer, commandAnswer = "delivered-child-marker", "delivered-command-marker"
			first, second := childAnswer, commandAnswer
			if scenario == "command-first" {
				first, second = second, first
				command.Reply(map[string]any{"output": commandAnswer, "code": 0})
			} else {
				child.Reply(scriptedReply(scriptedText(childAnswer)))
			}
			parent = nextDeliveryModel(t, h, peer, path)
			require.Contains(t, string(parent.Input), first)
			require.NotContains(t, string(parent.Input), second)
			require.NotContains(t, string(parent.Input), `"disposition"`)
			if paired {
				// Release the sibling after this provider input has already crossed its history cutoff.
				if scenario == "command-first" {
					child.Reply(scriptedReply(scriptedText(childAnswer)))
				} else {
					command.Reply(map[string]any{"output": commandAnswer, "code": 0})
				}
				parent.Reply(scriptedReply(scriptedText("First result used")))
				parent = nextDeliveryModel(t, h, peer, path)
				require.Equal(t, 1, strings.Count(string(parent.Input), first))
				require.Equal(t, 1, strings.Count(string(parent.Input), second))
			}
			parent.Reply(scriptedReply(scriptedText("Using " + childAnswer)))

			// Assert the durable timeline retains the answer but not the private MCP wait.
			settled := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
				return view.Chat != nil && view.Chat.Outcome != nil && view.Task.Background == nil
			})
			raw, err := json.Marshal(settled.Timeline)
			require.NoError(t, err)
			require.Contains(t, string(raw), "Using "+childAnswer)
			require.NotContains(t, string(raw), `"tool":"automatic_wait"`)
			require.NotContains(t, string(raw), `"tool":"subagent_wait"`)
			db, closeDB, err := h.daemon.AcquireSQLDB(t.Context())
			require.NoError(t, err)
			defer func() { require.NoError(t, closeDB()) }()
			var privateReads int
			require.NoError(t, db.QueryRowContext(t.Context(),
				"SELECT count(*) FROM managed_calls WHERE tool='automatic_wait'").Scan(&privateReads))
			require.Positive(t, privateReads)
		})
	}
}

// assertScriptedWaitRenewal waits for durable evidence of renewal before the test releases the child.
func assertScriptedWaitRenewal(t *testing.T, h *runtimeCase, peer pi.Scripted) {
	t.Helper()
	db, closeDB, err := h.daemon.AcquireSQLDB(t.Context())
	require.NoError(t, err)
	defer func() { require.NoError(t, closeDB()) }()
	const query = `SELECT count(*), coalesce(sum(timed_out),0) FROM managed_calls WHERE tool='automatic_wait'`
	const sampleInterval = 20 * time.Millisecond
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		var reads, timeouts int
		require.NoError(collect, db.QueryRowContext(t.Context(), query).Scan(&reads, &timeouts))
		require.GreaterOrEqual(collect, reads, 2)
		require.Positive(collect, timeouts)
	}, harness.Timeout, sampleInterval)
	select {
	case <-peer.ModelCalls:
		t.Fatal("renewing a private wait triggered idle inference")
	default:
	}
}

// steerScriptedPi verifies that parked Steer wakes generation without releasing pending work.
func steerScriptedPi(
	t *testing.T,
	h *runtimeCase,
	peer pi.Scripted,
	path, stream string,
	waiting operator.WebTaskResponse,
) {
	t.Helper()
	const instruction, queued = "steer-while-parked", "ordinary-follow-up"
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/queue", 202,
		map[string]any{"operation_id": "queue", "text": queued})
	parked := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Task.Waiting && view.Chat != nil && len(view.Chat.Controls.Queue) == 1
	})
	item := parked.Chat.Controls.Queue[0]
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202, map[string]any{
		"operation_id": "steer", "text": instruction, "steer_attempt": waiting.Chat.AttemptId,
		"epoch": waiting.Chat.Epoch, "capability_revision": waiting.Chat.Controls.CapabilityRevision,
	})
	resumed := nextDeliveryModel(t, h, peer, path)
	require.Contains(t, string(resumed.Input), instruction)
	require.NotContains(t, string(resumed.Input), queued)
	working := awaitScriptedPiTask(
		t,
		h,
		stream,
		path,
		func(view operator.WebTaskResponse) bool { return !view.Task.Waiting },
	)
	require.Equal(t, waiting.Task.Background, working.Task.Background)
	scriptedHTTP[jsontext.Value](
		t,
		h,
		http.MethodDelete,
		path+"/queue/"+strconv.FormatInt(
			item.Id,
			10,
		)+"?operation_id=withdraw&revision="+strconv.FormatInt(
			item.Revision,
			10,
		),
		202,
		nil,
	)
	resumed.Reply(scriptedReply(scriptedText("Steer accepted before results")))
	awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool { return view.Task.Waiting })
}

// assertScriptedPiSpill releases a large answer and checks both spill outcomes through real Pi.
func assertScriptedPiSpill(
	t *testing.T,
	h *runtimeCase,
	peer pi.Scripted,
	path, stream string,
	child pi.ScriptCall,
	fail bool,
) {
	t.Helper()
	const marker = "large-answer-marker"
	if fail {
		// Replacing the empty spill directory with a file makes even a privileged write fail.
		require.NoError(t, os.Remove(peer.SpillDir))
		require.NoError(t, os.WriteFile(peer.SpillDir, nil, 0o600))
	}
	child.Reply(scriptedReply(scriptedText(marker + strings.Repeat(" a", 15_000))))
	if !fail {
		resumed := nextDeliveryModel(t, h, peer, path)
		files, err := filepath.Glob(filepath.Join(peer.SpillDir, "pi-mcp-*.txt"))
		require.NoError(t, err)
		require.Len(t, files, 1)
		require.Contains(t, string(resumed.Input), files[0])
		data, err := os.ReadFile(files[0])
		require.NoError(t, err)
		require.Contains(t, string(data), marker)
		resumed.Reply(scriptedReply(scriptedText("Read the large answer")))
	}
	settled := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.Outcome != nil && view.Task.Background == nil
	})
	if fail {
		require.EqualValues(t, "failed", *settled.Chat.Outcome)
		require.NotEmpty(t, settled.Chat.Error)
		select {
		case <-peer.ModelCalls:
			t.Fatal("claimed answer was replayed after spill failure")
		default:
		}
	} else {
		require.EqualValues(t, "completed", *settled.Chat.Outcome)
	}
}

// nextDeliveryModel includes the persisted task snapshot when an expected continuation is missing.
func nextDeliveryModel(t *testing.T, h *runtimeCase, peer pi.Scripted, path string) pi.ScriptCall {
	t.Helper()
	select {
	case call := <-peer.ModelCalls:
		return call
	case <-time.After(harness.Timeout):
		view := scriptedHTTP[jsontext.Value](t, h, http.MethodGet, path, 200, nil)
		t.Fatalf("no automatic continuation: %s", view)
		return pi.ScriptCall{}
	}
}

// assertScriptedPiStop verifies Stop cancels both gated processes and retains the unsettled command.
func assertScriptedPiStop(
	t *testing.T,
	h *runtimeCase,
	peer pi.Scripted,
	task, path, stream string,
	calls ...pi.ScriptCall,
) {
	t.Helper()
	// Act by stopping the parked chat through the Operator API.
	scope := scriptedHTTP[operator.WebStopScope](t, h, http.MethodGet, path+"/stop-scope", 200, nil)
	require.EqualValues(t, 1, scope.Descendants)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, "/api/v1/web/stops", 202,
		map[string]any{"operation_id": "stop", "task_id": task, "scope_token": scope.ScopeToken})
	for _, call := range calls {
		select {
		case <-call.Canceled:
		case <-time.After(harness.Timeout):
			t.Fatal("parked process was not canceled")
		}
	}
	// Assert that no provider turn or synthetic result follows the stop.
	stopped := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
		return view.Chat != nil && view.Chat.Outcome != nil && string(*view.Chat.Outcome) == "stopped"
	})
	require.Nil(t, stopped.Task.Background)
	require.False(t, stopped.Task.Waiting)
	require.Len(t, scriptedBashRows(stopped, "tool_call", true), 1)
	require.Empty(t, scriptedBashRows(stopped, "tool_result", false))
	for _, row := range stopped.Timeline {
		if row.Chat != nil && row.Chat.Text != nil {
			require.NotContains(t, *row.Chat.Text, "/subfleet-wake-")
		}
	}
	select {
	case call := <-peer.ModelCalls:
		t.Fatalf("unexpected provider call after Stop: %s", call.Path)
	default:
	}
}
