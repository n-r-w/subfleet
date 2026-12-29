//go:build integration

package acp

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
)

// handleAgyPermissionsPrompt tests interaction_* cancellation and agy.security.warning avoidance.
func handleAgyPermissionsPrompt(
	ctx context.Context, send func(any), id jsontext.Value, permReplyCh <-chan framing.Envelope,
) {
	send(framing.Request{
		Version: framing.RPCVersion,
		ID:      801,
		Method:  framing.MethodRequestPermission,
		Params: map[string]any{
			"sessionId": "agy-sess-1",
			"toolCall": map[string]any{
				"toolCallId": "interaction_confirm_1",
				"title":      "Confirm production deploy?",
				"kind":       "other",
			},
			"options": []map[string]any{
				{"optionId": "yes", "name": "Approve", "kind": "allow_once"},
				{"optionId": "no", "name": "Cancel", "kind": "reject_once"},
			},
		},
	})
	select {
	case reply := <-permReplyCh:
		var permRes struct {
			Outcome struct {
				Outcome string `json:"outcome"`
			} `json:"outcome"`
		}
		if err := json.Unmarshal(reply.Result, &permRes); err == nil &&
			permRes.Outcome.Outcome == requests.OutcomeCancelled {
			recordLine(metaFile, "interaction_canceled")
		}
	case <-ctx.Done():
		return
	}

	send(framing.Request{
		Version: framing.RPCVersion,
		ID:      802,
		Method:  framing.MethodRequestPermission,
		Params: map[string]any{
			"sessionId": "agy-sess-1",
			"toolCall": map[string]any{
				"toolCallId": "call_exec_2",
				"title":      "Run command",
				"kind":       "execute",
			},
			"options": []map[string]any{
				{
					"optionId": "warned",
					"name":     "Risky Once",
					"kind":     "allow_once",
					"_meta":    map[string]any{"agy.security.warning": true},
				},
				{
					"optionId": "safe",
					"name":     "Safe Once",
					"kind":     "allow_once",
				},
			},
		},
	})
	select {
	case reply := <-permReplyCh:
		var permRes struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		if err := json.Unmarshal(reply.Result, &permRes); err == nil &&
			permRes.Outcome.Outcome == requests.OutcomeSelected &&
			permRes.Outcome.OptionID == "safe" {
			recordLine(metaFile, "warning_skipped")
		}
	case <-ctx.Done():
		return
	}

	sendAgyChunk(send, "agy-sess-1", "agent_message_chunk", "permissions ok")
	sendEndTurn(send, id, submission.StopReasonEndTurn)
}

// isAgySteerScenario reports whether scenario routes a concurrent session/prompt to steerCh.
func isAgySteerScenario(scenario string) bool {
	switch scenario {
	case agySteerLegacy, agySteerEarlyEndTurn, agySteerAfterUsage, agySteerReverseOrder, agySteerCancelBoth:
		return true
	default:
		return false
	}
}

// handleAgySteerEarlyEndTurn reproduces agy 1.6.4 returning Turn 1 end_turn immediately without usage_update,
// with an in-progress Turn 1 tool completing after handoff, a Turn 2 permission request, late chunks, and Turn 2 text.
func handleAgySteerEarlyEndTurn(
	ctx context.Context,
	send func(any),
	first agyPromptReq,
	permReplyCh <-chan framing.Envelope,
	steerCh <-chan agyPromptReq,
) {
	// Emit Turn 1 text before the in-progress tool call so tool_call flushes and persists both before subagent_send.
	sendAgyChunk(send, agySessionID, agyAssistantChunk, "pre-chunk ")
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": agySessionID,
			"update": map[string]any{
				"sessionUpdate": "tool_call",
				"toolCallId":    "call_t1_tool",
				"title":         "run_command",
				"kind":          "execute",
				"status":        "in_progress",
				"rawInput":      map[string]any{"commandLine": "echo before-steer"},
			},
		},
	})
	var steered agyPromptReq
	select {
	case steered = <-steerCh:
	case <-ctx.Done():
		return
	}
	// Return Turn 1 end_turn immediately with no intervening usage_update.
	sendEndTurn(send, first.id, submission.StopReasonEndTurn)

	// Request tool permission after Turn 1 end_turn to verify AuthorizePermission transferred to Turn 2.
	send(framing.Request{
		Version: framing.RPCVersion,
		ID:      810,
		Method:  framing.MethodRequestPermission,
		Params: map[string]any{
			"sessionId": agySessionID,
			"toolCall": map[string]any{
				"toolCallId": "call_steer_write_1",
				"title":      "Write findings",
				"kind":       "edit",
			},
			"options": []map[string]any{
				{"optionId": "allow", "name": "Allow Once", "kind": "allow_once"},
			},
		},
	})
	select {
	case reply := <-permReplyCh:
		var permRes struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		if err := json.Unmarshal(reply.Result, &permRes); err == nil &&
			permRes.Outcome.Outcome == requests.OutcomeSelected &&
			permRes.Outcome.OptionID == "allow" {
			recordLine(metaFile, "post_end_turn_perm_ok")
		}
	case <-ctx.Done():
		return
	}

	// Complete the in-progress Turn 1 tool after promotion to prove PriorTurns attributes its result to Turn 1.
	send(framing.Notification{
		Version: framing.RPCVersion,
		Method:  framing.MethodSessionUpdate,
		Params: map[string]any{
			"sessionId": agySessionID,
			"update": map[string]any{
				"sessionUpdate": "tool_call_update",
				"toolCallId":    "call_t1_tool",
				"status":        "completed",
				"rawOutput":     map[string]any{"combinedOutput": "t1-tool-done", "exitCode": 0},
			},
		},
	})

	sendAgyChunk(send, agySessionID, agyAssistantChunk, "late-chunk")
	sendUsageUpdate(send, agySessionID)
	steerText := extractPromptText(steered.params)
	sendAgyChunk(send, agySessionID, agyAssistantChunk, "MARKER: "+steerText)
	sendEndTurn(send, steered.id, submission.StopReasonEndTurn)
}

