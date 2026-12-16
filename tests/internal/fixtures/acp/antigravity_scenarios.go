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
