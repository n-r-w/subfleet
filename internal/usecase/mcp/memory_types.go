package mcp

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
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
	Query      string                  // Natural language or technical terms to find.
	Scope      mo.Option[memory.Scope] // Explicit scope; otherwise current or workspace.
	BlockTypes []memory.BlockFilter    // Content categories to search; nil defaults to conversation messages.
	Role       mo.Option[string]       // Optional delegated agent role filter.
	Since      mo.Option[time.Time]    // Inclusive passage lower time bound.
	Until      mo.Option[time.Time]    // Inclusive passage upper time bound.
	Limit      int                     // Maximum hits, or zero for the default.
	Oneline    bool                    // Omit neighboring turns and shorten snippets.
}

// RecallResponse reports ranked hits and whether the available pool had more candidates.
type RecallResponse struct {
	Mode    memory.RetrievalMode // Ranking mode used.
	Total   int                  // Number of matching candidates in the bounded pool.
	HasMore bool                 // Whether additional ranked candidates were found.
	Hits    []RecallHit          // Ranked agent-visible passages.
}

// RecallHit holds a repeatable reference and a verbatim excerpt.
type RecallHit struct {
	TargetID      string            // Opaque authorized conversation locator.
	Title         string            // Current managed chat title.
	Role          mo.Option[string] // Delegated role, if present.
	Archived      bool              // Whether the root is archived.
	BlockType     memory.BlockKind  // Category of the passage.
	Turn          int64             // One-based turn suitable for memory_get.
	Timestamp     time.Time         // Passage creation time.
	Snippet       string            // Verbatim excerpt.
	ContextBefore mo.Option[string] // Bounded text from the preceding exchange.
	ContextAfter  mo.Option[string] // Bounded text from the following exchange.
}

// SubagentRef identifies a child conversation with both usable locators.
type SubagentRef struct {
	TargetID  string // Opaque global conversation locator.
	SessionID string // Caller-local child ID.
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
	TargetID   string            // Opaque locator of the selected conversation.
	Title      string            // Current managed root title.
	Role       mo.Option[string] // Delegated role if the target is a child.
	TotalTurns int               // Number of available turns before filtering.
	Turns      []GetTurn         // Chronological page, possibly ending within a turn.
	Truncated  bool              // Whether more selected text remains.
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
	BlockType   memory.BlockKind       // Content category.
	Text        string                 // Sanitized verbatim text.
	SubagentRef mo.Option[SubagentRef] // Child locator on a verified delegation marker.
}

// ScanRequest selects a literal query within one conversation.
type ScanRequest struct {
	Query    string            // Literal substring, never regular expression syntax.
	TargetID mo.Option[string] // Omitted to search the caller's own conversation.
	Limit    int               // Maximum returned hits, or zero for the default.
}

// ScanResponse returns chronological matching entries without index involvement.
type ScanResponse struct {
	TargetID     string    // Opaque locator of the searched conversation.
	TotalMatches int       // Number of entries matching the query.
	Truncated    bool      // Whether additional hits were omitted.
	Hits         []ScanHit // Chronological literal matches.
}

// ScanHit identifies a matching entry and its corresponding get range.
type ScanHit struct {
	Turn      int64            // One-based turn number.
	BlockType memory.BlockKind // Content category.
	Timestamp time.Time        // Time of the source entry.
	Snippet   string           // Verbatim excerpt surrounding the match.
	GetFrom   int64            // First turn to read for this entry.
	GetTo     int64            // Last turn to read for this entry.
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
	Total    int            // Number of matching sessions before pagination.
	HasMore  bool           // Whether further summaries match.
	Sessions []SessionEntry // Session summaries ordered by recency.
}

// SessionEntry combines editable metadata with immutable prompt and child evidence.
type SessionEntry struct {
	TargetID      string            // Opaque conversation locator.
	Title         string            // Current managed root title.
	OpeningPrompt string            // Excerpt of the first user prompt.
	Project       string            // Project display name.
	WorkStage     mo.Option[string] // Current work stage when set.
	Archived      bool              // Whether the managed root is archived.
	CreatedAt     time.Time         // Creation time of the conversation.
	UpdatedAt     time.Time         // Latest activity time.
	Turns         int               // Number of recorded turns.
	Subagents     []SessionChild    // Direct child summaries and disambiguating references.
}

// SessionChild describes one directly owned child.
type SessionChild struct {
	Role          string                       // Agent role.
	SessionID     string                       // Caller-local child ID.
	TargetID      string                       // Opaque global child locator.
	OpeningPrompt string                       // Bounded opening prompt excerpt.
	Outcome       mo.Option[execution.Outcome] // Latest recorded outcome.
}

// SketchRequest selects a bounded extractive conversation overview.
type SketchRequest struct {
	TargetID mo.Option[string] // Omitted to read the caller's own conversation.
	MaxChars int               // Maximum excerpt runes, or zero for the default.
}

// SketchMode identifies the mechanism used to select milestones.
type SketchMode string

// Sketch modes distinguish stored-vector novelty and structural sampling.
const (
	SketchVector     SketchMode = "vector"
	SketchStructural SketchMode = "structural"
)

// SketchResponse returns chronological milestones without external inference.
type SketchResponse struct {
	TargetID   string        // Opaque locator of the selected conversation.
	Title      string        // Current managed root title.
	TotalTurns int           // Count of available turns.
	Mode       SketchMode    // Selection mechanism actually used.
	Entries    []SketchEntry // Selected milestones in chronological order.
}

// SketchEntry represents one selected turn.
type SketchEntry struct {
	Turn      int64            // One-based turn number.
	Timestamp time.Time        // Creation time of the representative block.
	BlockType memory.BlockKind // Category of the representative excerpt.
	Excerpt   string           // Budgeted verbatim excerpt.
}
