package web

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// SearchRequest selects global, project, or conversation history for the operator.
type SearchRequest struct {
	Query            string               // Literal substring or ranked search text.
	Scope            memory.Scope         // Selected operator scope.
	TaskID           mo.Option[string]    // Current managed task, when scoped to a chat.
	SessionID        mo.Option[string]    // Current delegated conversation, when selected.
	ProjectKey       mo.Option[string]    // Canonical project for workspace scope.
	GroupFilter      projectgroup.Filter  // Project group scope for human history search.
	IncludeArchived  mo.Option[bool]      // Defaults to including archive.
	IncludeSubagents mo.Option[bool]      // Defaults to including delegated chats.
	BlockKinds       []memory.BlockFilter // Categories to search; nil defaults to conversation messages.
	Period           string               // Optional all, 1d, 7d, or 30d time filter.
	Exact            bool                 // Bypass the derived index and providers.
	Limit            int                  // Maximum hits, or zero for the default.
}

// SearchResponse reports retrieval mode, degradation and matching jumps.
type SearchResponse struct {
	Mode                    memory.RetrievalMode // Retrieval mode actually used.
	DegradedReason          mo.Option[string]    // Why a requested ranking stage was unavailable.
	ExcludedProjectsOmitted bool                 // Whether project policy reduced the result scope.
	Hits                    []SearchHit          // Ranked or literal timeline jumps.
}

// SearchHit describes a preview and locates the exact rendered history row.
type SearchHit struct {
	MemoryRef    string            // Conversation reference accepted by the memory tools.
	ID           string            // Stable hit identity for the result list.
	TaskID       string            // Managed root ID.
	SessionID    mo.Option[string] // Delegated session ID, if applicable.
	Title        string            // Current managed title.
	ProjectKey   string            // Canonical project key.
	ProjectName  string            // Current project display name.
	Role         mo.Option[string] // Delegated role, if applicable.
	Archived     bool              // Managed archive state.
	BlockKind    memory.BlockKind  // Content category.
	TurnOrdinal  int64             // Durable turn identity.
	AnchorCursor int64             // Cursor of the visible target row.
	AnchorSlot   int               // Stable slot at the cursor.
	CreatedAt    time.Time         // Source block creation time.
	Snippet      string            // Sanitized context for the hit.
	MatchRanges  []MatchRange      // UTF-16 ranges within Snippet.
	SemanticOnly bool              // Whether vector retrieval alone supplied this hit.
}

// BlockReference labels an opaque locator for a single readable block.
type BlockReference struct {
	Kind      memory.BlockKind // Content selected by this action.
	Reference string           // Target accepted by the memory tools.
}

// FindRequest selects an exact query over one durable conversation including open content.
type FindRequest struct {
	TaskID    mo.Option[string] // Managed task, mutually exclusive with SessionID.
	SessionID mo.Option[string] // Delegated conversation, mutually exclusive with TaskID.
	Query     string            // Literal query.
	Limit     int               // Maximum entries, or zero for the default.
	Offset    int               // Number of matching entries to skip.
}

// FindResponse returns a page of visible matching timeline entries.
type FindResponse struct {
	TotalEntries int         // Number of matching rendered entries.
	HasMore      bool        // Whether another page of entries exists.
	Matches      []FindMatch // Chronological entry matches.
}

// FindMatch identifies a visible matching row and its literal highlight.
type FindMatch struct {
	AnchorCursor int64            // Cursor of the visible target row.
	AnchorSlot   int              // Stable slot at the cursor.
	TurnOrdinal  int64            // Durable turn identity.
	BlockKind    memory.BlockKind // Category of the matched block.
	CreatedAt    time.Time        // Source block creation time.
	Snippet      string           // Sanitized context around the first match.
	MatchRanges  []MatchRange     // UTF-16 match ranges within Snippet.
}

// ProjectMemoryReceipt confirms the saved policy and whether catch-up was queued.
type ProjectMemoryReceipt struct {
	ProjectKey     string // Canonical project identity.
	Excluded       bool   // Saved exclusion policy.
	IndexingQueued bool   // Whether background indexing was requested.
}

// StatusSnapshot reports memory availability and optional detailed diagnostics.
type StatusSnapshot struct {
	Enabled         bool                     // Whether memory is enabled.
	InteractiveMode memory.RetrievalMode     // Ranked retrieval mode without agent reranking.
	Embeddings      ProviderStatus           // Embeddings configuration and health.
	Reranker        ProviderStatus           // Agent reranker configuration and health.
	Index           IndexStatus              // Derived index counts, health, and rebuild progress.
	Project         mo.Option[ProjectStatus] // Requested project status, when selected.
}

// ProviderStatus reports independent health for one inference provider.
type ProviderStatus struct {
	Status memory.ProviderHealthStatus // Availability of this provider.
	Model  mo.Option[string]           // Configured model, if enabled.
	Error  mo.Option[string]           // Complete diagnostic, when a call failed.
}

// IndexStatus records derived index health and progress.
type IndexStatus struct {
	ChunksTotal          int               // Total passages in the index.
	EmbeddingsPending    int               // Passages missing active embeddings.
	Rebuilding           bool              // Whether rebuild is pending or running.
	RebuildDone          int               // Number of conversations rebuilt.
	RebuildTotal         int               // Number of conversations selected for rebuild.
	RebuildETASeconds    mo.Option[int64]  // Approximate remaining rebuild duration in seconds when stable.
	EmbeddingsETASeconds mo.Option[int64]  // Approximate remaining embedding duration in seconds when stable.
	StorageError         mo.Option[string] // Complete diagnostic for the most recent storage failure.
}

// ProjectStatus reports authoritative counts alongside derived coverage.
type ProjectStatus struct {
	Excluded           bool // Whether the project opted out of memory.
	IndexingQueued     bool // Whether an inclusion catch-up is still pending.
	ChunksCount        int  // Passages in the derived index for this project.
	ChatsCount         int  // Durable managed chats owned by the project.
	ArchivedChatsCount int  // Durable archived chats owned by the project.
}

// MatchRange identifies a half-open UTF-16 code-unit range in a returned snippet.
type MatchRange struct {
	Start int // Inclusive start of the match.
	End   int // Exclusive end of the match.
}
