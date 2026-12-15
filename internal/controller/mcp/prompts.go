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

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
)

// catalogKey carries the generation that admitted this request across SDK schema validation.
type catalogKey struct{}

// workflowRequests applies caller-scoped tool and workflow availability without mutating the shared SDK registry.
func (s *Service) workflowRequests(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch call := req.(type) {
		case *mcp.ListToolsRequest:
			return s.listTools(ctx, method, req, next)
		case *mcp.ListPromptsRequest, *mcp.GetPromptRequest:
			const unavailable = "Could not access workflow previews."
			admitted, release, err := s.admitTool(ctx, req)
			if err != nil {
				const failed = "admit workflow preview"
				slog.WarnContext(ctx, failed, "error", err)
				return nil, protocolAdvice(jsonrpc.CodeInternalError, unavailable)
			}
			defer release()
			actor, err := s.workflowCaller(admitted)
			if err != nil {
				if rejected, ok := errors.AsType[delegationRejectionError](err); ok {
					return nil, protocolAdvice(jsonrpc.CodeInvalidParams, rejected.reason.agentAdvice())
				}
				return nil, protocolAdvice(jsonrpc.CodeInternalError, unavailable)
			}
			catalog := s.catalog.WorkflowCatalog()
			if list, ok := call.(*mcp.ListPromptsRequest); ok {
				return listPrompts(admitted, catalog, actor, list.Params)
			}
			return getPrompt(catalog, actor, call.(*mcp.GetPromptRequest).Params)
		case *mcp.CallToolRequest:
			if strings.HasPrefix(call.Params.Name, workflowPrefix) {
				ctx = context.WithValue(ctx, catalogKey{}, s.catalog.WorkflowCatalog())
			}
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
	actor, err := s.orchestrators.IdentifyForDiscovery(admitted, boundSession(admitted))
	if err != nil {
		if rejected, ok := errors.AsType[delegationRejectionError](err); ok {
			return nil, protocolAdvice(jsonrpc.CodeInvalidParams, rejected.reason.agentAdvice())
		}
		const failed = "identify tool list caller"
		slog.WarnContext(ctx, failed, "error", err)
		return nil, protocolAdvice(jsonrpc.CodeInternalError, unavailable)
	}
	result, err := next(admitted, method, req)
	if list, ok := result.(*mcp.ListToolsResult); ok && err == nil {
		list.Tools = filterTools(
			list.Tools,
			s.catalog.ToolAccess(actor),
			actor.SessionID.IsNone(),
			managedByHooks(admitted),
		)
	}
	return result, err
}

// filterTools returns a fresh slice containing only tools from permitted families.
func filterTools(tools []*mcp.Tool, access ToolAccess, topLevel, hideDiscovery bool) []*mcp.Tool {
	showInit := !hideDiscovery && (access.Subagents || (access.Workflows && topLevel))
	filtered := make([]*mcp.Tool, 0, len(tools))
	for _, tool := range tools {
		if tool.Name == toolInit && !showInit {
			continue
		}
		if hideDiscovery && (tool.Name == toolListSubagents || tool.Name == toolWorkflowList) {
			continue
		}
		if !access.Subagents && strings.HasPrefix(tool.Name, subagentPrefix) {
			continue
		}
		if !access.Workflows && strings.HasPrefix(tool.Name, workflowPrefix) {
			continue
		}
		filtered = append(filtered, tool)
	}
	return filtered
}

// promptPageSize limits the number of permitted prompts per page.
const promptPageSize = 100

// listPrompts paginates only the definitions permitted for the verified caller.
func listPrompts(
	ctx context.Context,
	catalog config.WorkflowCatalog,
	actor session.Identity,
	params *mcp.ListPromptsParams,
) (*mcp.ListPromptsResult, error) {
	const invalidCursor = "Invalid cursor. List prompts again."
	var after string
	if params != nil && params.Cursor != "" {
		id, err := base64.RawURLEncoding.DecodeString(params.Cursor)
		if err != nil {
			const failed = "decode workflow preview cursor"
			slog.WarnContext(ctx, failed, "error", err)
			return nil, protocolAdvice(jsonrpc.CodeInvalidParams, invalidCursor)
		}
		after = string(id)
	}
	result := &mcp.ListPromptsResult{}
	result.Prompts = []*mcp.Prompt{}
	defs := catalog.List(actor.Agent)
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
func getPrompt(
	catalog config.WorkflowCatalog,
	actor session.Identity,
	params *mcp.GetPromptParams,
) (*mcp.GetPromptResult, error) {
	const (
		unavailable = "Prompt unavailable. If prompts are listed, choose one and omit arguments."
		userRole    = "user"
		preview     = "%s\nTo start a new run, call workflow_activate with workflow_id=%q. %s"
		standalone  = "Supply orchestrator_token (from init) and the absolute task directory as cwd."
		delegated   = "Omit orchestrator_token and cwd to use your delegated workspace."
	)
	def, ok := catalog.Lookup(actor.Agent, params.Name)
	if !ok || len(params.Arguments) != 0 {
		return nil, protocolAdvice(jsonrpc.CodeInvalidParams, unavailable)
	}
	guidance := standalone
	if actor.SessionID.IsSome() {
		guidance = delegated
	}
	text := fmt.Sprintf(preview, def.Description, def.ID, guidance)
	//nolint:exhaustruct_v5 // The SDK defaults optional metadata and multi-round-trip fields.
	return &mcp.GetPromptResult{
		Description: def.Description,
		Messages:    []*mcp.PromptMessage{{Role: userRole, Content: &mcp.TextContent{Text: text}}},
	}, nil
}
