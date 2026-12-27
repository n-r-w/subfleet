package mcp

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// CallerContext describes the bound agent's identity and maximum memory access.
type CallerContext struct {
	ConversationKey     string       // Caller-owned managed chat or global child session ID.
	RootID              string       // Enclosing managed root ID.
	RootProjectKey      string       // Canonical project owning the managed root.
	RootProjectExcluded bool         // Root project exclusion at call admission.
	MaxScope            memory.Scope // Maximum scope granted to this caller.
}

// RecallRequest selects ranked passages for an authorized agent.
type RecallRequest struct {
	TargetID       mo.Option[string]       // Reference to a user chat tree or a single subagent session.
	ExcludeCurrent bool                    // Exclude the caller's root conversation tree.
	Query          string                  // Natural language or technical terms to find.
	Scope          mo.Option[memory.Scope] // Explicit scope; otherwise current or workspace.
	BlockTypes     []memory.BlockFilter    // Content categories to search; nil defaults to conversation messages.
	Subagent       mo.Option[string]       // Name of the delegated subagent, if present.
	Since          mo.Option[time.Time]    // Inclusive passage lower time bound.
	Until          mo.Option[time.Time]    // Inclusive passage upper time bound.
	Limit          int                     // Maximum hits, or zero for the default.
}

// RecallResponse reports ranked hits and whether the available pool had more candidates.
type RecallResponse struct {
	HasMore bool        // Whether additional ranked candidates were found.
	Hits    []RecallHit // Ranked agent-visible passages.
}

// RecallHit holds a repeatable reference and a verbatim excerpt.
type RecallHit struct {
	Branch        mo.Option[string] // Known branch of the linked worktree.
	OtherWorktree bool              // Whether the root is in a different active linked worktree.

	TargetID  string            // Opaque authorized conversation locator.
	Title     string            // Current managed chat title.
	Project   mo.Option[string] // Project display name for cross-project queries.
	Subagent  mo.Option[string] // Name of the delegated subagent, if present.
	Archived  bool              // Whether the root is archived.
	BlockType memory.BlockKind  // Category of the passage.
	Turn      int64             // One-based turn suitable for memory_get.
	Timestamp time.Time         // Passage creation time.
	Snippet   string            // Verbatim excerpt.
}

// GetRequest selects a range or resumes one bounded verbatim read.
type GetRequest struct {
	TargetID  mo.Option[string]  // Omitted to read the caller's own conversation.
	From      mo.Option[int64]   // First one-based turn.
	To        mo.Option[int64]   // Last one-based turn.
	Tail      mo.Option[int64]   // Read this many recent turns.
	Cursor    mo.Option[string]  // Continuation of an earlier range and block filter.
	BlockType memory.BlockFilter // Categories requested on the initial read.
	MaxChars  int                // Maximum returned text runes, or zero for the default.
}

// GetResponse holds a page of durable verbatim blocks.
type GetResponse struct {
	Branch        mo.Option[string] // Known branch of the linked worktree.
	OtherWorktree bool              // Whether the root is in a different active linked worktree.

	Title      string            // Current managed root title.
	Subagent   mo.Option[string] // Name of the delegated subagent, if present.
	TotalTurns int               // Number of available turns before filtering.
	Turns      []GetTurn         // Chronological page, possibly ending within a turn.
	NextCursor mo.Option[string] // Continuation within or after the last block.
}

// GetTurn holds the projected blocks of one exchange.
type GetTurn struct {
	Turn      int64      // One-based turn in the conversation.
	Timestamp time.Time  // Creation time of the first returned block in the turn.
	Blocks    []GetBlock // Chronological selection of blocks.
}

// GetBlock is a verbatim passage of one rendered entry.
type GetBlock struct {
	BlockType        memory.BlockKind  // Content category.
	Text             string            // Sanitized verbatim text.
	SubagentTargetID mo.Option[string] // Child locator on a verified delegation marker.
}

// ScanRequest selects a literal query within one conversation.
type ScanRequest struct {
	Offset    int                // Number of matching entries to skip.
	BlockType memory.BlockFilter // Content category; defaults to all.
	From      mo.Option[int64]   // Inclusive first turn, starting at one.
	To        mo.Option[int64]   // Inclusive last turn.
	Query     string             // Literal substring, never regular expression syntax.
	TargetID  mo.Option[string]  // Omitted to search the caller's own conversation.
	Limit     int                // Maximum returned hits, or zero for the default.
}

// ScanResponse returns chronological matching entries without index involvement.
type ScanResponse struct {
	TotalMatches int       // Number of entries matching the query and filters.
	HasMore      bool      // Whether another page of matching entries is available.
	Hits         []ScanHit // Chronological literal matches.
}

// ScanHit identifies a matching entry and its turn number.
type ScanHit struct {
	SubagentTargetID mo.Option[string] // Reference to the child in a verified delegation marker.
	Turn             int64             // One-based turn number.
	BlockType        memory.BlockKind  // Content category.
	Timestamp        time.Time         // Time of the source entry.
	Snippet          string            // Verbatim excerpt surrounding the match.
}

// SessionsRequest selects an authorized page of durable conversation summaries.
type SessionsRequest struct {
	Scope           mo.Option[memory.Scope] // Explicit scope; otherwise current or workspace.
	Since           mo.Option[time.Time]    // Inclusive recency lower bound.
	Until           mo.Option[time.Time]    // Inclusive recency upper bound.
	IncludeArchived mo.Option[bool]         // Defaults to including archived chats.
	Limit           int                     // Maximum summaries, or zero for the default.
	Offset          int                     // Number of summaries to skip.
}

// SessionsResponse carries a page of current session summaries.
type SessionsResponse struct {
	HasMore  bool           // Whether further summaries match.
	Sessions []SessionEntry // Session summaries ordered by recency.
}

// SessionEntry describes a conversation and its latest activity.
type SessionEntry struct {
	Branch        mo.Option[string] // Known branch of the linked worktree.
	OtherWorktree bool              // Whether the root is in a different active linked worktree.

	TargetID  string            // Opaque conversation locator.
	Title     string            // Current managed root title.
	Project   mo.Option[string] // Project display name for cross-project queries.
	Archived  bool              // Whether the managed root is archived.
	UpdatedAt time.Time         // Latest activity time.
	Turns     int               // Number of recorded turns.
}

// SketchRequest selects a bounded extractive conversation overview.
type SketchRequest struct {
	TargetID mo.Option[string] // Omitted to read the caller's own conversation.
	MaxChars int               // Maximum excerpt runes, or zero for the default.
}

// SketchResponse returns chronological milestones without external inference.
type SketchResponse struct {
	Branch        mo.Option[string] // Known branch of the linked worktree.
	OtherWorktree bool              // Whether the root is in a different active linked worktree.

	Title      string            // Current managed root title.
	Subagent   mo.Option[string] // Name of the delegated subagent, if present.
	TotalTurns int               // Count of available turns.
	Entries    []SketchEntry     // Selected milestones in chronological order.
}

// SketchEntry represents one selected turn.
type SketchEntry struct {
	Turn      int64            // One-based turn number.
	Timestamp time.Time        // Creation time of the representative block.
	BlockType memory.BlockKind // Category of the representative excerpt.
	Excerpt   string           // Budgeted verbatim excerpt.
}
