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
	OptionID string         `json:"optionId"`
	Name     string         `json:"name"`
	Kind     string         `json:"kind"`
	Meta     jsontext.Value `json:"_meta"`
}

// PermissionToolCall summarizes the tool invocation requesting permission.
type PermissionToolCall struct {
	ToolCallID string         `json:"toolCallId"`
	Title      string         `json:"title"`
	Kind       string         `json:"kind"`
	RawInput   jsontext.Value `json:"rawInput"`
}

// PermissionRequest is the decoded payload of a session/request_permission RPC.
type PermissionRequest struct {
	SessionID string             `json:"sessionId"`
	ToolCall  PermissionToolCall `json:"toolCall"`
	Options   []PermissionOption `json:"options"`
}

// PermissionDecision is the profile's chosen response to a permission request.
type PermissionDecision struct {
	OptionID   string
	Diagnostic string
}

// PermissionResolver decides how to answer an incoming session/request_permission request.
type PermissionResolver func(PermissionRequest) PermissionDecision

// permissionReply is the ACP JSON-RPC result object for session/request_permission.
type permissionReply struct {
	Outcome permissionOutcome `json:"outcome"`
}

// permissionOutcome encodes either a selected option or cancellation.
type permissionOutcome struct {
	Outcome  string `json:"outcome"`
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
