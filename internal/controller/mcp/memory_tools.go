package mcp

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Memory tool names, descriptions, argument keys, and advertised limits.
const (
	memoryDefaultSuffix     = " (default %s)."
	toolMemoryRecall        = subfleetmcp.MemoryRecall
	memoryRecallDescription = "Searches user chats and subagent sessions (including earlier turns) by meaning " +
		"and keywords to recover context not in files (such as prior decisions, findings, " +
		"or why something was dropped). Ranked by relevance, not recency (use since/until for recent work). " +
		"Returns excerpts with target_id and turn numbers for memory_get. " +
		"Hits may come from other branches or worktrees (branch, other_worktree); " +
		"verify against local files before assuming changes exist here."
	toolMemoryGet        = subfleetmcp.MemoryGet
	memoryGetDescription = "Reads verbatim 1-based inclusive turns of a user chat or subagent session " +
		"(including earlier turns) when you need the exact record (such as user wording or tool output) " +
		"rather than excerpts. A block reference alone reads just that block. " +
		"Use from/to or tail with the same reference for surrounding turns, or cursor to continue the previous read."
	toolMemoryScan        = subfleetmcp.MemoryScan
	memoryScanDescription = "Finds exact case-insensitive substrings (not regex) in chronological order " +
		"within one user chat or subagent session, including tool calls and outputs by default, " +
		"when you know the wording (such as a symbol or error). Returns turn numbers for memory_get. " +
		"Zero hits rule out only that exact spelling in that session (use memory_recall to search by topic)."
	toolMemorySessions        = subfleetmcp.MemorySessions
	memorySessionsDescription = "Lists available user chats newest first (titles, timestamps, turn counts) " +
		"to find which chat to continue, catch up on recent work, or locate work from a timeframe. " +
		"Returns target_id for memory_recall, memory_sketch, memory_get, or memory_scan."
	toolMemorySketch        = subfleetmcp.MemorySketch
	memorySketchDescription = "Returns a chronological sample of turn excerpts (opening, middle, end) " +
		"from a user chat or subagent session to orient on its goal and outcome quickly. " +
		"Read skipped or clipped turns with memory_get or search specific topics with memory_recall."
	argMemoryScope                  = "scope"
	argMemoryExcludeCurrent         = "exclude_current"
	argMemoryBlockType              = "block_type"
	argMemoryBlockTypes             = "block_types"
	argMemoryQuery                  = "query"
	jsonSchemaNullType              = "null"
	argMemoryLimit                  = "limit"
	argMemoryMaxChars               = "max_chars"
	argMemoryFrom                   = "from"
	argMemoryTo                     = "to"
	argMemoryTail                   = "tail"
	argMemoryOffset                 = "offset"
	argMemoryTargetID               = "target_id"
	argMemoryArchived               = "include_archived"
	memoryScopeCurrentDescription   = "Scope: current (this user chat and its subagents)"
	memoryScopeTreeDescription      = "Scope: current (current user chat and all its subagents)"
	memoryScopeWorkspaceDescription = "workspace (current project, default)"
	memoryScopeAllDescription       = "all (all available projects)"
	memoryTargetPrefix              = "Conversation or block reference (mref_... from memory_recall, memory_sessions, " +
		"or current context"
	memoryTargetSuffix           = ") to a user chat or subagent session. Omit for the current one."
	memoryTargetDescription      = memoryTargetPrefix + memoryTargetSuffix
	memoryChildTargetDescription = memoryTargetPrefix + memoryDirectChildTarget + memoryTargetSuffix
	memoryRecallTargetSuffix     = ") to search one user chat and its subagents, or one subagent session."
	memoryRecallTargetExclusions = " Cannot be combined with scope or exclude_current: true."
	memoryDirectChildTarget      = ", or a direct subagent session_id"
	memoryOffsetDefault          = "0"
	memoryExcludeCurrentDefault  = "false"
	memoryArchivedDefault        = "true"
	invalidDateHint              = "Invalid date format; use YYYY-MM-DD or RFC 3339."
)

// strictRFC3339Pattern rejects non-RFC spellings accepted by Go's time.Parse(time.RFC3339Nano, ...).
var strictRFC3339Pattern = regexp.MustCompile(
	`^\d{4}-\d{2}-\d{2}[Tt]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:[Zz]|[+-](\d{2}):(\d{2}))$`,
)