// handleAgySteerAfterUsage reproduces steering after Turn 1 usage_update,
// with Turn 2 text arriving before the next usage_update.
func handleAgySteerAfterUsage(
	ctx context.Context, send func(any), first agyPromptReq, steerCh <-chan agyPromptReq,
) {
	sendAgyChunk(send, agySessionID, agyAssistantChunk, "turn1-done")
	sendUsageUpdate(send, agySessionID)
	recordLine(requestsFile, "turn1_usage_sent")
	select {
	case steered := <-steerCh:
		sendEndTurn(send, first.id, submission.StopReasonEndTurn)
		steerText := extractPromptText(steered.params)
		sendAgyChunk(send, agySessionID, agyAssistantChunk, "MARKER-CASE3: "+steerText)
		sendUsageUpdate(send, agySessionID)
		sendEndTurn(send, steered.id, submission.StopReasonEndTurn)
	case <-ctx.Done():
	}
}

// handleAgySteerReverseOrder sends Turn 2's end_turn before Turn 1's end_turn.
func handleAgySteerReverseOrder(
	ctx context.Context, send func(any), first agyPromptReq, steerCh <-chan agyPromptReq,
) {
	recordLine(requestsFile, "turn1_ready")
	select {
	case steered := <-steerCh:
		steerText := extractPromptText(steered.params)
		sendAgyChunk(send, agySessionID, agyAssistantChunk, "reverse: "+steerText)
		sendEndTurn(send, steered.id, submission.StopReasonEndTurn)
		sendEndTurn(send, first.id, submission.StopReasonEndTurn)
	case <-ctx.Done():
	}
}

// handleAgySteerCancelBoth holds both RPCs until session/cancel arrives, emits a usage_update and
// an interactive permission probe between the two cancel responses so Subfleet must drain both RPCs.
func handleAgySteerCancelBoth(
	ctx context.Context,
	send func(any),
	first agyPromptReq,
	cancelCh <-chan struct{},
	permReplyCh <-chan framing.Envelope,
	steerCh <-chan agyPromptReq,
) {
	recordLine(requestsFile, "turn1_holding")
	var steered agyPromptReq
	select {
	case steered = <-steerCh:
		recordLine(requestsFile, "steer_received")
	case <-ctx.Done():
		return
	}
	select {
	case <-cancelCh:
		sendEndTurn(send, first.id, submission.StopReasonCancelled)
		// Emit usage_update mid-drain to prove delegated HandleStepBoundary does not promote during Stop.
		sendUsageUpdate(send, agySessionID)
		// Send a permission request between the two cancel replies; Subfleet only answers while still draining.
		send(framing.Request{
			Version: framing.RPCVersion,
			ID:      811,
			Method:  framing.MethodRequestPermission,
			Params: map[string]any{
				"sessionId": agySessionID,
				"toolCall": map[string]any{
					"toolCallId": "call_cancel_probe",
					"title":      "Mid-drain probe",
					"kind":       "execute",
				},
				"options": []map[string]any{
					{"optionId": "allow", "name": "Allow Once", "kind": "allow_once"},
				},
			},
		})
		select {
		case reply := <-permReplyCh:
			var permRes struct {
				Outcome struct {
					Outcome string `json:"outcome"`
				} `json:"outcome"`
			}
			if err := json.Unmarshal(reply.Result, &permRes); err == nil &&
				permRes.Outcome.Outcome == requests.OutcomeCancelled {
				recordLine(metaFile, "cancel_both_drained")
			}
		case <-ctx.Done():
			return
		}
		sendEndTurn(send, steered.id, submission.StopReasonCancelled)
	case <-ctx.Done():
	}
}
