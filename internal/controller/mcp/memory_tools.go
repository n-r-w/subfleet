package mcp

import (
	"context"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Memory tool names, descriptions, argument keys, and advertised limits.
const (
	toolMemoryRecall          = subfleetmcp.MemoryRecall
	memoryRecallDescription   = "Search past conversations for relevant passages."
	toolMemoryGet             = subfleetmcp.MemoryGet
	memoryGetDescription      = "Read verbatim turns from a conversation. Use next_cursor to continue a truncated read."
	toolMemoryScan            = subfleetmcp.MemoryScan
	memoryScanDescription     = "Find a literal substring in a conversation."
	toolMemorySessions        = subfleetmcp.MemorySessions
	memorySessionsDescription = "List past conversations and the references you can use to read them."
	toolMemorySketch          = subfleetmcp.MemorySketch
	memorySketchDescription   = "Get a compact extractive overview of a conversation."
	argMemoryScope            = "scope"
	argMemoryBlockType        = "block_type"
	argMemoryBlockTypes       = "block_types"
	argMemoryQuery            = "query"
	jsonSchemaArrayType       = "array"
	argMemoryLimit            = "limit"
	argMemoryMaxChars         = "max_chars"
	argMemoryFrom             = "from"
	argMemoryTo               = "to"
	argMemoryTail             = "tail"
	argMemoryOffset           = "offset"
	memoryRecallLimit         = 20
	memoryListLimit           = 50
	memoryGetChars            = 40000
	memorySketchChars         = 24000
)

// registerMemoryTools registers the complete read-only inventory; discovery filters it by caller.
func (s *Service) registerMemoryTools() {
	registerMemory(s, toolMemoryRecall, memoryRecallDescription, s.toolMemoryRecall, memoryRecallLimit)
	registerMemory(s, toolMemoryGet, memoryGetDescription, s.toolMemoryGet, memoryGetChars)
	registerMemory(s, toolMemoryScan, memoryScanDescription, s.toolMemoryScan, memoryListLimit)
	registerMemory(s, toolMemorySessions, memorySessionsDescription, s.toolMemorySessions, memoryListLimit)
	registerMemory(s, toolMemorySketch, memorySketchDescription, s.toolMemorySketch, memorySketchChars)
}

// registerMemory attaches input constraints before registering the typed SDK handler.
func registerMemory[In, Out any](
	s *Service,
	name, description string,
	handle func(context.Context, *mcp.CallToolRequest, In) (Out, error),
	maximum float64,
) {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(err)
	}
	if property := schema.Properties[argMemoryScope]; property != nil {
		property.Enum = memoryScopeEnum(memory.ScopeAll)
	}
	if property := schema.Properties[argMemoryBlockType]; property != nil {
		property.Enum = []any{
			string(memory.BlockFilterAll), string(memory.BlockFilterConversation), string(memory.BlockFilterThinking),
			string(memory.BlockFilterToolCall), string(memory.BlockFilterToolOutput),
		}
	}
	if property := schema.Properties[argMemoryBlockTypes]; property != nil {
		// Disallow explicit null values in tools/list; callers omit the optional field for the default.
		property.Type = jsonSchemaArrayType
		property.Types = nil
		property.MinItems = new(1)
		if property.Items != nil {
			property.Items.Enum = []any{
				string(memory.BlockFilterConversation), string(memory.BlockFilterThinking),
				string(memory.BlockFilterToolCall), string(memory.BlockFilterToolOutput),
			}
		}
	}
	numeric := []string{argMemoryLimit, argMemoryMaxChars, argMemoryFrom, argMemoryTo, argMemoryTail, argMemoryOffset}
	for _, field := range numeric {
		property := schema.Properties[field]
		if property == nil {
			continue
		}
		minValue := float64(1)
		if field == argMemoryOffset {
			minValue = 0
		}
		property.Minimum = new(minValue)
		if field == argMemoryLimit || field == argMemoryMaxChars {
			property.Maximum = new(maximum)
		}
	}
	if query := schema.Properties[argMemoryQuery]; query != nil {
		query.MinLength = new(1)
	}
	//nolint:exhaustruct_v5 // The SDK defaults optional tool metadata and infers output schema.
	addTool(
		s,
		&mcp.Tool{Name: name, Description: description, Annotations: readOnlyAnnotations(), InputSchema: schema},
		handle,
	)
}

