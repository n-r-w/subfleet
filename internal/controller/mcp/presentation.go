package mcp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// errorOutput is the entire public payload of a failed tool call.
type errorOutput struct {
	// Error carries the agent-facing failure message.
	Error string `json:"error"`
}

const (
	// toolCallLogged logs incoming MCP tool requests at debug level.
	toolCallLogged = "MCP tool call"
	// toolFailureLogged logs failed MCP tool calls with selected request context.
	toolFailureLogged = "MCP tool call failed"

	// Structured log attribute keys emitted for MCP tool calls and failures.
	logKeyTool      = "tool"
	logKeySessionID = "session_id"

	logKeyAgent          = "agent"
	logKeyCWD            = "cwd"
	logKeyDescription    = "description"
	logKeyPromptLen      = "prompt_len"
	logKeyMessageLen     = "message_len"
	logKeyLocalSessionID = "local_session_id"
	logKeyLocalIDs       = "local_session_ids"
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
	input := toolSchema[In](tool)
	s.mu.Lock()
	s.inputs[tool.Name] = input
	s.mu.Unlock()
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

// protocolAdvice distinguishes intentional guidance from SDK errors that can quote entire requests.
func protocolAdvice(code int64, message string) error {
	return &jsonrpc.Error{Code: code, Message: message, Data: []byte(mcpwire.ProtocolAdvice)}
}

// presentSDKToolErrors converts SDK argument errors without parsing their diagnostic text.
func (s *Service) presentSDKToolErrors(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		call, ok := req.(*mcp.CallToolRequest)
		if !ok {
			return result, err
		}
		tool := call.Params.Name
		if err != nil {
			if protocol, protocolError := errors.AsType[*jsonrpc.Error](err); protocolError {
				logToolFailure(ctx, tool, err)
				const unknown = "Choose a tool from tools/list and use its listed arguments."
				return nil, protocolAdvice(protocol.Code, unknown)
			}
			return reportToolFailure(ctx, tool, err), nil
		}
		reply, isToolResult := result.(*mcp.CallToolResult)
		if isToolResult && reply.IsError && reply.StructuredContent == nil {
			s.mu.Lock()
			input := s.inputs[tool]
			s.mu.Unlock()
			message := input.forCaller(tool, requestShape(ctx, call)).advice(tool, call.Params.Arguments)
			// SDK validation errors can quote argument values. Only the operator gets the diagnostic.
			logToolFailure(ctx, tool, reply.GetError())
			return errorOutput{Error: message}.result(reply.GetError()), nil
		}
		return result, nil
	}
}

// logToolCall emits selected metadata for an incoming tool invocation.
func logToolCall(ctx context.Context, tool string, extra []slog.Attr) {
	attrs := make([]slog.Attr, 0, 1+len(extra))
	attrs = append(attrs, slog.String(logKeyTool, tool))
	attrs = append(attrs, extra...)
	slog.LogAttrs(ctx, slog.LevelDebug, toolCallLogged, attrs...)
}

// callLogAttrs selects operator context without collecting whole prompts or requests.
func callLogAttrs(ctx context.Context, in any) []slog.Attr {
	attrs := make([]slog.Attr, 0, callLogAttrCap)
	if id, ok := ctx.Value(connectionKey{}).(mo.Option[string]); ok && id.IsSome() {
		attrs = append(attrs, slog.String(logKeySessionID, id.OrEmpty()))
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
		if v.Seconds != nil {
			attrs = append(attrs, slog.Float64(logKeyTimeoutSeconds, *v.Seconds))
		}
	}
	return attrs
}

// reportToolFailure logs the diagnostic and presents only agent-relevant information.
func reportToolFailure(ctx context.Context, tool string, cause error, extra ...slog.Attr) *mcp.CallToolResult {
	// The workflow owner logs operational failures with their original attribution.
	if failure, ok := errors.AsType[workflow.OperationError](cause); ok {
		return errorOutput{Error: workflowErrorMessage(failure)}.result(cause)
	}
	logToolFailure(ctx, tool, cause, extra...)
	return errorOutput{Error: toolErrorMessage(tool, cause)}.result(cause)
}

// logToolFailure records the original cause independently of the caller's reply.
func logToolFailure(ctx context.Context, tool string, cause error, extra ...slog.Attr) {
	const fixedFailureAttrs = 2
	attrs := make([]slog.Attr, 0, fixedFailureAttrs+len(extra))
	attrs = append(attrs, slog.String(logKeyTool, tool))
	attrs = append(attrs, extra...)
	attrs = append(attrs, slog.Any(logKeyError, cause))
	slog.LogAttrs(ctx, slog.LevelWarn, toolFailureLogged, attrs...)
}

