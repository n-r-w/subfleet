package mcp

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
)

// catalogKey carries the generation that admitted this request across SDK schema validation.
type catalogKey struct{}

// workflowRequests applies catalog availability without mutating the shared SDK registry.
func (s *Service) workflowRequests(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch call := req.(type) {
		case *mcp.ListToolsRequest:
			result, err := next(ctx, method, req)
			if list, ok := result.(*mcp.ListToolsResult); ok && err == nil && !s.catalog.WorkflowCatalog().Enabled() {
				list.Tools = slices.DeleteFunc(
					list.Tools,
					func(tool *mcp.Tool) bool { return strings.HasPrefix(tool.Name, workflowPrefix) },
				)
			}
			return result, err
		case *mcp.ListPromptsRequest, *mcp.GetPromptRequest:
			admitted, release, err := s.admitTool(ctx, req)
			if err != nil {
				return nil, err
			}
			defer release()
			actor, err := s.workflowCaller(admitted)
			if err != nil {
				return nil, promptError(toolErrorMessage(method, err))
			}
			catalog := s.catalog.WorkflowCatalog()
			if list, ok := call.(*mcp.ListPromptsRequest); ok {
				return listPrompts(catalog, actor, list.Params)
			}
			return getPrompt(catalog, actor, call.(*mcp.GetPromptRequest).Params)
		case *mcp.CallToolRequest:
			if strings.HasPrefix(call.Params.Name, workflowPrefix) {
				catalog := s.catalog.WorkflowCatalog()
				if !catalog.Enabled() {
					const unavailable = "Workflows are unavailable."
					return presentToolError(unavailable, invalidToolArgumentError(unavailable)), nil
				}
				ctx = context.WithValue(ctx, catalogKey{}, catalog)
			}
		}
		return next(ctx, method, req)
	}
}

// promptPageSize limits the number of permitted prompts per page.
const promptPageSize = 100

// listPrompts paginates only the definitions permitted for the verified caller.
func listPrompts(
	catalog config.WorkflowCatalog,
	actor session.Identity,
	params *mcp.ListPromptsParams,
) (*mcp.ListPromptsResult, error) {
	const invalidCursor = "Invalid cursor. List prompts again."
	var after string
	if params != nil && params.Cursor != "" {
		id, err := base64.RawURLEncoding.DecodeString(params.Cursor)
		if err != nil {
			return nil, promptError(invalidCursor)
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
		preview     = "%s\nTo start a new run, call workflow_activate with workflow_id=%q and a fresh start_key. %s"
		standalone  = "Supply the absolute task directory as cwd."
		delegated   = "Omit cwd to use your delegated workspace."
	)
	def, ok := catalog.Lookup(actor.Agent, params.Name)
	if !ok || len(params.Arguments) != 0 {
		return nil, promptError(unavailable)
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

// promptError uses protocol errors without quoting caller-controlled values.
func promptError(message string) error {
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: message, Data: nil}
}