// memoryScopeEnum enumerates only the query scopes allowed by the caller's grant.
func memoryScopeEnum(maximum memory.Scope) []any {
	values := make([]any, 0, int(memory.ScopeAll))
	for scope := memory.ScopeCurrent; scope <= maximum && scope <= memory.ScopeAll; scope++ {
		values = append(values, scope.String())
	}
	return values
}

// toolMemoryRecall admits and translates a recall request.
func (s *Service) toolMemoryRecall(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in memoryRecallRequest,
) (memoryRecallResponse, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return memoryRecallResponse{}, err
	}
	defer release()
	scope := mo.None[memory.Scope]()
	if in.Scope != nil {
		value, parseErr := memory.ParseScope(*in.Scope)
		if parseErr != nil {
			return memoryRecallResponse{}, parseErr
		}
		scope = mo.Some(value)
	}
	result, err := s.usecase.Recall(ctx, caller(ctx, ""), RecallRequest{
		Query:      in.Query,
		Scope:      scope,
		BlockTypes: mcpBlockFilters(in.BlockTypes),
		Role:       mo.PointerToOption(in.Role),
		Since:      mo.PointerToOption(in.Since),
		Until:      mo.PointerToOption(in.Until),
		Limit:      in.Limit,
		Oneline:    in.Oneline,
	})
	return wireRecallResponse(result), err
}

// mcpBlockFilters maps optional block_types strings while preserving nil versus empty slices.
func mcpBlockFilters(raw []string) []memory.BlockFilter {
	if raw == nil {
		return nil
	}
	filters := make([]memory.BlockFilter, len(raw))
	for i, value := range raw {
		filters[i] = memory.BlockFilter(value)
	}
	return filters
}

// toolMemoryGet admits and translates a get request.
func (s *Service) toolMemoryGet(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in memoryGetRequest,
) (memoryGetResponse, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return memoryGetResponse{}, err
	}
	defer release()
	result, err := s.usecase.Get(ctx, caller(ctx, ""), GetRequest{
		TargetID:  mo.PointerToOption(in.TargetID),
		From:      mo.PointerToOption(in.From),
		To:        mo.PointerToOption(in.To),
		Tail:      mo.PointerToOption(in.Tail),
		Cursor:    mo.PointerToOption(in.Cursor),
		BlockType: memory.BlockFilter(in.BlockType),
		MaxChars:  in.MaxChars,
	})
	return wireGetResponse(result), err
}

// toolMemoryScan admits and translates a scan request.
func (s *Service) toolMemoryScan(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in memoryScanRequest,
) (memoryScanResponse, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return memoryScanResponse{}, err
	}
	defer release()
	result, err := s.usecase.Scan(ctx, caller(ctx, ""), ScanRequest{
		Query:    in.Query,
		TargetID: mo.PointerToOption(in.TargetID),
		Limit:    in.Limit,
	})
	return wireScanResponse(result), err
}

// toolMemorySessions admits and translates a sessions request.
func (s *Service) toolMemorySessions(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in memorySessionsRequest,
) (memorySessionsResponse, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return memorySessionsResponse{}, err
	}
	defer release()
	scope := mo.None[memory.Scope]()
	if in.Scope != nil {
		value, parseErr := memory.ParseScope(*in.Scope)
		if parseErr != nil {
			return memorySessionsResponse{}, parseErr
		}
		scope = mo.Some(value)
	}
	result, err := s.usecase.Sessions(ctx, caller(ctx, ""), SessionsRequest{
		Scope:           scope,
		Since:           mo.PointerToOption(in.Since),
		Until:           mo.PointerToOption(in.Until),
		IncludeArchived: mo.PointerToOption(in.IncludeArchived),
		Limit:           in.Limit,
		Offset:          in.Offset,
	})
	return wireSessionsResponse(result), err
}

// toolMemorySketch admits and translates a sketch request.
func (s *Service) toolMemorySketch(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in memorySketchRequest,
) (memorySketchResponse, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return memorySketchResponse{}, err
	}
	defer release()
	result, err := s.usecase.Sketch(ctx, caller(ctx, ""), SketchRequest{
		TargetID: mo.PointerToOption(in.TargetID),
		MaxChars: in.MaxChars,
	})
	return wireSketchResponse(result), err
}
