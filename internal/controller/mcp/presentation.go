package mcp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet-go/internal/domain/session"
)

// errorOutput is the entire public payload of a failed tool call.
type errorOutput struct {
	Error string `json:"error"`
}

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
			out, err := run(ctx, req, in)
			if err != nil {
				return reportToolFailure(ctx, tool.Name, err), out, nil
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
			const noArguments = "init takes no arguments."
			message := noArguments
			if tool != toolInit {
				message = fmt.Sprintf(invalid, tool)
			}
			// SDK validation errors can quote argument values, including the bearer. Keep the error on the server result only.
			return presentToolError(message, reply.GetError()), nil
		}
		return result, nil
	}
}

// reportToolFailure logs the diagnostic and presents only agent-relevant information.
func reportToolFailure(ctx context.Context, tool string, cause error) *mcp.CallToolResult {
	const failureLogged = "MCP tool call failed"
	slog.WarnContext(ctx, failureLogged, "tool", tool, "error", cause)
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
	uncertainSendAdvice = "Could not confirm message delivery. Check the session with status. " +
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
		const verifySentEffects = "The message did not start a new task. Check the session with status before repeating it."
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
		invalidToken   = "Invalid orchestrator_token. Use the token returned by init."
		unknownSession = "Unknown session. Use a session ID returned by start for this orchestrator."
		chooseRole     = "Choose a subagent from list_subagents."
		depthReached   = "Maximum delegation depth reached."
		invalidCWD     = "cwd must be an accessible absolute directory"
		emptySummary   = "description must not be blank"
		emptyPrompt    = "prompt must not be blank"
		emptySessionID = "session_id must not be blank"
		emptyMessage   = "message must not be blank"
		cannotResume   = "This session cannot continue."
		pendingMessage = "This message was not sent because a previous message is still pending. " +
			"Use wait before sending again."
	)
	switch reason {
	case InvalidOrchestratorToken:
		return invalidToken
	case UnknownSession:
		return unknownSession
	case UnavailableRole:
		return chooseRole
	case DelegationDepthExceeded:
		return depthReached
	case InvalidWorkingDirectory:
		return invalidCWD
	case BlankDescription:
		return emptySummary
	case BlankPrompt:
		return emptyPrompt
	case BlankSessionID:
		return emptySessionID
	case BlankMessage:
		return emptyMessage
	case SessionNotResumable:
		return cannotResume
	case PreviousMessagePending:
		return pendingMessage
	case SendDeliveryUnknown:
		return uncertainSendAdvice
	default:
		return callFailed
	}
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