// result sends identical public representations and retains the original error on the server.
func (payload errorOutput) result(cause error) *mcp.CallToolResult {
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
	uncertainSendAdvice = "Could not confirm message delivery. " +
		"Check the session with subagent_status before retrying to avoid duplicate messages."
	// uncertainStartAdvice covers lost acknowledgments and submissions that may already have taken effect.
	uncertainStartAdvice = "Could not confirm the start. Use subagent_status to check your sessions. " +
		"Do not repeat the task unless you can rule out duplicate work."
	// uncertainStopAdvice avoids claiming that a stop did or did not complete.
	uncertainStopAdvice = "Could not confirm the stop. Check the session with subagent_status."
	// callFailed reports an error without a more specific action.
	callFailed = "Could not complete the tool call."
)

// toolErrorMessage selects the public action from known request or delivery facts, not diagnostic text.
func toolErrorMessage(tool string, cause error) string {
	if invalid, ok := errors.AsType[invalidToolArgumentError](cause); ok {
		return string(invalid)
	}
	if invalid, ok := errors.AsType[delegation.WaitTimeoutError](cause); ok {
		const bounded = "timeout_seconds must be greater than 0 and at most %g; omit it to use the default."
		const unbounded = "timeout_seconds must be greater than 0; omit it to use the default."
		if ceiling, boundedPolicy := invalid.Policy.Max().Get(); boundedPolicy {
			return fmt.Sprintf(bounded, ceiling.Seconds())
		}
		return unbounded
	}
	if errors.Is(cause, workflow.ErrWorkflowsUnavailable) {
		const unavailable = "Workflows are unavailable."
		return unavailable
	}
	if rejection, ok := errors.AsType[delegation.RejectionError](cause); ok {
		return rejectionAgentAdvice(rejection.Reason())
	}
	if failure, ok := errors.AsType[execution.FailureError](cause); ok {
		const verifySentEffects = "The message may have taken effect without starting a new task. " +
			"Check for effects before repeating it."
		switch {
		case tool == toolSend && failure.Uncertain:
			return uncertainSendAdvice
		case tool == toolSend && failure.MayHaveEffects:
			return verifySentEffects
		case tool == toolStart && (failure.Uncertain || failure.MayHaveEffects):
			return uncertainStartAdvice
		}
	}
	return toolFailureMessage(tool)
}

// rejectionAgentAdvice translates delegation reasons into instructions for the MCP caller.
func rejectionAgentAdvice(reason delegation.RejectionReason) string {
	const (
		invalidToken   = "Invalid orchestrator_token. Use the token from init or session context."
		unknownSession = "Unknown session. Use a session_id returned by subagent_start with this orchestrator_token."
		chooseRole     = "Choose an available subagent from your catalog."
		depthReached   = "Maximum delegation depth reached."
		invalidCWD     = "cwd must be an accessible absolute directory"
		emptySummary   = "description must not be blank"
		emptyPrompt    = "prompt must not be blank"
		emptySessionID = "session_id must not be blank"
		emptyMessage   = "message must not be blank"
		cannotResume   = "This session cannot continue."
		pendingMessage = "This message was not sent because a previous message is still pending. " +
			"Use subagent_wait before sending again."

		unreadResult = "This message was not sent because the session has an unread result. " +
			"Call subagent_wait before sending a follow-up."

		invalidSession = "This session is unavailable. Ask the parent to check its status."
		pendingSession = "Task acceptance is pending. Wait briefly, then retry this call."
	)
	advice := [...]string{
		delegation.InvalidSession:           invalidSession,
		delegation.PendingSession:           pendingSession,
		delegation.InvalidOrchestratorToken: invalidToken,
		delegation.UnknownSession:           unknownSession,
		delegation.UnavailableRole:          chooseRole,
		delegation.DelegationDepthExceeded:  depthReached,
		delegation.InvalidWorkingDirectory:  invalidCWD,
		delegation.BlankDescription:         emptySummary,
		delegation.BlankPrompt:              emptyPrompt,
		delegation.BlankSessionID:           emptySessionID,
		delegation.BlankMessage:             emptyMessage,
		delegation.SessionNotResumable:      cannotResume,
		delegation.PreviousMessagePending:   pendingMessage,
		delegation.SendDeliveryUnknown:      uncertainSendAdvice,
		delegation.StartOutcomeUnknown:      uncertainStartAdvice,
		delegation.StopOutcomeUnknown:       uncertainStopAdvice,
		delegation.UnreadResult:             unreadResult,
	}
	if reason == 0 || int(reason) >= len(advice) {
		return callFailed
	}
	return advice[reason]
}

// toolFailureMessage describes the failed action without speculating about its cause.
func toolFailureMessage(tool string) string {
	const (
		initFailed      = "Could not initialize delegation."
		discoveryFailed = "Could not list subagents."
		startFailed     = "Could not start the subagent."
		sendFailed      = "Could not send the message."
		statusFailed    = "Could not read session status."
		waitFailed      = "Could not wait for session results."
		stopFailed      = "Could not stop the session. Use subagent_status to check whether work is still running."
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
