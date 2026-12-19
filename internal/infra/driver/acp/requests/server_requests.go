// Package requests handles incoming ACP server-to-client JSON-RPC requests.
package requests

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
)

// Permission outcome discriminators in ACP session/request_permission replies.
const (
	OutcomeSelected  = "selected"
	OutcomeCancelled = "cancelled" //nolint:misspell // ACP protocol wire value uses British spelling.
)

// PermissionOption describes one choice offered by an ACP permission request.
type PermissionOption struct {
	// OptionID is the identifier echoed back when selecting this choice.
	OptionID string `json:"optionId"`
	// Name is the human-readable option label supplied by the peer.
	Name string `json:"name"`
	// Kind classifies the option (for example, allow_once or allow_always).
	Kind string `json:"kind"`
	// Meta holds vendor-specific option metadata.
	Meta jsontext.Value `json:"_meta"`
}

// PermissionToolCall summarizes the tool invocation requesting permission.
type PermissionToolCall struct {
	// ToolCallID identifies the pending tool invocation in the session.
	ToolCallID string `json:"toolCallId"`
	// Title is the peer-provided tool display name.
	Title string `json:"title"`
	// Kind categorizes the tool invocation.
	Kind string `json:"kind"`
	// RawInput carries the raw JSON tool arguments.
	RawInput jsontext.Value `json:"rawInput"`
}

// PermissionRequest is the decoded payload of a session/request_permission RPC.
type PermissionRequest struct {
	// SessionID identifies the ACP session requesting permission.
	SessionID string `json:"sessionId"`
	// ToolCall describes the tool invocation awaiting approval.
	ToolCall PermissionToolCall `json:"toolCall"`
	// Options lists the choices offered by the peer.
	Options []PermissionOption `json:"options"`
}

// PermissionDecision is the profile's chosen response to a permission request.
type PermissionDecision struct {
	// OptionID is the selected option identifier, or empty to cancel.
	OptionID string
	// Diagnostic is an optional user-facing message explaining the decision.
	Diagnostic string
}

// PermissionResolver decides how to answer an incoming session/request_permission request.
type PermissionResolver func(PermissionRequest) PermissionDecision

// permissionReply is the ACP JSON-RPC result object for session/request_permission.
type permissionReply struct {
	// Outcome carries the selected option or cancellation result.
	Outcome permissionOutcome `json:"outcome"`
}

// permissionOutcome encodes either a selected option or cancellation.
type permissionOutcome struct {
	// Outcome is either OutcomeSelected or OutcomeCancelled.
	Outcome string `json:"outcome"`
	// OptionID is set only when Outcome is OutcomeSelected.
	OptionID string `json:"optionId,omitempty"`
}

// Handle dispatches an incoming server-to-client request and writes its context-bounded JSON-RPC reply.
func Handle(
	ctx, grantCtx context.Context, w io.Writer, frame framing.Envelope, resolve PermissionResolver,
) (string, error) {
	if frame.Method != framing.MethodRequestPermission {
		const notFoundFormat = "method not found: %s"
		err := framing.WriteError(
			ctx,
			w,
			frame.ID,
			framing.MethodNotFoundCode,
			fmt.Sprintf(notFoundFormat, frame.Method),
		)
		return "", err
	}
	var req PermissionRequest
	if err := json.Unmarshal(frame.Params, &req); err != nil {
		return "", framing.WriteResult(ctx, w, frame.ID, permissionReply{
			Outcome: permissionOutcome{
				Outcome:  OutcomeCancelled,
				OptionID: "",
			},
		})
	}
	decision := PermissionDecision{
		OptionID:   "",
		Diagnostic: "",
	}
	if resolve != nil {
		decision = resolve(req)
	}
	outcome := permissionOutcome{
		Outcome:  OutcomeCancelled,
		OptionID: "",
	}
	// A retired instruction cannot grant permission, but the peer still needs the cancellation reply.
	if decision.OptionID != "" && grantCtx.Err() == nil {
		ctx = grantCtx
		outcome = permissionOutcome{
			Outcome:  OutcomeSelected,
			OptionID: decision.OptionID,
		}
	}
	err := framing.WriteResult(ctx, w, frame.ID, permissionReply{Outcome: outcome})
	return decision.Diagnostic, err
}
