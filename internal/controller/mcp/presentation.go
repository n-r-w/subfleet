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
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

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

// errorOutput holds the public message and any private structured delivery instruction.
type errorOutput struct {
	// Error carries the agent-facing failure message.
	Error string `json:"error"`
	// Disposition is private structured guidance for the automatic result adapter.
	Disposition string `json:"disposition,omitempty"`
}

// Dispositions understood by the automatic delivery adapter.
const (
	unreadDisposition    = "unread"
	uncertainDisposition = "uncertain"
)

// deliveryAdvice attaches a structured instruction only for automatic callers.
func deliveryAdvice(message, disposition string, automatic bool) errorOutput {
	if !automatic {
		return errorAdvice(message)
	}
	return errorOutput{
		Error:       message,
		Disposition: disposition,
	}
}

// errorAdvice constructs an ordinary tool error without adapter instructions.
func errorAdvice(message string) errorOutput {
	return errorOutput{
		Error:       message,
		Disposition: "",
	}
}

// result keeps adapter instructions outside public text and preserves the original server error.
func (payload errorOutput) result(cause error) *mcp.CallToolResult {
	// Public messages are valid UTF-8 strings and cannot fail to marshal.
	body, _ := json.Marshal(errorAdvice(payload.Error))
	//nolint:exhaustruct_v5 // The SDK defaults optional metadata and multi-round-trip fields.
	result := &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}, StructuredContent: payload, IsError: false,
	}
	result.SetError(cause)
	return result
}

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
				return reportToolFailure(ctx, req, tool.Name, err, attrs...), out, nil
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
			return reportToolFailure(ctx, call, tool, err), nil
		}
		reply, isToolResult := result.(*mcp.CallToolResult)
		if !isToolResult || !reply.IsError || reply.StructuredContent != nil {
			return result, nil
		}
		return s.sdkArgumentError(ctx, call, reply), nil
	}
}

