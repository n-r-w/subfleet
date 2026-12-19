// Package requests owns non-interactive replies to Codex server requests.
package requests

import "github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"

// ServerReply declines native requests that need an interactive caller.
func ServerReply(method string) map[string]any {
	const (
		decision, decline, resultKey = "decision", "decline", "result"
		commandApproval              = "item/commandExecution/requestApproval"
		fileApproval                 = "item/fileChange/requestApproval"
		permissionsApproval          = "item/permissions/requestApproval"
		requestUserInput             = "item/tool/requestUserInput"
		requestElicitation           = "mcpServer/elicitation/request"
		legacyCommandApproval        = "execCommandApproval"
		legacyFileApproval           = "applyPatchApproval"
		dynamicToolCall              = "item/tool/call"
		dynamicToolText              = "inputText"
		nativeTypeKey                = "type"
		abortDecision                = "abort"
		interactiveUnsupported       = -32000
		inputUnsupported             = "Interactive user input is unsupported in non-interactive Subfleet sessions"
		dynamicToolUnsupported       = "Dynamic tool calls are unsupported in non-interactive Subfleet sessions"
		unknownMethod                = "Unsupported Codex server request: "
	)
	result := func(payload any) map[string]any { return map[string]any{resultKey: payload} }
	refuse := func(code int, message string) map[string]any {
		return map[string]any{"error": map[string]any{"code": code, "message": message}}
	}
	switch method {
	case commandApproval, fileApproval:
		return result(map[string]any{decision: decline})
	case permissionsApproval:
		return result(struct {
			Permissions map[string]any `json:"permissions"`
		}{Permissions: map[string]any{}})
	case requestUserInput:
		return refuse(interactiveUnsupported, inputUnsupported)
	case requestElicitation:
		return result(map[string]any{"action": decline})
	case legacyCommandApproval, legacyFileApproval:
		return result(map[string]any{decision: abortDecision})
	case dynamicToolCall:
		return result(map[string]any{"success": false, "contentItems": []map[string]string{
			{
				nativeTypeKey: dynamicToolText,
				"text":        dynamicToolUnsupported,
			},
		}})
	default:
		return refuse(framing.MethodNotFound, unknownMethod+method)
	}
}
