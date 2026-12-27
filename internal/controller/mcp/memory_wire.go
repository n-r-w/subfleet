package mcp

import (
	"time"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// memoryRecallRequest is the argument payload for RecallRequest.
type memoryRecallRequest struct {
	// Reference to a user chat tree or an individual subagent session.
	TargetID *string `json:"target_id,omitempty"`
	// Excludes the caller's root conversation tree from a broader search.
	ExcludeCurrent bool `json:"exclude_current,omitempty"`
	// Natural language or technical terms to find.
	Query string `json:"query" jsonschema:"Topic or keywords to search for."`
	// Explicit scope; otherwise current or workspace.
	Scope *string `json:"scope,omitempty"`
	// Content categories to search; omit to search messages and turn outcomes only.
	BlockTypes []string `json:"block_types,omitempty"`
	// Name of the delegated subagent to match.
	Subagent *string `json:"subagent,omitempty"`
	// Inclusive passage lower time bound.
	Since *string `json:"since,omitempty" jsonschema:"Inclusive lower time bound: YYYY-MM-DD (UTC) or RFC 3339."`
	// Inclusive passage upper time bound.
	Until *string `json:"until,omitempty" jsonschema:"Inclusive upper time bound: YYYY-MM-DD (UTC) or RFC 3339."`
	// Maximum hits, or zero for the default.
	Limit int `json:"limit,omitempty" jsonschema:"Maximum results."`
}

// memoryRecallResponse is the result payload for RecallResponse.
type memoryRecallResponse struct {
	// Whether additional ranked candidates were found.
	HasMore bool `json:"has_more,omitempty"`
	// Ranked agent-visible passages.
	Hits []memoryRecallHit `json:"hits"`
}

// wireRecallResponse converts the result to MCP JSON fields.
func wireRecallResponse(v RecallResponse) memoryRecallResponse {
	return memoryRecallResponse{
		HasMore: v.HasMore,
		Hits:    lo.Map(v.Hits, wireRecallHit),
	}
}

// memoryRecallHit is the result payload for RecallHit.
type memoryRecallHit struct {
	// Known branch of the linked worktree.
	Branch *string `json:"branch,omitempty"`
	// Whether the root is in a different active linked worktree.
	OtherWorktree bool `json:"other_worktree,omitempty"`
	// Opaque authorized conversation locator.
	TargetID string `json:"target_id"`
	// Current managed chat title.
	Title string `json:"title"`
	// Project display name for cross-project queries.
	Project *string `json:"project,omitempty"`
	// Name of the delegated subagent, if present.
	Subagent *string `json:"subagent,omitempty"`
	// Whether the root is archived.
	Archived bool `json:"archived,omitempty"`
	// Category of the passage.
	BlockType memory.BlockKind `json:"block_type"`
	// One-based turn suitable for memory_get.
	Turn int64 `json:"turn"`
	// Passage creation time.
	Timestamp time.Time `json:"timestamp"`
	// Verbatim excerpt.
	Snippet string `json:"snippet"`
}

// wireRecallHit converts the result to MCP JSON fields.
func wireRecallHit(v RecallHit, _ int) memoryRecallHit {
	return memoryRecallHit{
		Branch:        v.Branch.ToPointer(),
		OtherWorktree: v.OtherWorktree,

		TargetID:  v.TargetID,
		Title:     v.Title,
		Project:   v.Project.ToPointer(),
		Subagent:  v.Subagent.ToPointer(),
		Archived:  v.Archived,
		BlockType: v.BlockType,
		Turn:      v.Turn,
		Timestamp: v.Timestamp,
		Snippet:   v.Snippet,
	}
}

// memoryGetRequest is the argument payload for GetRequest.
type memoryGetRequest struct {
	// Omitted to read the caller's own conversation.
	TargetID *string `json:"target_id,omitempty"`
	// First one-based turn.
	From *int64 `json:"from,omitempty" jsonschema:"First turn to read (default 1)."`
	// Last one-based turn.
	To *int64 `json:"to,omitempty" jsonschema:"Last turn to read (default: last turn)."`
	// Read this many recent turns.
	Tail *int64 `json:"tail,omitempty" jsonschema:"Read this many recent turns."`
	// Continuation of an earlier range and block filter.
	Cursor *string `json:"cursor,omitempty"`
	// Categories requested on the initial read.
	BlockType string `json:"block_type,omitempty"`
	// Maximum returned text runes, or zero for the default.
	MaxChars int `json:"max_chars,omitempty" jsonschema:"Maximum returned characters."`
}

// memoryGetResponse is the result payload for GetResponse.
type memoryGetResponse struct {
	// Known branch of the linked worktree.
	Branch *string `json:"branch,omitempty"`
	// Whether the root is in a different active linked worktree.
	OtherWorktree bool `json:"other_worktree,omitempty"`
	// Current managed root title.
	Title string `json:"title"`
	// Name of the delegated subagent if the target is a child.
	Subagent *string `json:"subagent,omitempty"`
	// Number of available turns before filtering.
	TotalTurns int `json:"total_turns"`
	// Chronological page, possibly ending within a turn.
	Turns []memoryGetTurn `json:"turns"`
	// Continuation within or after the last block.
	NextCursor *string `json:"next_cursor,omitempty"`
}

// wireGetResponse converts the result to MCP JSON fields.
func wireGetResponse(v GetResponse) memoryGetResponse {
	return memoryGetResponse{
		Branch:        v.Branch.ToPointer(),
		OtherWorktree: v.OtherWorktree,

		Title:      v.Title,
		Subagent:   v.Subagent.ToPointer(),
		TotalTurns: v.TotalTurns,
		Turns:      lo.Map(v.Turns, wireGetTurn),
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
	SubagentTargetID *string `json:"subagent_target_id,omitempty"`
}

// wireGetBlock converts the result to MCP JSON fields.
func wireGetBlock(v GetBlock, _ int) memoryGetBlock {
	return memoryGetBlock{
		BlockType:        v.BlockType,
		Text:             v.Text,
		SubagentTargetID: v.SubagentTargetID.ToPointer(),
	}
}

// memoryScanRequest is the argument payload for ScanRequest.
type memoryScanRequest struct {
	// Number of matching entries to skip.
	Offset int `json:"offset,omitempty" jsonschema:"Matches to skip for pagination (default 0)."`
	// Content category; defaults to all.
	BlockType string `json:"block_type,omitempty"`
	// Inclusive first turn, starting at one.
	From *int64 `json:"from,omitempty" jsonschema:"First turn to search (inclusive)."`
	// Inclusive last turn.
	To *int64 `json:"to,omitempty" jsonschema:"Last turn to search (inclusive)."`
	// Literal substring, never regular expression syntax.
	Query string `json:"query" jsonschema:"Exact text to find."`
	// Omitted to search the caller's own conversation.
	TargetID *string `json:"target_id,omitempty"`
	// Maximum returned hits, or zero for the default.
	Limit int `json:"limit,omitempty" jsonschema:"Maximum matches."`
}

// memoryScanResponse is the result payload for ScanResponse.
type memoryScanResponse struct {
	// Whether another page of matching entries is available.
	HasMore bool `json:"has_more,omitempty"`
	// Number of entries matching the query and filters.
	TotalMatches int `json:"total_matches"`
	// Chronological literal matches.
	Hits []memoryScanHit `json:"hits"`
}

// wireScanResponse converts the result to MCP JSON fields.
func wireScanResponse(v ScanResponse) memoryScanResponse {
	return memoryScanResponse{
		HasMore:      v.HasMore,
		TotalMatches: v.TotalMatches,
		Hits:         lo.Map(v.Hits, wireScanHit),
	}
}

// memoryScanHit is the result payload for ScanHit.
type memoryScanHit struct {
	// Reference to the child in a verified delegation marker.
	SubagentTargetID *string `json:"subagent_target_id,omitempty"`
	// One-based turn number.
	Turn int64 `json:"turn"`
	// Content category.
	BlockType memory.BlockKind `json:"block_type"`
	// Time of the source entry.
	Timestamp time.Time `json:"timestamp"`
	// Verbatim excerpt surrounding the match.
	Snippet string `json:"snippet"`
}

// wireScanHit converts the result to MCP JSON fields.
func wireScanHit(v ScanHit, _ int) memoryScanHit {
	return memoryScanHit{
		SubagentTargetID: v.SubagentTargetID.ToPointer(),
		Turn:             v.Turn,
		BlockType:        v.BlockType,
		Timestamp:        v.Timestamp,
		Snippet:          v.Snippet,
	}
}

// memorySessionsRequest is the argument payload for SessionsRequest.
type memorySessionsRequest struct {
	// Explicit scope; otherwise current or workspace.
	Scope *string `json:"scope,omitempty"`
	// Inclusive recency lower bound.
	Since *string `json:"since,omitempty"`
	// Inclusive recency upper bound.
	Until *string `json:"until,omitempty"`
	// Defaults to including archived chats.
	IncludeArchived *bool `json:"include_archived,omitempty" jsonschema:"Include archived user chats (default true)."`
	// Maximum summaries, or zero for the default.
	Limit int `json:"limit,omitempty" jsonschema:"Maximum user chats per page."`
	// Number of summaries to skip.
	Offset int `json:"offset,omitempty" jsonschema:"User chats to skip for pagination (default 0)."`
}

// memorySessionsResponse is the result payload for SessionsResponse.
type memorySessionsResponse struct {
	// Whether further summaries match.
	HasMore bool `json:"has_more,omitempty"`
	// Session summaries ordered by recency.
	Sessions []memorySessionEntry `json:"sessions"`
}

// wireSessionsResponse converts the result to MCP JSON fields.
func wireSessionsResponse(v SessionsResponse) memorySessionsResponse {
	return memorySessionsResponse{
		HasMore:  v.HasMore,
		Sessions: lo.Map(v.Sessions, wireSessionEntry),
	}
}

// memorySessionEntry is the result payload for SessionEntry.
type memorySessionEntry struct {
	// Known branch of the linked worktree.
	Branch *string `json:"branch,omitempty"`
	// Whether the root is in a different active linked worktree.
	OtherWorktree bool `json:"other_worktree,omitempty"`
	// Opaque conversation locator.
	TargetID string `json:"target_id"`
	// Current managed root title.
	Title string `json:"title"`
	// Project display name.
	Project *string `json:"project,omitempty"`
	// Whether the managed root is archived.
	Archived bool `json:"archived,omitempty"`
	// Latest activity time.
	UpdatedAt time.Time `json:"updated_at"`
	// Number of recorded turns.
	Turns int `json:"turns"`
}

// wireSessionEntry converts the result to MCP JSON fields.
func wireSessionEntry(v SessionEntry, _ int) memorySessionEntry {
	return memorySessionEntry{
		Branch:        v.Branch.ToPointer(),
		OtherWorktree: v.OtherWorktree,

		TargetID:  v.TargetID,
		Title:     v.Title,
		Project:   v.Project.ToPointer(),
		Archived:  v.Archived,
		UpdatedAt: v.UpdatedAt,
		Turns:     v.Turns,
	}
}

// memorySketchRequest is the argument payload for SketchRequest.
type memorySketchRequest struct {
	// Omitted to read the caller's own conversation.
	TargetID *string `json:"target_id,omitempty"`
	// Maximum excerpt runes, or zero for the default.
	MaxChars int `json:"max_chars,omitempty" jsonschema:"Maximum returned characters."`
}

// memorySketchResponse is the result payload for SketchResponse.
type memorySketchResponse struct {
	// Known branch of the linked worktree.
	Branch *string `json:"branch,omitempty"`
	// Whether the root is in a different active linked worktree.
	OtherWorktree bool `json:"other_worktree,omitempty"`
	// Current managed root title.
	Title string `json:"title"`
	// Name of the delegated subagent, if present.
	Subagent *string `json:"subagent,omitempty"`
	// Count of available turns.
	TotalTurns int `json:"total_turns"`
	// Selected milestones in chronological order.
	Entries []memorySketchEntry `json:"entries"`
}

// wireSketchResponse converts the result to MCP JSON fields.
func wireSketchResponse(v SketchResponse) memorySketchResponse {
	return memorySketchResponse{
		Branch:        v.Branch.ToPointer(),
		OtherWorktree: v.OtherWorktree,

		Title:      v.Title,
		Subagent:   v.Subagent.ToPointer(),
		TotalTurns: v.TotalTurns,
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