// sdkArgumentError diagnoses malformed calls using the advertised caller schema.
func (s *Service) sdkArgumentError(
	ctx context.Context,
	call *mcp.CallToolRequest,
	reply *mcp.CallToolResult,
) *mcp.CallToolResult {
	tool := call.Params.Name
	shape := requestShape(ctx, call)
	if subfleetmcp.IsMemoryTool(tool) {
		admitted, release, err := s.admitTool(ctx, call)
		if err != nil {
			return reportToolFailure(ctx, call, tool, err)
		}
		defer release()
		_, projected, err := s.callerToolAccess(admitted, call)
		if err != nil {
			return reportToolFailure(ctx, call, tool, err)
		}
		if projected.memoryScope == memory.ScopeNone {
			return reportToolFailure(ctx, call, tool, memory.ErrScopeDenied)
		}
		shape = projected
	}
	s.mu.Lock()
	input := s.inputs[tool]
	s.mu.Unlock()
	message := input.forCaller(tool, shape).advice(tool, call.Params.Arguments)
	// SDK validation errors can quote argument values. Only the operator gets the diagnostic.
	logToolFailure(ctx, tool, reply.GetError())
	return errorAdvice(message).result(reply.GetError())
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
func reportToolFailure(
	ctx context.Context, req mcp.Request, tool string, cause error, extra ...slog.Attr,
) *mcp.CallToolResult {
	// The workflow owner logs operational failures with their original attribution.
	if failure, ok := errors.AsType[workflow.OperationError](cause); ok {
		return errorAdvice(workflowErrorMessage(failure)).result(cause)
	}
	logToolFailure(ctx, tool, cause, extra...)
	principal, verified := managedPrincipal(ctx, req)
	return toolErrorAdvice(tool, cause, verified && principal.Binding.AutomaticDelivery).result(cause)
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

// toolErrorAdvice classifies failures from request or delivery facts, never diagnostic text.
func toolErrorAdvice(tool string, cause error, automatic bool) errorOutput {
	if advice := memoryErrorMessage(cause); advice != "" {
		return errorAdvice(advice)
	}
	if invalid, ok := errors.AsType[invalidToolArgumentError](cause); ok {
		return errorAdvice(string(invalid))
	}
	if invalid, ok := errors.AsType[delegation.WaitTimeoutError](cause); ok {
		const bounded = "timeout_seconds must be greater than 0 and at most %g; omit it to use the default."
		const unbounded = "timeout_seconds must be greater than 0; omit it to use the default."
		if ceiling, boundedPolicy := invalid.Policy.Max().Get(); boundedPolicy {
			return errorAdvice(fmt.Sprintf(bounded, ceiling.Seconds()))
		}
		return errorAdvice(unbounded)
	}
	if errors.Is(cause, workflow.ErrWorkflowsUnavailable) {
		const unavailable = "Workflows are unavailable."
		return errorAdvice(unavailable)
	}
	if rejection, ok := errors.AsType[delegation.RejectionError](cause); ok {
		return rejectionAdvice(rejection.Reason(), automatic)
	}
	if failure, ok := errors.AsType[execution.FailureError](cause); ok {
		const verifySentEffects = "The message may have taken effect without starting a new task. " +
			"Check for effects before repeating it."
		switch {
		case tool == toolSend && failure.Uncertain:
			return deliveryAdvice(uncertainSendAdvice, uncertainDisposition, automatic)
		case tool == toolSend && failure.MayHaveEffects:
			return errorAdvice(verifySentEffects)
		case tool == toolStart && (failure.Uncertain || failure.MayHaveEffects):
			return deliveryAdvice(uncertainStartAdvice, uncertainDisposition, automatic)
		}
	}
	return errorAdvice(toolFailureMessage(tool))
}

// memoryErrorMessage translates memory failures without exposing stored data or internal diagnostics.
func memoryErrorMessage(cause error) string {
	switch {
	case errors.Is(cause, memory.ErrMemoryDisabled), errors.Is(cause, memory.ErrScopeDenied):
		const denied = "Memory is not available for this request."
		return denied
	case errors.Is(cause, memory.ErrTargetNotFound):
		const missing = "User chat or subagent session not found. " +
			"Use a target_id from memory_recall, memory_sessions, or memory_get."
		return missing
	case errors.Is(cause, memory.ErrAmbiguousChildRef):
		const ambiguous = "More than one subagent matches that local ID. Pass its mref_ target_id instead."
		return ambiguous
	case errors.Is(cause, memory.ErrInvalidQuery):
		if query, ok := errors.AsType[memory.QueryError](cause); ok && query.Hint != "" {
			return query.Hint
		}
		const invalidMemory = "Invalid memory arguments."
		return invalidMemory
	default:
		return ""
	}
}

// rejectionAdvice translates a typed delegation rejection for its caller.
func rejectionAdvice(reason delegation.RejectionReason, automatic bool) errorOutput {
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

		automaticPending = "This message was not sent because a previous message is still pending. " +
			"Its result will arrive automatically; " +
			"when no independent work remains, end your turn with no tool calls to wait."
		automaticUnread = "This message was not sent because the session has an unread result. " +
			"The result will arrive automatically; " +
			"when no independent work remains, end your turn with no tool calls to wait."

		invalidSession = "This session is unavailable. Ask the parent to check its status."
		pendingSession = "Task acceptance is pending. Wait briefly, then retry this call."
	)
	if automatic {
		if reason == delegation.PreviousMessagePending {
			return errorAdvice(automaticPending)
		}
		if reason == delegation.UnreadResult {
			return deliveryAdvice(automaticUnread, unreadDisposition, true)
		}
	}
	advice := [...]errorOutput{
		delegation.InvalidSession:           errorAdvice(invalidSession),
		delegation.PendingSession:           errorAdvice(pendingSession),
		delegation.InvalidOrchestratorToken: errorAdvice(invalidToken),
		delegation.UnknownSession:           errorAdvice(unknownSession),
		delegation.UnavailableRole:          errorAdvice(chooseRole),
		delegation.DelegationDepthExceeded:  errorAdvice(depthReached),
		delegation.InvalidWorkingDirectory:  errorAdvice(invalidCWD),
		delegation.BlankDescription:         errorAdvice(emptySummary),
		delegation.BlankPrompt:              errorAdvice(emptyPrompt),
		delegation.BlankSessionID:           errorAdvice(emptySessionID),
		delegation.BlankMessage:             errorAdvice(emptyMessage),
		delegation.SessionNotResumable:      errorAdvice(cannotResume),
		delegation.PreviousMessagePending:   errorAdvice(pendingMessage),
		delegation.UnreadResult:             errorAdvice(unreadResult),
		delegation.SendDeliveryUnknown:      deliveryAdvice(uncertainSendAdvice, uncertainDisposition, automatic),
		delegation.StartOutcomeUnknown:      deliveryAdvice(uncertainStartAdvice, uncertainDisposition, automatic),
		delegation.StopOutcomeUnknown:       deliveryAdvice(uncertainStopAdvice, uncertainDisposition, automatic),
	}
	if reason == 0 || int(reason) >= len(advice) {
		return errorAdvice(callFailed)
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
