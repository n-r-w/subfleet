package mcp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/internal/domain/session"
)

// errorOutput is the entire public payload of a failed tool call.
type errorOutput struct {
	Error string `json:"error"`
}

const (
	// toolCallLogged logs incoming MCP tool requests at debug level.
	toolCallLogged = "MCP tool call"
	// toolFailureLogged logs failed MCP tool calls with safe request context.
	toolFailureLogged = "MCP tool call failed"

	logKeyTool         = "tool"
	logKeyRegistration = "registration"

	logKeyAgent          = "agent"
	logKeyCWD            = "cwd"
	logKeyDescription    = "description"
	logKeyPromptLen      = "prompt_len"
	logKeyMessageLen     = "message_len"
	logKeyLocalSessionID = "local_session_id"
	logKeyLocalIDs       = "local_session_ids"
	logKeyMode           = "mode"
	logKeyTimeoutSeconds = "timeout_seconds"
	logKeyError          = "error"

	// callLogAttrCap preallocates typical MCP tool log attribute slices.
	callLogAttrCap = 8
)

// addTool retains SDK validation and success serialization but handles application errors before SDK formatting.
func addTool[In, Out any](
	s *Service,
	tool *mcp.Tool,
	run func(context.Context, *mcp.CallToolRequest, In) (Out, error),
) {
	mcp.AddTool(
		s.server,
		tool,
		func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
			attrs := callLogAttrs(ctx, in)
			logToolCall(ctx, tool.Name, attrs)
			out, err := run(ctx, req, in)
			if err != nil {
				return reportToolFailure(ctx, tool.Name, err, attrs...), out, nil
			}
			return nil, out, nil
		},
	)
}

// presentSDKToolErrors converts SDK argument errors without parsing their diagnostic text.
func presentSDKToolErrors(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		call, ok := req.(*mcp.CallToolRequest)
		if !ok {
			return result, err
		}
		tool := call.Params.Name
		if err != nil {
			if _, protocolError := errors.AsType[*jsonrpc.Error](err); protocolError {
				return result, err
			}
			return reportToolFailure(ctx, tool, err), nil
		}
		reply, isToolResult := result.(*mcp.CallToolResult)
		if isToolResult && reply.IsError && reply.StructuredContent == nil {
			const invalid = "For %s, use only arguments listed in tools/list, " +
				"supply every required argument, and match the listed types."
			const noArguments = "On a main registration, subagent_init takes no arguments."
			message := noArguments
			registration, _ := ctx.Value(connectionKey{}).(session.Registration)
			if tool == toolInit && registration.Delegated {
				const delegatedInit = "On a delegated registration, supply only the session_token from your task to subagent_init."
				message = delegatedInit
			} else if tool != toolInit {
				message = fmt.Sprintf(invalid, tool)
			}
			// SDK validation errors can quote argument values, including the bearer. Keep the error on the server result only.
			return presentToolError(message, reply.GetError()), nil
		}
		return result, nil
	}
}

// logToolCall emits a debug log entry for an incoming MCP tool invocation without secrets.
func logToolCall(ctx context.Context, tool string, extra []slog.Attr) {
	attrs := make([]slog.Attr, 0, 1+len(extra))
	attrs = append(attrs, slog.String(logKeyTool, tool))
	attrs = append(attrs, extra...)
	slog.LogAttrs(ctx, slog.LevelDebug, toolCallLogged, attrs...)
}

// callLogAttrs extracts non-secret operator context from the connection and tool input.
func callLogAttrs(ctx context.Context, in any) []slog.Attr {
	attrs := make([]slog.Attr, 0, callLogAttrCap)
	if bound, ok := ctx.Value(connectionKey{}).(session.Registration); ok {
		attrs = append(attrs, slog.String(logKeyRegistration, bound.Name))
	}
	switch v := in.(type) {
	case startInput:
		attrs = append(attrs,
			slog.String(logKeyAgent, v.Agent),
			slog.String(logKeyCWD, v.CWD),
			slog.String(logKeyDescription, v.Description),
			slog.Int(logKeyPromptLen, len(v.Prompt)),
		)
	case sendInput:
		attrs = append(attrs,
			slog.String(logKeyLocalSessionID, v.ID),
			slog.Int(logKeyMessageLen, len(v.Message)),
		)
	case controlInput:
		attrs = append(attrs, slog.String(logKeyLocalSessionID, v.ID))
	case statusInput:
		if v.ID != nil {
			attrs = append(attrs, slog.String(logKeyLocalSessionID, *v.ID))
		}
	case waitInput:
		attrs = append(attrs, slog.Any(logKeyLocalIDs, v.IDs))
		if v.Mode != nil {
			attrs = append(attrs, slog.String(logKeyMode, *v.Mode))
		}
		if v.Seconds != nil {
			attrs = append(attrs, slog.Float64(logKeyTimeoutSeconds, *v.Seconds))
		}
	}
	return attrs
}

