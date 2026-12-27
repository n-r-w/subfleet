package mcp

import (
	"time"

	"github.com/samber/lo"
	"github.com/samber/mo/option"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// memoryRecallRequest is the argument payload for RecallRequest.
type memoryRecallRequest struct {
	// Natural language or technical terms to find.
	Query string `json:"query" jsonschema:"Text to find."`
	// Explicit scope; otherwise current or workspace.
	Scope *string `json:"scope,omitempty" jsonschema:"Search scope."`
	// Content categories to search; omit to search messages and turn outcomes only.
	BlockTypes []string `json:"block_types,omitempty" jsonschema:"Content categories to search; defaults to conversation."`
	// Optional delegated agent role filter.
	Role *string `json:"role,omitempty" jsonschema:"Only include this role."`
	// Inclusive passage lower time bound.
	Since *time.Time `json:"since,omitempty" jsonschema:"Include activity at or after this RFC 3339 timestamp."`
	// Inclusive passage upper time bound.
	Until *time.Time `json:"until,omitempty" jsonschema:"Include activity at or before this RFC 3339 timestamp."`
	// Maximum hits, or zero for the default.
	Limit int `json:"limit,omitempty" jsonschema:"Maximum results."`
	// Omit neighboring turns and shorten snippets.
	Oneline bool `json:"oneline,omitempty" jsonschema:"Shorten snippets and omit surrounding context."`
}

// memoryRecallResponse is the result payload for RecallResponse.
type memoryRecallResponse struct {
	// Ranking mode used.
	Mode memory.RetrievalMode `json:"mode"`
	// Number of matching candidates in the bounded pool.
	Total int `json:"total"`
	// Whether additional ranked candidates were found.
	HasMore bool `json:"has_more"`
	// Ranked agent-visible passages.
	Hits []memoryRecallHit `json:"hits"`
}

// wireRecallResponse converts the result to MCP JSON fields.
func wireRecallResponse(v RecallResponse) memoryRecallResponse {
	return memoryRecallResponse{
		Mode:    v.Mode,
		Total:   v.Total,
		HasMore: v.HasMore,
		Hits:    lo.Map(v.Hits, wireRecallHit),
	}
}

// memoryRecallHit is the result payload for RecallHit.
type memoryRecallHit struct {
	// Opaque authorized conversation locator.
	TargetID string `json:"target_id"`
	// Current managed chat title.
	Title string `json:"title"`
	// Delegated role, if present.
	Role *string `json:"role,omitempty"`
	// Whether the root is archived.
	Archived bool `json:"archived"`
	// Category of the passage.
	BlockType memory.BlockKind `json:"block_type"`
	// One-based turn suitable for memory_get.
	Turn int64 `json:"turn"`
	// Passage creation time.
	Timestamp time.Time `json:"timestamp"`
	// Verbatim excerpt.
	Snippet string `json:"snippet"`
	// Bounded text from the preceding exchange.
	ContextBefore *string `json:"context_before,omitempty"`
	// Bounded text from the following exchange.
	ContextAfter *string `json:"context_after,omitempty"`
}

// wireRecallHit converts the result to MCP JSON fields.
func wireRecallHit(v RecallHit, _ int) memoryRecallHit {
	return memoryRecallHit{
		TargetID:      v.TargetID,
		Title:         v.Title,
		Role:          v.Role.ToPointer(),
		Archived:      v.Archived,
		BlockType:     v.BlockType,
		Turn:          v.Turn,
		Timestamp:     v.Timestamp,
		Snippet:       v.Snippet,
		ContextBefore: v.ContextBefore.ToPointer(),
		ContextAfter:  v.ContextAfter.ToPointer(),
	}
}

// memorySubagentRef is the result payload for SubagentRef.
type memorySubagentRef struct {
	// Opaque global conversation locator.
	TargetID string `json:"target_id"`
	// Caller-local child ID.
	SessionID string `json:"session_id"`
}

// wireSubagentRef converts the result to MCP JSON fields.
func wireSubagentRef(v SubagentRef) memorySubagentRef {
	return memorySubagentRef(v)
}

// memoryGetRequest is the argument payload for GetRequest.
type memoryGetRequest struct {
	// Omitted to read the caller's own conversation.
	TargetID *string `json:"target_id,omitempty" jsonschema:"Conversation reference. Omit to use this conversation."`
	// First one-based turn.
	From *int64 `json:"from,omitempty" jsonschema:"First turn to read."`
	// Last one-based turn.
	To *int64 `json:"to,omitempty" jsonschema:"Last turn to read."`
	// Read this many recent turns.
	Tail *int64 `json:"tail,omitempty" jsonschema:"Read this many recent turns."`
	// Continuation of an earlier range and block filter.
	Cursor *string `json:"cursor,omitempty" jsonschema:"Continuation returned by a previous read."`
	// Categories requested on the initial read.
	BlockType string `json:"block_type,omitempty" jsonschema:"Filter by content category."`
	// Maximum returned text runes, or zero for the default.
	MaxChars int `json:"max_chars,omitempty" jsonschema:"Maximum returned characters."`
}

// memoryGetResponse is the result payload for GetResponse.
type memoryGetResponse struct {
	// Opaque locator of the selected conversation.
	TargetID string `json:"target_id"`
	// Current managed root title.
	Title string `json:"title"`
	// Delegated role if the target is a child.
	Role *string `json:"role,omitempty"`
	// Number of available turns before filtering.
	TotalTurns int `json:"total_turns"`
	// Chronological page, possibly ending within a turn.
	Turns []memoryGetTurn `json:"turns"`
	// Whether more selected text remains.
	Truncated bool `json:"truncated"`
	// Continuation within or after the last block.
	NextCursor *string `json:"next_cursor,omitempty"`
}

// wireGetResponse converts the result to MCP JSON fields.
func wireGetResponse(v GetResponse) memoryGetResponse {
	return memoryGetResponse{
		TargetID:   v.TargetID,
		Title:      v.Title,
		Role:       v.Role.ToPointer(),
		TotalTurns: v.TotalTurns,
		Turns:      lo.Map(v.Turns, wireGetTurn),
		Truncated:  v.Truncated,
		NextCursor: v.NextCursor.ToPointer(),
	}
}

// memoryGetTurn is the result payload for GetTurn.
type memoryGetTurn struct {
	// One-based turn in the conversation.
	Turn int64 `json:"turn"`
	// Creation time of the first returned block in the turn.
	Timestamp time.Time `json:"timestamp"`
	// Chronological selection of blocks.
	Blocks []memoryGetBlock `json:"blocks"`
}

// wireGetTurn converts the result to MCP JSON fields.
func wireGetTurn(v GetTurn, _ int) memoryGetTurn {
	return memoryGetTurn{
		Turn:      v.Turn,
		Timestamp: v.Timestamp,
		Blocks:    lo.Map(v.Blocks, wireGetBlock),
	}
}

// memoryGetBlock is the result payload for GetBlock.
type memoryGetBlock struct {
	// Content category.
	BlockType memory.BlockKind `json:"block_type"`
	// Sanitized verbatim text.
	Text string `json:"text"`
	// Child locator on a verified delegation marker.
	SubagentRef *memorySubagentRef `json:"subagent_ref,omitempty"`
}

// wireGetBlock converts the result to MCP JSON fields.
func wireGetBlock(v GetBlock, _ int) memoryGetBlock {
	return memoryGetBlock{
		BlockType:   v.BlockType,
		Text:        v.Text,
		SubagentRef: option.Map(wireSubagentRef)(v.SubagentRef).ToPointer(),
	}
}

// memoryScanRequest is the argument payload for ScanRequest.
type memoryScanRequest struct {
	// Literal substring, never regular expression syntax.
	Query string `json:"query" jsonschema:"Text to find."`
	// Omitted to search the caller's own conversation.
	TargetID *string `json:"target_id,omitempty" jsonschema:"Conversation reference. Omit to use this conversation."`
	// Maximum returned hits, or zero for the default.
	Limit int `json:"limit,omitempty" jsonschema:"Maximum results."`
}

// memoryScanResponse is the result payload for ScanResponse.
type memoryScanResponse struct {
	// Opaque locator of the searched conversation.
	TargetID string `json:"target_id"`
	// Number of entries matching the query.
	TotalMatches int `json:"total_matches"`
	// Whether additional hits were omitted.
	Truncated bool `json:"truncated"`
	// Chronological literal matches.
	Hits []memoryScanHit `json:"hits"`
}

// wireScanResponse converts the result to MCP JSON fields.
func wireScanResponse(v ScanResponse) memoryScanResponse {
	return memoryScanResponse{
		TargetID:     v.TargetID,
		TotalMatches: v.TotalMatches,
		Truncated:    v.Truncated,
		Hits:         lo.Map(v.Hits, wireScanHit),
	}
}

// memoryScanHit is the result payload for ScanHit.
type memoryScanHit struct {
	// One-based turn number.
	Turn int64 `json:"turn"`
	// Content category.
	BlockType memory.BlockKind `json:"block_type"`
	// Time of the source entry.
	Timestamp time.Time `json:"timestamp"`
	// Verbatim excerpt surrounding the match.
	Snippet string `json:"snippet"`
	// First turn to read for this entry.
	GetFrom int64 `json:"get_from"`
	// Last turn to read for this entry.
	GetTo int64 `json:"get_to"`
}

// wireScanHit converts the result to MCP JSON fields.
func wireScanHit(v ScanHit, _ int) memoryScanHit {
	return memoryScanHit(v)
}

// memorySessionsRequest is the argument payload for SessionsRequest.
type memorySessionsRequest struct {
	// Explicit scope; otherwise current or workspace.
	Scope *string `json:"scope,omitempty" jsonschema:"Search scope."`
	// Inclusive recency lower bound.
	Since *time.Time `json:"since,omitempty" jsonschema:"Include activity at or after this RFC 3339 timestamp."`
	// Inclusive recency upper bound.
	Until *time.Time `json:"until,omitempty" jsonschema:"Include activity at or before this RFC 3339 timestamp."`
	// Defaults to including archived chats.
	IncludeArchived *bool `json:"include_archived,omitempty" jsonschema:"Include archived chats; defaults to true."`
	// Maximum summaries, or zero for the default.
	Limit int `json:"limit,omitempty" jsonschema:"Maximum results."`
	// Number of summaries to skip.
	Offset int `json:"offset,omitempty" jsonschema:"Number of results to skip."`
}

// memorySessionsResponse is the result payload for SessionsResponse.
type memorySessionsResponse struct {
	// Number of matching sessions before pagination.
	Total int `json:"total"`
	// Whether further summaries match.
	HasMore bool `json:"has_more"`
	// Session summaries ordered by recency.
	Sessions []memorySessionEntry `json:"sessions"`
}

// wireSessionsResponse converts the result to MCP JSON fields.
func wireSessionsResponse(v SessionsResponse) memorySessionsResponse {
	return memorySessionsResponse{
		Total:    v.Total,
		HasMore:  v.HasMore,
		Sessions: lo.Map(v.Sessions, wireSessionEntry),
	}
}

// memorySessionEntry is the result payload for SessionEntry.
type memorySessionEntry struct {
	// Opaque conversation locator.
	TargetID string `json:"target_id"`
	// Current managed root title.
	Title string `json:"title"`
	// Excerpt of the first user prompt.
	OpeningPrompt string `json:"opening_prompt"`
	// Project display name.
	Project string `json:"project"`
	// Current work stage when set.
	WorkStage *string `json:"work_stage,omitempty"`
	// Whether the managed root is archived.
	Archived bool `json:"archived"`
	// Creation time of the conversation.
	CreatedAt time.Time `json:"created_at"`
	// Latest activity time.
	UpdatedAt time.Time `json:"updated_at"`
	// Number of recorded turns.
	Turns int `json:"turns"`
	// Direct child summaries and disambiguating references.
	Subagents []memorySessionChild `json:"subagents"`
}

// wireSessionEntry converts the result to MCP JSON fields.
func wireSessionEntry(v SessionEntry, _ int) memorySessionEntry {
	return memorySessionEntry{
		TargetID:      v.TargetID,
		Title:         v.Title,
		OpeningPrompt: v.OpeningPrompt,
		Project:       v.Project,
		WorkStage:     v.WorkStage.ToPointer(),
		Archived:      v.Archived,
		CreatedAt:     v.CreatedAt,
		UpdatedAt:     v.UpdatedAt,
		Turns:         v.Turns,
		Subagents:     lo.Map(v.Subagents, wireSessionChild),
	}
}

// memorySessionChild is the result payload for SessionChild.
type memorySessionChild struct {
	// Agent role.
	Role string `json:"role"`
	// Caller-local child ID.
	SessionID string `json:"session_id"`
	// Opaque global child locator.
	TargetID string `json:"target_id"`
	// Bounded opening prompt excerpt.
	OpeningPrompt string `json:"opening_prompt"`
	// Latest recorded outcome.
	Outcome *execution.Outcome `json:"outcome,omitempty"`
}

// wireSessionChild converts the result to MCP JSON fields.
func wireSessionChild(v SessionChild, _ int) memorySessionChild {
	return memorySessionChild{
		Role:          v.Role,
		SessionID:     v.SessionID,
		TargetID:      v.TargetID,
		OpeningPrompt: v.OpeningPrompt,
		Outcome:       v.Outcome.ToPointer(),
	}
}

// memorySketchRequest is the argument payload for SketchRequest.
type memorySketchRequest struct {
	// Omitted to read the caller's own conversation.
	TargetID *string `json:"target_id,omitempty" jsonschema:"Conversation reference. Omit to use this conversation."`
	// Maximum excerpt runes, or zero for the default.
	MaxChars int `json:"max_chars,omitempty" jsonschema:"Maximum returned characters."`
}

// memorySketchResponse is the result payload for SketchResponse.
type memorySketchResponse struct {
	// Opaque locator of the selected conversation.
	TargetID string `json:"target_id"`
	// Current managed root title.
	Title string `json:"title"`
	// Count of available turns.
	TotalTurns int `json:"total_turns"`
	// Selection mechanism actually used.
	Mode string `json:"mode"`
	// Selected milestones in chronological order.
	Entries []memorySketchEntry `json:"entries"`
}

// wireSketchResponse converts the result to MCP JSON fields.
func wireSketchResponse(v SketchResponse) memorySketchResponse {
	return memorySketchResponse{
		TargetID:   v.TargetID,
		Title:      v.Title,
		TotalTurns: v.TotalTurns,
		Mode:       v.Mode,
		Entries:    lo.Map(v.Entries, wireSketchEntry),
	}
}

// memorySketchEntry is the result payload for SketchEntry.
type memorySketchEntry struct {
	// One-based turn number.
	Turn int64 `json:"turn"`
	// Creation time of the representative block.
	Timestamp time.Time `json:"timestamp"`
	// Category of the representative excerpt.
	BlockType memory.BlockKind `json:"block_type"`
	// Budgeted verbatim excerpt.
	Excerpt string `json:"excerpt"`
}

// wireSketchEntry converts the result to MCP JSON fields.
func wireSketchEntry(v SketchEntry, _ int) memorySketchEntry {
	return memorySketchEntry(v)
}
