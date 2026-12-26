//go:build integration

package codex

import (
	"encoding/json/jsontext"
	"strings"
	"testing"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// codexMessage constructs a flat assistant item emitted by either release.
func codexMessage(id, text, phase string) map[string]any {
	item := map[string]any{"type": "agentMessage", "id": id, "text": text, "phase": nil}
	if phase != "" {
		item["phase"] = phase
	}
	return item
}

// codexItem writes an item event with the native thread and turn identities.
func codexItem(t *testing.T, method, thread, turn string, item map[string]any) {
	t.Helper()
	codexFrame(t, map[string]any{"method": method, "params": map[string]any{
		"threadId": thread, "turnId": turn, "item": item,
	}})
}

// codexAssistant emits the native start and completion of an assistant item.
func codexAssistant(t *testing.T, thread, turn string, item map[string]any) {
	t.Helper()
	codexItem(t, "item/started", thread, turn, item)
	codexItem(t, "item/completed", thread, turn, item)
}

// codexUserItem marks the point at which the native turn records the steer input.
func codexUserItem(t *testing.T, thread, turn, clientID, text string) {
	t.Helper()
	item := map[string]any{
		"type": "userMessage", "id": "user-" + clientID, "clientId": clientID,
		"content": []map[string]any{{"type": "text", "text": text, "text_elements": []any{}}},
	}
	codexItem(t, "item/started", thread, turn, item)
	codexItem(t, "item/completed", thread, turn, item)
}

// codexSnapshot sends a terminal result separately from the live item stream.
func codexSnapshot(t *testing.T, thread, id, view string, items ...map[string]any) {
	t.Helper()
	if items == nil {
		items = []map[string]any{}
	}
	codexFrame(t, map[string]any{"method": "turn/completed", "params": map[string]any{
		"threadId": thread, "turn": map[string]any{"id": id, "status": "completed", "itemsView": view, "items": items},
	}})
}

// codexPhases exercises explicit phases alongside genuinely unphased text and two native terminal shapes.
func codexPhases(t *testing.T, thread, id, scenario string) {
	t.Helper()
	const end = "item/completed"
	switch scenario {
	case "phases":
		codexItem(t, end, thread, id, codexMessage("final", " explicit final ", "final_answer"))
		legacy := codexMessage("legacy", "other unphased", "")
		codexItem(t, end, thread, id, legacy)
		codexItem(t, end, thread, id, codexMessage("partial", "partial answer", "partial_answer"))
		codexItem(t, end, thread, id, codexMessage("comment", "last commentary", "commentary"))
		// A terminal snapshot can carry a large user item alongside short assistant items.
		const userTextBytes = 16 << 20
		codexSnapshot(t, thread, id, "summary", legacy, map[string]any{
			"type": "userMessage",
			"id":   "large-user",
			"content": []map[string]any{{
				"type":          "text",
				"text":          strings.Repeat("x", userTextBytes),
				"text_elements": []any{},
			}},
		})
	case "commentary-only":
		codexItem(t, end, thread, id, codexMessage("comment", "still working", "commentary"))
		codexSnapshot(t, thread, id, "notLoaded")
	case "unphased":
		codexItem(t, end, thread, id, codexMessage("legacy", " legacy answer ", ""))
		codexItem(t, end, thread, id, codexMessage("comment", "still working", "commentary"))
		codexSnapshot(t, thread, id, "notLoaded")
	}
}

// watchWorkflowRead emits a normalized read candidate with intentionally opaque wire metadata.
func watchWorkflowRead(t *testing.T, thread, id string) {
	t.Helper()
	const runID = "watch-opaque-run"
	call := map[string]any{
		"type": "mcpToolCall", "id": "watch-workflow", "server": "subfleet", "tool": "workflow_inspect",
		"arguments": map[string]any{"run_id": runID},
	}
	codexItem(t, "item/started", thread, id, call)
	call["status"] = "completed"
	call["result"] = jsontext.Value(`{"structuredContent":{"run_id":"` + runID +
		`","workflow_id":"review","revision":73991,"status":"active","stage":{"id":"plan","goal":"Plan work"}}}`)
	codexItem(t, "item/completed", thread, id, call)

	// A second inspection fails independently in both the native item and the MCP response.
	call["id"] = "watch-workflow-failed"
	call["status"] = "failed"
	call["error"] = map[string]string{"message": "CODEX_READ_NATIVE"}
	call["result"] = jsontext.Value(
		`{"structuredContent":{"error":"CODEX_READ_REFUSED"},"isError":true,"_meta":{"kept":true}}`,
	)
	codexItem(t, "item/completed", thread, id, call)
}

// codexSteer varies RPC and delivery ordering without changing the native turn ID.
func codexSteer(t *testing.T, thread, id, scenario, message, clientID string, ack func()) {
	t.Helper()
	const end = "item/completed"
	previous := codexMessage("old", "same text", "final_answer")
	switch scenario {
	case "watch-tools":
		ack()
		codexUserItem(t, thread, id, clientID, message)
		file := map[string]any{"type": "fileChange", "id": "watch-file", "changes": []map[string]any{
			{"path": "docs/codex.md", "kind": map[string]any{"type": "add"}, "diff": "not a tool argument"},
			{"path": "notes.md", "kind": map[string]any{"type": "update"}, "diff": "-old\n+NEW_LINE\n"},
		}}
		mcp := map[string]any{
			"type":   "mcpToolCall",
			"id":     "watch-mcp",
			"server": "catalog",
			"tool":   "lookup",
			"arguments": map[string]any{
				"selector": "CODEX_SELECTOR",
				"options":  map[string]any{"exact": true, "id": 42},
			},
		}
		codexItem(t, "item/started", thread, id, file)
		codexItem(t, "item/started", thread, id, mcp)
		command := watchCommand("/fixture")
		command["exitCode"], command["status"], command["aggregatedOutput"] = 2, "failed", "LATE_COMMAND_ERROR"
		codexItem(t, end, thread, id, command)
		search := watchSearch("SEARCH_SUBJECT ...")
		search["action"] = map[string]any{
			"type": "search", "query": nil, "queries": []string{"SEARCH_SUBJECT", "OTHER_SEARCH"},
		}
		search["results"] = jsontext.Value(
			`[{"type":"text_result","snippet":"SEARCH_BODY","future":{"id":9007199254740993,"score":0.1234567890123456789}}]`,
		)
		codexItem(t, end, thread, id, search)
		file["status"] = "completed"
		codexItem(t, end, thread, id, file)
		mcp["status"], mcp["error"] = "failed", map[string]any{"message": "CODEX_MCP_ERROR"}
		mcp["result"] = map[string]any{"content": []map[string]string{{"type": "text", "text": "FAILED_RESULT"}}}
		codexItem(t, end, thread, id, mcp)
		read := map[string]any{"type": "mcpToolCall", "id": "watch-read", "server": "catalog", "tool": "read"}
		codexItem(t, "item/started", thread, id, read)
		read["status"] = "completed"
		read["result"] = map[string]any{
			"content": []map[string]string{
				{"type": "text", "text": "CODEX_OK"},
				{"type": "text", "text": "MORE_DATA"},
			},
			"structuredContent": map[string]any{"nested": map[string]string{"orchestrator_token": "sfo_codex_owner"}},
		}
		codexItem(t, end, thread, id, read)
		label := watchSearch("")
		label["id"] = "watch-label"
		codexItem(t, "item/started", thread, id, label)
		label["query"] = "QUERY_ONLY"
		codexItem(t, end, thread, id, label)
		watchWorkflowRead(t, thread, id)
		codexAssistant(t, thread, id, codexMessage("watch-answer", "CODEX_TOOL_ANSWER", "final_answer"))
		codexSnapshot(t, thread, id, "notLoaded")
	case "no-correlation":
		ack()
		codexUserItem(t, thread, id, "different-client", message)
		codexItem(t, end, thread, id, previous)
		codexSnapshot(t, thread, id, "notLoaded")
	case "correlate-before", "correlate-after", "stale-summary":
		codexUserItem(t, thread, id, "different-client", message)
		codexItem(t, end, thread, id, previous)
		if scenario == "correlate-after" {
			ack()
			codexText(t, thread, id, "after ACK but before delivery")
		}
		codexUserItem(t, thread, id, clientID, message)
		codexItem(t, end, thread, id, previous)
		switch scenario {
		case "correlate-before":
			codexItem(t, end, thread, id, codexMessage("open-old", "late prior item", "final_answer"))
			codexAssistant(t, thread, id, codexMessage("new", "same text", ""))
			codexSnapshot(t, thread, id, "notLoaded")
		case "correlate-after":
			answer := codexMessage("new", "new answer", "final_answer")
			codexAssistant(t, thread, id, answer)
			codexSnapshot(t, thread, id, "summary", answer)
		case "stale-summary":
			codexItem(
				t,
				end,
				thread,
				id,
				codexMessage("unanchored", "completion without an observed start", "final_answer"),
			)
			codexSnapshot(t, thread, id, "summary", previous)
		}
		if scenario != "correlate-after" {
			ack()
		}
	default:
		codexUserItem(t, thread, id, clientID, message)
		codexText(t, thread, id, "early "+harness.Task(message))
		codexSnapshot(t, thread, id, "notLoaded")
		ack()
	}
}

// watchSearch models the same native search item before and after the query is known.
func watchSearch(query string) map[string]any {
	return map[string]any{"type": "webSearch", "id": "watch-search", "query": query}
}

// watchCommand models a command item that starts before steering and fails after delivery.
func watchCommand(cwd string) map[string]any {
	return map[string]any{
		"type":    "commandExecution",
		"id":      "watch-command",
		"command": "printf CODEX_COMMAND",
		"cwd":     cwd,
	}
}

// codexStructuredError sends original provider information in a retry notice and the failed terminal.
func codexStructuredError(t *testing.T, thread, turn string) {
	t.Helper()
	provider := map[string]any{
		"message": " provider failed!\nsecond line. ", "additionalDetails": " details. \n",
		"codexErrorInfo": map[string]any{"httpConnectionFailed": map[string]any{"httpStatusCode": 503}},
	}
	codexFrame(t, map[string]any{"method": "error", "params": map[string]any{
		"threadId": thread, "turnId": turn, "error": provider, "willRetry": true,
	}})
	codexFrame(t, map[string]any{"method": "turn/completed", "params": map[string]any{
		"threadId": thread, "turn": map[string]any{
			"id": turn, "status": "failed", "itemsView": "notLoaded", "items": []any{}, "error": provider,
		},
	}})
}

// codexStopCrossing varies the terminal and refusal order, including a refusal without a terminal.
func codexStopCrossing(t *testing.T, thread, turn, scenario string, id any) {
	t.Helper()
	const natural = "natural answer"
	code, message := -32600, "no active turn to interrupt"
	if scenario == "independent-refusal" {
		code, message = -32603, "independent interrupt fault!\nsecond line."
	}
	if scenario == "terminal-before-refusal" || scenario == "independent-refusal" {
		codexTerminal(t, thread, turn, "completed", natural)
	}
	codexFrame(t, map[string]any{"id": id, "error": map[string]any{"code": code, "message": message}})
	if scenario == "inactive-before-terminal" {
		codexTerminal(t, "foreign-thread", turn, "completed", "wrong thread")
		codexTerminal(t, thread, turn, "completed", natural)
	}
}
