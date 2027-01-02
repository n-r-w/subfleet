package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// Shared workflow preview error message and log label.
const (
	previewUnavailable = "Could not access workflow previews."
	admitPreviewFailed = "admit workflow preview"
)

// workflowRequests applies caller-scoped tool and workflow preview handling without mutating the shared SDK registry.
func (s *Service) workflowRequests(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch call := req.(type) {
		case *mcp.ListToolsRequest:
			return s.listTools(ctx, method, req, next)
		case *mcp.ListPromptsRequest:
			return s.listPrompts(ctx, call)
		case *mcp.GetPromptRequest:
			return s.getPrompt(ctx, call)
		}
		return next(ctx, method, req)
	}
}

// listTools filters the advertised tool inventory for the admitted caller without mutating the SDK slice.
func (s *Service) listTools(
	ctx context.Context,
	method string,
	req mcp.Request,
	next mcp.MethodHandler,
) (mcp.Result, error) {
	const unavailable = "Could not list tools."
	admitted, release, err := s.admitTool(ctx, req)
	if err != nil {
		const failed = "admit tool list"
		slog.WarnContext(ctx, failed, "error", err)
		return nil, protocolAdvice(jsonrpc.CodeInternalError, unavailable)
	}
	defer release()
	access, shape, err := s.callerToolAccess(admitted, req)
	if err != nil {
		if rejected, ok := errors.AsType[delegation.RejectionError](err); ok {
			return nil, protocolAdvice(jsonrpc.CodeInvalidParams, rejectionAdvice(rejected.Reason(), false).Error)
		}
		const failed = "resolve tool access"
		slog.WarnContext(ctx, failed, "error", err)
		return nil, protocolAdvice(jsonrpc.CodeInternalError, unavailable)
	}
	result, err := next(admitted, method, req)
	if list, ok := result.(*mcp.ListToolsResult); ok && err == nil {
		principal, managed := admitted.Value(managedKey{}).(ManagedPrincipal)
		list.Tools = filterTools(list.Tools, access, managedByHooks(admitted), principal)
		projectCallerSchemas(list.Tools, shape)
		projectWaitSchema(list.Tools, principal.WaitPolicy.Tighten(access.WaitPolicy.Max()))
		if principal.Binding.AutomaticDelivery {
			projectAutomaticDescriptions(list.Tools)
		}
		if managed {
			principal.ToolsListed(lo.Map(list.Tools, func(tool *mcp.Tool, _ int) string { return tool.Name }))
		}
	}
	return result, err
}

// callerToolAccess shares the same authenticated discovery policy with SDK argument advice.
func (s *Service) callerToolAccess(ctx context.Context, req mcp.Request) (ToolAccess, callerShape, error) {
	principal, verified := managedPrincipal(ctx, req)
	access, err := s.usecase.ToolAccess(ctx, boundSession(ctx), mo.TupleToOption(principal.Binding, verified))
	shape := requestShape(ctx, req)
	shape.memoryScope = access.MemoryScope
	shape.subagents = access.Subagents
	return access, shape, err
}

// projectAutomaticDescriptions adds result guidance without mutating registered tools.
func projectAutomaticDescriptions(tools []*mcp.Tool) {
	const (
		delivery = " Results arrive automatically. " +
			"When no independent work remains, end your turn with no tool calls " +
			"to resume automatically without user input; " +
			"do not poll for completion (for example, via subagent_status, file checks, or sleep loops). " +
			"Do not retry work stopped by the user unless asked."
		send = "Send a follow-up message to an idle, suspended, or running session in the background. " +
			"When no independent work remains, end your turn with no tool calls " +
			"to resume automatically without user input; do not poll for completion. " +
			"If a prior result is unread, it arrives automatically before you can send another task. " +
			"If delivery is uncertain, check subagent_status before retrying to avoid duplicate messages."
		status = "Show summary status and outcome for one session or all your sessions. " +
			"Answers arrive automatically, not in this response; " +
			"do not poll while waiting (when no independent work remains, end your turn with no tool calls instead)."
		stop = "Stop work in a subagent session and return its outcome without response text. " +
			"A successful stop consumes stopped or failed outcomes. An unread completed answer arrives automatically. " +
			"If the result is uncertain, check subagent_status. Do not retry user-stopped work unless asked."
	)
	for i, tool := range tools {
		projected := *tool
		switch tool.Name {
		case toolStart:
			projected.Description = startDescription + delivery
		case toolSend:
			projected.Description = send
		case toolStatus:
			projected.Description = status
		case toolStop:
			projected.Description = stop
		default:
			continue
		}
		tools[i] = &projected
	}
}

// continues identifies operations available independently of current start grants.
func (p ManagedPrincipal) continues(name string) bool {
	switch name {
	case toolSend, toolStop, toolWait, toolStatus:
		return p.HasSessions
	case toolFind, toolInspect, toolTransition, toolExit:
		return p.HasRuns
	}
	return false
}