// reportToolFailure logs the diagnostic and presents only agent-relevant information.
func reportToolFailure(ctx context.Context, tool string, cause error, extra ...slog.Attr) *mcp.CallToolResult {
	// The workflow owner logs operational failures with their original attribution.
	if failure, ok := errors.AsType[WorkflowError](cause); ok {
		return presentToolError(failure.message(), cause)
	}
	const fixedFailureAttrs = 2
	attrs := make([]slog.Attr, 0, fixedFailureAttrs+len(extra))
	attrs = append(attrs, slog.String(logKeyTool, tool))
	attrs = append(attrs, extra...)
	attrs = append(attrs, slog.Any(logKeyError, cause))
	slog.LogAttrs(ctx, slog.LevelWarn, toolFailureLogged, attrs...)
	return presentToolError(toolErrorMessage(tool, cause), cause)
}

// presentToolError sends the same payload in both representations and keeps the original diagnostic on the server.
func presentToolError(message string, cause error) *mcp.CallToolResult {
	payload := errorOutput{Error: message}
	// Public messages are valid UTF-8 strings and cannot fail to marshal.
	body, _ := json.Marshal(payload)
	//nolint:exhaustruct_v5 // The SDK defaults optional metadata and multi-round-trip fields.
	result := &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}, StructuredContent: payload, IsError: false,
	}
	result.SetError(cause)
	return result
}

const (
	// uncertainSendAdvice tells the orchestrator how to handle unconfirmed delivery.
	uncertainSendAdvice = "Could not confirm message delivery. Check the session with subagent_status. " +
		"Retry only if you can confirm the message was not processed."
	// callFailed reports an error without a more specific action.
	callFailed = "Could not complete the tool call."
)

// toolErrorMessage selects the public action from known request or delivery facts, not diagnostic text.
func toolErrorMessage(tool string, cause error) string {
	if invalid, ok := errors.AsType[invalidToolArgumentError](cause); ok {
		return string(invalid)
	}
	if rejection, ok := errors.AsType[delegationRejectionError](cause); ok {
		return rejection.reason.agentAdvice()
	}
	if failure, ok := errors.AsType[session.FailureError](cause); ok {
		const verifySentEffects = "The message did not start a new task. " +
			"Check the session with subagent_status before repeating it."
		const verifyStartEffects = "Could not start the subagent. Check for effects before submitting the task again."
		switch {
		case tool == toolSend && failure.Uncertain:
			return uncertainSendAdvice
		case tool == toolSend && failure.MayHaveEffects:
			return verifySentEffects
		case tool == toolStart && (failure.Uncertain || failure.MayHaveEffects):
			return verifyStartEffects
		}
	}
	return toolFailureMessage(tool)
}

// agentAdvice translates delegation reasons into instructions for the MCP caller.
func (reason RejectionReason) agentAdvice() string {
	const (
		invalidToken   = "Invalid orchestrator_token. Use the token returned by subagent_init."
		unknownSession = "Unknown session. Use a session ID returned by subagent_start for this orchestrator."
		chooseRole     = "Choose a subagent from subagent_list."
		depthReached   = "Maximum delegation depth reached."
		invalidCWD     = "cwd must be an accessible absolute directory"
		emptySummary   = "description must not be blank"
		emptyPrompt    = "prompt must not be blank"
		emptySessionID = "session_id must not be blank"
		emptyMessage   = "message must not be blank"
		cannotResume   = "This session cannot continue."
		pendingMessage = "This message was not sent because a previous message is still pending. " +
			"Use subagent_wait before sending again."

		missingProof = "Use the session_token from your latest ordinary task on the matching delegated registration."
		pendingProof = "First input is pending. Retry with the same session_token after acceptance."
		extraProof   = "Omit session_token on a main registration."
	)
	advice := [...]string{
		InvalidSessionToken:      missingProof,
		PendingSessionToken:      pendingProof,
		UnexpectedSessionToken:   extraProof,
		InvalidOrchestratorToken: invalidToken,
		UnknownSession:           unknownSession,
		UnavailableRole:          chooseRole,
		DelegationDepthExceeded:  depthReached,
		InvalidWorkingDirectory:  invalidCWD,
		BlankDescription:         emptySummary,
		BlankPrompt:              emptyPrompt,
		BlankSessionID:           emptySessionID,
		BlankMessage:             emptyMessage,
		SessionNotResumable:      cannotResume,
		PreviousMessagePending:   pendingMessage,
		SendDeliveryUnknown:      uncertainSendAdvice,
	}
	if reason == 0 || int(reason) >= len(advice) {
		return callFailed
	}
	return advice[reason]
}

// toolFailureMessage describes the failed action without speculating about its cause.
func toolFailureMessage(tool string) string {
	const (
		initFailed      = "Could not initialize the orchestrator."
		discoveryFailed = "Could not list subagents."
		startFailed     = "Could not start the subagent."
		sendFailed      = "Could not send the message."
		statusFailed    = "Could not read session status."
		waitFailed      = "Could not wait for session results."
		stopFailed      = "Could not stop the session."
	)
	switch tool {
	case toolInit:
		return initFailed
	case toolListSubagents:
		return discoveryFailed
	case toolStart:
		return startFailed
	case toolSend:
		return sendFailed
	case toolStatus:
		return statusFailed
	case toolWait:
		return waitFailed
	case toolStop:
		return stopFailed
	default:
		return callFailed
	}
}