// registerMemoryTools registers the complete read-only inventory; discovery filters it by caller.
func (s *Service) registerMemoryTools() {
	registerMemory(
		s,
		toolMemoryRecall,
		memoryRecallDescription,
		s.toolMemoryRecall,
		subfleetmcp.RecallDefaultLimit,
		subfleetmcp.RecallMaxLimit,
	)
	registerMemory(
		s,
		toolMemoryGet,
		memoryGetDescription,
		s.toolMemoryGet,
		subfleetmcp.GetDefaultChars,
		subfleetmcp.GetMaxChars,
	)
	registerMemory(
		s,
		toolMemoryScan,
		memoryScanDescription,
		s.toolMemoryScan,
		subfleetmcp.ScanDefaultLimit,
		subfleetmcp.ScanMaxLimit,
	)
	registerMemory(
		s,
		toolMemorySessions,
		memorySessionsDescription,
		s.toolMemorySessions,
		subfleetmcp.SessionsDefaultLimit,
		subfleetmcp.SessionsMaxLimit,
	)
	registerMemory(
		s,
		toolMemorySketch,
		memorySketchDescription,
		s.toolMemorySketch,
		subfleetmcp.SketchDefaultChars,
		subfleetmcp.SketchMaxChars,
	)
}

// registerMemory attaches input constraints before registering the typed SDK handler.
func registerMemory[In, Out any](
	s *Service,
	name, description string,
	handle func(context.Context, *mcp.CallToolRequest, In) (Out, error),
	defaultLimit int,
	maximum float64,
) {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(err)
	}
	describeMemoryArguments(name, schema)
	if property := schema.Properties[argMemoryScope]; property != nil {
		property.Enum = memoryScopeEnum(memory.ScopeAll)
		property.Description = memoryScopeDescription(memory.ScopeAll, false)
	}
	if property := schema.Properties[argMemoryBlockType]; property != nil {
		property.Enum = []any{
			string(memory.BlockFilterAll), string(memory.BlockFilterConversation), string(memory.BlockFilterThinking),
			string(memory.BlockFilterToolCall), string(memory.BlockFilterToolOutput),
		}
	}
	if property := schema.Properties[argMemoryBlockTypes]; property != nil {
		property.MinItems = new(1)
		if property.Items != nil {
			property.Items.Enum = []any{
				string(memory.BlockFilterConversation), string(memory.BlockFilterThinking),
				string(memory.BlockFilterToolCall), string(memory.BlockFilterToolOutput),
			}
		}
	}
	normalizeMemoryOptionalTypes(schema)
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
			value := strconv.Itoa(defaultLimit)
			property.Default = []byte(value)
			property.Description = strings.TrimSuffix(
				property.Description,
				".",
			) + fmt.Sprintf(
				memoryDefaultSuffix,
				value,
			)
		}
		if field == argMemoryOffset {
			property.Default = []byte(memoryOffsetDefault)
		}
	}
	if archived := schema.Properties[argMemoryArchived]; archived != nil {
		archived.Default = []byte(memoryArchivedDefault)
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

// normalizeMemoryOptionalTypes converts nullable two-element pointer unions into single non-null schema types.
func normalizeMemoryOptionalTypes(schema *jsonschema.Schema) {
	for _, property := range schema.Properties {
		// Disallow explicit null values in tools/list; callers omit optional fields for their defaults.
		if property == nil || property.Type != "" || len(property.Types) != 2 {
			continue
		}
		switch {
		case property.Types[0] == jsonSchemaNullType:
			property.Type = property.Types[1]
			property.Types = nil
		case property.Types[1] == jsonSchemaNullType:
			property.Type = property.Types[0]
			property.Types = nil
		}
	}
}

// describeMemoryArguments installs descriptions too long for schema struct tags.
func describeMemoryArguments(name string, schema *jsonschema.Schema) {
	const (
		subagent       = "subagent"
		cursor         = "cursor"
		since          = "since"
		until          = "until"
		excludeCurrent = "Omit the current user chat and its subagents to focus on other chats " +
			"(default false; cannot be combined with scope current or target_id)."
		searchBlocks    = `Content categories. Defaults to ["conversation"] (messages and outcomes).`
		subagentFilter  = "Restrict results to sessions of this subagent name (excludes main user chats)."
		cursorSelection = "Value of next_cursor from a previous response " +
			"(pass the same target_id when reading another chat or session)."
		blockSelection = "Content category (default all; use conversation for messages and outcomes only)."
		sessionSince   = "Inclusive lower bound on last activity: YYYY-MM-DD (UTC) or RFC 3339."
		sessionUntil   = "Inclusive upper bound on last activity: YYYY-MM-DD (UTC) or RFC 3339."
		sketchMaxChars = "Total character budget; higher values sample more turns on long sessions."
	)
	if target := schema.Properties[argMemoryTargetID]; target != nil {
		target.Description = memoryTargetDescription
	}
	switch name {
	case toolMemoryRecall:
		schema.Properties[argMemoryBlockTypes].Description = searchBlocks
		schema.Properties[subagent].Description = subagentFilter
		schema.Properties[argMemoryTargetID].Description = memoryRecallTargetDescription(false, true)
		exclusion := schema.Properties[argMemoryExcludeCurrent]
		exclusion.Description = excludeCurrent
		exclusion.Default = []byte(memoryExcludeCurrentDefault)
	case toolMemoryGet:
		schema.Properties[cursor].Description = cursorSelection
		schema.Properties[argMemoryBlockType].Description = blockSelection
	case toolMemoryScan:
		schema.Properties[argMemoryBlockType].Description = blockSelection
		schema.Properties[argMemoryBlockType].Default = []byte(strconv.Quote(string(memory.BlockFilterAll)))
	case toolMemorySessions:
		schema.Properties[since].Description = sessionSince
		schema.Properties[until].Description = sessionUntil
	case toolMemorySketch:
		schema.Properties[argMemoryMaxChars].Description = sketchMaxChars
	}
}

// memoryRecallTargetDescription describes the reference formats and visible conflicting selectors.
func memoryRecallTargetDescription(subagents, scoped bool) string {
	description := memoryTargetPrefix
	if subagents {
		description += memoryDirectChildTarget
	}
	description += memoryRecallTargetSuffix
	if scoped {
		description += memoryRecallTargetExclusions
	}
	return description
}

// memoryScopeEnum enumerates only the query scopes allowed by the caller's grant.
func memoryScopeEnum(maximum memory.Scope) []any {
	values := make([]any, 0, int(memory.ScopeAll))
	for scope := memory.ScopeCurrent; scope <= maximum && scope <= memory.ScopeAll; scope++ {
		values = append(values, scope.String())
	}
	return values
}

// memoryScopeDescription lists only the scoped choices shown to this caller.
func memoryScopeDescription(maximum memory.Scope, delegated bool) string {
	current := memoryScopeCurrentDescription
	if delegated {
		current = memoryScopeTreeDescription
	}
	if maximum == memory.ScopeAll {
		return current + ", " + memoryScopeWorkspaceDescription + ", or " + memoryScopeAllDescription + "."
	}
	return current + " or " + memoryScopeWorkspaceDescription + "."
}

// memoryDates parses the shared optional date bounds accepted by memory listings and recall.
func memoryDates(since, until *string) (lower, upper mo.Option[time.Time], err error) {
	lower, err = memoryDate(since, false)
	if err != nil {
		return mo.None[time.Time](), mo.None[time.Time](), err
	}
	upper, err = memoryDate(until, true)
	return lower, upper, err
}

// memoryDate expands a date-only upper bound to the last nanosecond of its UTC day.
func memoryDate(raw *string, upper bool) (mo.Option[time.Time], error) {
	if raw == nil {
		return mo.None[time.Time](), nil
	}
	day, err := time.Parse(time.DateOnly, *raw)
	if err == nil {
		if upper {
			day = day.AddDate(0, 0, 1).Add(-time.Nanosecond)
		}
		return mo.Some(day), nil
	}
	if !validRFC3339Shape(*raw) {
		return mo.None[time.Time](), memory.NewQueryError(invalidDateHint)
	}
	stamp, err := time.Parse(time.RFC3339Nano, strings.ToUpper(*raw))
	if err != nil {
		return mo.None[time.Time](), memory.NewQueryError(invalidDateHint)
	}
	return mo.Some(stamp), nil
}

// validRFC3339Shape rejects permissive Go timestamp spellings and out-of-range timezone offsets.
func validRFC3339Shape(raw string) bool {
	matches := strictRFC3339Pattern.FindStringSubmatch(raw)
	if matches == nil {
		return false
	}
	if matches[1] == "" {
		return true
	}
	hours, err := strconv.Atoi(matches[1])
	if err != nil || hours > 23 {
		return false
	}
	minutes, err := strconv.Atoi(matches[2])
	return err == nil && minutes <= 59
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
	since, until, err := memoryDates(in.Since, in.Until)
	if err != nil {
		return memoryRecallResponse{}, err
	}
	result, err := s.usecase.Recall(ctx, caller(ctx, ""), RecallRequest{
		TargetID:       mo.PointerToOption(in.TargetID),
		ExcludeCurrent: in.ExcludeCurrent,
		Query:          in.Query,
		Scope:          scope,
		BlockTypes:     mcpBlockFilters(in.BlockTypes),
		Subagent:       mo.PointerToOption(in.Subagent),
		Since:          since,
		Until:          until,
		Limit:          in.Limit,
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
		Offset:    in.Offset,
		BlockType: memory.BlockFilter(in.BlockType),
		From:      mo.PointerToOption(in.From),
		To:        mo.PointerToOption(in.To),
		Query:     in.Query,
		TargetID:  mo.PointerToOption(in.TargetID),
		Limit:     in.Limit,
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
	since, until, err := memoryDates(in.Since, in.Until)
	if err != nil {
		return memorySessionsResponse{}, err
	}
	result, err := s.usecase.Sessions(ctx, caller(ctx, ""), SessionsRequest{
		Scope:           scope,
		Since:           since,
		Until:           until,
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