// filterTools separates current grants from continuation of a managed owner's work.
func filterTools(tools []*mcp.Tool, access ToolAccess, hideDiscovery bool, principal ManagedPrincipal) []*mcp.Tool {
	showInit := !hideDiscovery && (access.Init || principal.Binding.Owner != "")
	filtered := make([]*mcp.Tool, 0, len(tools))
	for _, tool := range tools {
		if tool.Name == toolInit {
			if !showInit {
				continue
			}
			if principal.Binding.Owner != "" {
				const description = "Return your orchestrator_token along with your currently available " +
					"subagents and workflows (no separate list call needed). " +
					"Safe to call again to refresh catalogs without losing access to existing work. " +
					"Pass orchestrator_token to tools that accept it; " +
					"where available, use subagent_status or workflow_find to recover existing work."
				initTool := *tool
				initTool.Description = description
				initTool.Annotations = readOnlyAnnotations()
				tool = &initTool
			}
		}
		if hideDiscovery && (tool.Name == toolListSubagents || tool.Name == toolWorkflowList) {
			continue
		}
		if principal.continues(tool.Name) {
			filtered = append(filtered, tool)
			continue
		}
		if toolFamilyAllowed(tool.Name, access) {
			filtered = append(filtered, tool)
		}
	}
	return filtered
}

// toolFamilyAllowed checks discovery grants for the tool's family.
func toolFamilyAllowed(name string, access ToolAccess) bool {
	switch {
	case strings.HasPrefix(name, subagentPrefix):
		return access.Subagents
	case strings.HasPrefix(name, workflowPrefix):
		return access.Workflows
	case subfleetmcp.IsMemoryTool(name):
		return access.MemoryScope != memory.ScopeNone
	default:
		return true
	}
}

// promptPageSize limits the number of permitted prompts per page.
const promptPageSize = 100

// listPrompts paginates only the definitions permitted for the verified caller.
func (s *Service) listPrompts(
	ctx context.Context,
	req *mcp.ListPromptsRequest,
) (*mcp.ListPromptsResult, error) {
	const invalidCursor = "Invalid cursor. List prompts again."
	admitted, release, err := s.admitTool(ctx, req)
	if err != nil {
		slog.WarnContext(ctx, admitPreviewFailed, "error", err)
		return nil, protocolAdvice(jsonrpc.CodeInternalError, previewUnavailable)
	}
	defer release()
	defs, err := s.usecase.ListWorkflowPreviews(admitted, boundSession(admitted))
	if err != nil {
		return nil, previewProtocolError(err)
	}
	var after string
	if req.Params != nil && req.Params.Cursor != "" {
		id, decodeErr := base64.RawURLEncoding.DecodeString(req.Params.Cursor)
		if decodeErr != nil {
			const failed = "decode workflow preview cursor"
			slog.WarnContext(admitted, failed, "error", decodeErr)
			return nil, protocolAdvice(jsonrpc.CodeInvalidParams, invalidCursor)
		}
		after = string(id)
	}
	result := &mcp.ListPromptsResult{}
	result.Prompts = []*mcp.Prompt{}
	for i := range defs {
		def := &defs[i]
		if def.ID <= after {
			continue
		}
		if len(result.Prompts) == promptPageSize {
			result.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(result.Prompts[promptPageSize-1].Name))
			break
		}
		//nolint:exhaustruct_v5 // The SDK defaults optional prompt metadata; previews take no arguments.
		result.Prompts = append(result.Prompts, &mcp.Prompt{Name: def.ID, Description: def.Description})
	}
	return result, nil
}

// getPrompt returns a preview without starting a run.
func (s *Service) getPrompt(
	ctx context.Context,
	req *mcp.GetPromptRequest,
) (*mcp.GetPromptResult, error) {
	const (
		unavailable = "Prompt unavailable. If prompts are listed, choose one and omit arguments."
		userRole    = "user"
		preview     = "%s\nTo start a new run, call workflow_activate with workflow_id=%q.%s"
		standalone  = " Supply orchestrator_token (from init or session context) " +
			"and the existing absolute task directory as cwd."
		managed = " Supply orchestrator_token (from init or session context)."
	)
	admitted, release, err := s.admitTool(ctx, req)
	if err != nil {
		slog.WarnContext(ctx, admitPreviewFailed, "error", err)
		return nil, protocolAdvice(jsonrpc.CodeInternalError, previewUnavailable)
	}
	defer release()
	found, err := s.usecase.GetWorkflowPreview(admitted, boundSession(admitted), req.Params.Name)
	if err != nil {
		return nil, previewProtocolError(err)
	}
	item, ok := found.Get()
	if !ok || len(req.Params.Arguments) != 0 {
		return nil, protocolAdvice(jsonrpc.CodeInvalidParams, unavailable)
	}
	guidance := standalone
	switch {
	case item.Delegated:
		guidance = ""
	case requestShape(admitted, req).managed:
		guidance = managed
	}
	text := fmt.Sprintf(preview, item.Definition.Description, item.Definition.ID, guidance)
	//nolint:exhaustruct_v5 // The SDK defaults optional metadata and multi-round-trip fields.
	return &mcp.GetPromptResult{
		Description: item.Definition.Description,
		Messages:    []*mcp.PromptMessage{{Role: userRole, Content: &mcp.TextContent{Text: text}}},
	}, nil
}

// previewProtocolError translates workflow preview authorization errors into JSON-RPC advice.
func previewProtocolError(err error) error {
	if rejected, ok := errors.AsType[delegation.RejectionError](err); ok {
		return protocolAdvice(jsonrpc.CodeInvalidParams, rejectionAdvice(rejected.Reason(), false).Error)
	}
	return protocolAdvice(jsonrpc.CodeInternalError, previewUnavailable)
}
