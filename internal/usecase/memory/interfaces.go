// Package memory provides policy-aware session retrieval over durable history and a disposable index.
package memory

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=memory -build_constraint=!integration . IndexStore,HistorySource
//go:generate go tool mockgen -destination=worker_mock_test.go -package=memory -build_constraint=!integration . ChangeSource,Embedder,Reranker

// IndexStore manages a disposable index; durable history and eligibility are never sourced from it.
type IndexStore interface {
	StatusCounts(ctx context.Context, projectKey mo.Option[string], fingerprint string) (IndexCounts, error)
	UpsertConversationChunks(ctx context.Context, batch ConversationChunks) error
	DeleteByRoots(ctx context.Context, rootIDs []string) error
	DeleteByProject(ctx context.Context, projectKey string) error
	ListIndexedConversations(ctx context.Context) ([]IndexedConversation, error)
	// LoadBlockPassages returns ordered sibling passages for one representative ID per selected block.
	LoadBlockPassages(ctx context.Context, ids []int64) (map[int64][]string, error)
	SearchFTS(ctx context.Context, query FTSQuery) ([]LexicalMatch, error)
	// ScanLiteralCandidates visits possible folded matches by descending creation time then ID.
	// Returning false stops the scan. The visitor must not reenter the store.
	ScanLiteralCandidates(ctx context.Context, query LiteralQuery, visit func(Chunk) bool) error
	ScanVectors(ctx context.Context, filter ChunkFilter, fingerprint string, visit func(VectorChunk) error) error
	LoadConversationVectors(ctx context.Context, conversationKey, fingerprint string) ([]VectorChunk, error)
	// NextUnembeddedBatch returns up to limit unembedded prose chunks belonging to the newest pending managed root.
	NextUnembeddedBatch(ctx context.Context, fingerprint string, skipIDs []int64, limit int) ([]Chunk, error)
	LookupEmbeddingsByHash(ctx context.Context, fingerprint string, hashes []string) (map[string][]float32, error)
	SaveEmbeddings(ctx context.Context, fingerprint string, vectors []ChunkEmbedding) error
	ClearMismatchedEmbeddings(ctx context.Context, fingerprint string) error
	ActiveEmbeddingFingerprint(ctx context.Context) (string, error)
	SetActiveEmbeddingFingerprint(ctx context.Context, fingerprint string) error
	StorageError() error
	Recreate(ctx context.Context) error
}

// HistorySource resolves canonical ownership and reads recorded history in durable snapshots.
type HistorySource interface {
	ResolveEligibleConversations(ctx context.Context, filter HistoryFilter) (EligibleConversations, error)
	ListSessionsPage(ctx context.Context, query SessionsQuery) (SessionsPage, error)
	ReadManagedConversation(ctx context.Context, read ConversationRead) (ManagedConversation, error)
	// ReadSuggestionConversation reads settled prose and root activity after a settlement cursor.
	ReadSuggestionConversation(ctx context.Context, chatID string, after int64) (SuggestionConversation, error)
	ReadDelegatedConversation(ctx context.Context, read ConversationRead) (DelegatedConversation, error)
	ListDirtyCandidates(ctx context.Context, ids []string, fullScan bool) ([]Conversation, error)
	ResolveRootEligibility(ctx context.Context, rootID string) (mo.Option[RootEligibility], error)
	ResolveDirectChildren(ctx context.Context, parentID string) ([]Conversation, error)
	ResolveConversationIdentity(ctx context.Context, conversationKey string) (mo.Option[Conversation], error)
	ResolveProjectCounts(ctx context.Context, projectKey string) (ProjectMemoryCounts, error)
}

// ChangeSource coalesces durable commit notifications for the indexer.
type ChangeSource interface {
	MemoryWake() <-chan struct{}
	DrainDirtyMemory() (ids []string, fullScan bool)
}

// Embedder returns one validated, unit-normalized vector per input text, in input order.
type Embedder interface {
	Embed(ctx context.Context, req EmbedRequest) ([][]float32, error)
}

// EmbedRequest carries ready-to-send text and per-operation provider settings.
type EmbedRequest struct {
	Provider config.MemoryEmbeddingsConfig // Endpoint, credentials reference, model and applicable timeout.
	Texts    []string                      // Sanitized text, including any query or document prefix.
}

// Reranker returns validated finite relevance scores with unique in-range passage indices.
type Reranker interface {
	Rerank(ctx context.Context, req RerankRequest) ([]RerankScore, error)
}

// RerankRequest carries a sanitized query and the passages to score.
type RerankRequest struct {
	Provider config.MemoryRerankerConfig // Endpoint, credentials reference, model and timeout.
	Query    string                      // Sanitized query text.
	Passages []string                    // Sanitized candidates, identified by their input index.
}

// RerankScore associates a finite relevance score with an original candidate.
type RerankScore struct {
	Index int     // Zero-based passage index.
	Score float64 // Provider relevance score.
}

// Watermark records the event positions already processed for a conversation.
type Watermark struct {
	SourceCursor int64 // Durable activity cursor.
	EventSeq     int64 // Native delegated event sequence; zero for managed chats.
}

// Conversation identifies a managed root or one of its delegated conversations.
type Conversation struct {
	Key            string            // Global managed owner or delegated session ID.
	RootID         string            // Enclosing managed task ID.
	ParentID       mo.Option[string] // Immediate parent conversation, absent for roots.
	LocalSessionID mo.Option[string] // Owner-local child identifier, absent for roots.
	Role           mo.Option[string] // Delegated role, absent for roots.
	ProjectKey     string            // Canonical project of the managed root.
}

// IndexedConversation identifies an indexed conversation and the latest committed index watermark.
type IndexedConversation struct {
	Conversation Conversation // Immutable conversation identity, without mutable presentation metadata.
	Watermark    Watermark    // Latest successfully indexed source position.
	UpdatedAt    time.Time    // Last time the derived conversation changed.
}

// Chunk represents a sanitized verbatim passage attached to one visible history entry.
type Chunk struct {
	ID              int64            // Derived index row ID, zero before insertion.
	ConversationKey string           // Global ID of the passage's conversation.
	RootID          string           // Enclosing managed task ID.
	ProjectKey      string           // Canonical project of the managed root.
	Turn            int64            // Attempt ID or prompt number of the passage.
	Index           int              // Zero-based passage ordinal within the logical block.
	AnchorCursor    int64            // Durable activity cursor of the rendered timeline row.
	AnchorSlot      int              // Stable row slot at the cursor, including hidden source rows.
	Kind            memory.BlockKind // Logical block content category.
	CreatedAt       time.Time        // Time of the source row or block.
	Text            string           // Sanitized verbatim text.
	ContentHash     string           // Fingerprint of the text used to invalidate changed embeddings.
}

// mayHaveSiblingPassages recognizes continuations and first passages long enough to split.
func (c *Chunk) mayHaveSiblingPassages() bool {
	return c.Index > 0 || utf8.RuneCountInString(c.Text) >= passageMinBreak
}

// ChunkCursor identifies the last visited candidate in recency order.
type ChunkCursor struct {
	CreatedAt time.Time // Source timestamp at millisecond precision.
	ID        int64     // Tie breaker within the millisecond.
}

// LiteralQuery bounds candidate retrieval before exact verification.
type LiteralQuery struct {
	Conversations []Conversation         // Eligible conversation identities.
	Blocks        memory.BlockSet        // Selected content categories.
	Since         mo.Option[time.Time]   // Inclusive lower time bound.
	Until         mo.Option[time.Time]   // Inclusive upper time bound.
	Probe         string                 // Literal substring required by the caller.
	Before        mo.Option[ChunkCursor] // Exclusive continuation position.
}

// ConversationChunks replaces the derived chunks for the complete affected turn range.
type ConversationChunks struct {
	Conversation IndexedConversation // Identity and new watermark committed with the replacement.
	FirstTurn    int64               // First affected turn, inclusive.
	Chunks       []Chunk             // Complete replacement chunks from FirstTurn onward.
}

// ChunkEmbedding binds a normalized vector to the exact content read for embedding.
type ChunkEmbedding struct {
	ChunkID     int64     // ID of the embedded passage.
	ContentHash string    // Hash of the text sent to the provider, guarding against replaced passages.
	Vector      []float32 // L2-normalized vector.
}

// VectorChunk attaches an active-fingerprint vector to a passage.
type VectorChunk struct {
	Chunk  Chunk     // Passage used in ranking or turn sketching.
	Vector []float32 // L2-normalized vector of that passage.
}

// IndexCounts summarizes derived retrieval coverage.
type IndexCounts struct {
	Chunks            int // Indexed passages in the selected scope.
	EmbeddingsPending int // Indexed passages without an active embedding.
}

// ChunkFilter selects passages from already authorized durable conversations.
type ChunkFilter struct {
	ConversationKeys []string             // Eligible conversation keys; an empty set matches nothing.
	Blocks           memory.BlockSet      // Content categories selected by the request.
	Since            mo.Option[time.Time] // Inclusive lower bound on passage creation time.
	Until            mo.Option[time.Time] // Inclusive upper bound on passage creation time.
}

// FTSQuery requests lexical candidates with separate pre-truncation quotas for mixed selections.
type FTSQuery struct {
	Filter     ChunkFilter // Authoritative conversation and passage filters.
	Terms      []string    // Ordered query tokens before SQLite query escaping.
	ProseLimit int         // Primary prose quota for mixed selections, or total quota when unsplit.
	ToolLimit  int         // Auxiliary quota (thinking and tool traffic) for mixed selections; zero when unsplit.
}

// LexicalMatch is a lexical candidate, returned in relevance order.
type LexicalMatch struct {
	Chunk        Chunk // Matching passage.
	MatchedTerms int   // Number of distinct query terms matched.
}

// HistoryFilter constrains durable conversation resolution.
type HistoryFilter struct {
	IncludeWatermarks bool                // Request durable activity upper bounds in the eligibility snapshot.
	Scope             memory.Scope        // Effective scope for the caller.
	RootID            string              // Current managed task for ScopeCurrent.
	ProjectKey        string              // Root project for ScopeWorkspace.
	GroupFilter       projectgroup.Filter // Optional human-only project group restriction.
	ConversationKey   mo.Option[string]   // Optional exact conversation within the authorized scope.
	IncludeArchived   bool                // Include archived roots in addition to active roots.
	IncludeDelegated  bool                // Include delegated conversations under matching roots.
}

// RootEligibility is authoritative root metadata, resolved from the durable history store.
type RootEligibility struct {
	CheckoutPath   string            // Linked worktree root, or the stored origin for an unmatched chat.
	Branch         mo.Option[string] // Known branch of the linked worktree.
	WorktreeActive bool              // Whether the matched linked worktree is ready.
	RootID         string            // Managed task ID.
	ProjectKey     string            // Canonical project of the managed root.
	ProjectName    string            // Current project display name.
	Title          string            // Current root title.
	WorkStage      mo.Option[string] // Current work stage identifier.
	Archived       bool              // Whether the root is archived.
	MemoryExcluded bool              // Durable project memory policy.
	CreatedAt      time.Time         // Root creation time.
	UpdatedAt      time.Time         // Latest root activity time.
}

// EligibleConversations contains durable candidates in recency order for one scoped request.
type EligibleConversations struct {
	Watermarks              map[string]Watermark       // Durable bounds by conversation key, nil unless requested.
	Conversations           []Conversation             // Eligible conversations ordered by latest activity.
	Roots                   map[string]RootEligibility // Latest root metadata keyed by root ID.
	ExcludedProjectsOmitted bool                       // Whether exclusion removed otherwise matching candidates.
}

// ProjectMemoryCounts summarizes durable chat counts and exclusion status for one project.
type ProjectMemoryCounts struct {
	Excluded           bool // Durable memory_excluded flag for the project.
	ChatsCount         int  // Total managed chats (active and archived) owned by the project.
	ArchivedChatsCount int  // Archived managed chats owned by the project.
}

// SessionsQuery selects one bounded page of session summaries.
type SessionsQuery struct {
	Filter HistoryFilter        // Scope, exclusion and archive constraints.
	Since  mo.Option[time.Time] // Inclusive lower recency bound.
	Until  mo.Option[time.Time] // Inclusive upper recency bound.
	Offset int                  // Number of matching sessions to skip.
	Limit  int                  // Maximum sessions to return.
}

// SessionsPage returns session summaries without full transcript bodies.
type SessionsPage struct {
	Sessions []SessionSummary // Results in decreasing recency order.
	HasMore  bool             // Whether additional sessions match the query.
}

// SessionSummary separates the editable root title from the historical opening prompt.
type SessionSummary struct {
	Root          RootEligibility // Current authoritative root metadata.
	OpeningPrompt string          // Bounded excerpt from the first original user prompt.
	Turns         int             // Number of recorded root turns.
}

// ConversationRead selects the recorded turns needed for assembly from one pinned snapshot.
type ConversationRead struct {
	Key         string    // Global conversation ID.
	After       Watermark // Latest indexed source position, or zero to read from the beginning.
	SettledOnly bool      // Omit open attempts when building the index or serving agent retrieval.
}

// SuggestionConversation pairs the current chat state with incremental history in one durable snapshot.
type SuggestionConversation struct {
	Title         string                       // Current editable title.
	ProjectKey    string                       // Canonical project for prompt selection.
	LatestTurnID  int64                        // Latest attempt, including an open attempt.
	LatestOutcome mo.Option[execution.Outcome] // Settlement of the latest attempt, if any.
	Items         []ManagedItem                // Chronological visible items belonging to settled turns.
	Workflows     []ManagedItem                // Canonical root workflow events in cursor order.
	Children      []ManagedChildSettlement     // Independent child outcomes in cursor order.
}

// ManagedConversation carries chronological, text-only records for managed turn assembly.
type ManagedConversation struct {
	Conversation     Conversation             // Canonical history identity.
	Watermark        Watermark                // Latest source position covered by the read.
	Attempts         []ManagedAttempt         // Affected attempts in chronological order.
	ChildSettlements []ManagedChildSettlement // Independent direct child rows for local, non-indexed projections.
}

// ManagedChildSettlement locates a direct child outcome on its parent's timeline.
type ManagedChildSettlement struct {
	Cursor    int64           // Activity cursor of the settlement.
	CreatedAt time.Time       // Time of the terminal event.
	Result    ChildSettlement // Visible outcome, response, and diagnostic.
}

// ManagedAttempt groups the complete visible history evidence of one affected attempt.
type ManagedAttempt struct {
	ID            int64                        // Durable attempt ID used as the turn ordinal.
	Outcome       mo.Option[execution.Outcome] // Settlement outcome; absent for open attempts.
	Items         []ManagedItem                // Chronological user, native, and outcome records.
	Calls         []ManagedCall                // Verified delegation facts with their journal anchors.
	WorkflowCalls []ManagedWorkflowCall        // Verified workflow effects and failed workflow calls.
}

// ManagedWorkflowCall provides the journal evidence for matching native workflow echoes.
type ManagedWorkflowCall struct {
	ID           string                    // Durable call ID.
	Tool         string                    // Verified workflow operation.
	Admission    int64                     // Invocation cursor.
	EffectCursor mo.Option[int64]          // Visible workflow event cursor, absent when there was no event.
	Effect       mo.Option[workflow.Event] // Workflow event committed by the invocation.
	Committed    bool                      // Whether the journal records a committed effect.
	Diagnostic   string                    // Failure diagnostic when there is no committed effect.
}

// ManagedItem carries a text-only managed timeline update at its durable cursor.
type ManagedItem struct {
	Cursor    int64                        // Durable activity cursor of the update.
	Kind      execution.EventKind          // Recorded event kind, including user delivery and settlement.
	Item      chat.Item                    // Normalized update; image metadata is not loaded.
	HasImages bool                         // Attachment presence without image contents or identifiers.
	CreatedAt time.Time                    // Update or message creation time.
	Outcome   mo.Option[execution.Outcome] // Committed settlement when carried by this row.
	Workflow  mo.Option[workflow.Event]    // Committed workflow event anchored at this row, when present.
}

// ManagedCall pairs verified journal evidence with its durable timeline anchor.
type ManagedCall struct {
	Cursor int64             // Durable activity cursor of the verified call.
	Action delegation.Action // Verified operation, arguments, result and child targets.
}

// ChildPointKey identifies a terminal child event independently of its timeline cursor.
type ChildPointKey struct {
	SessionID string // Global child session ID.
	Seq       int64  // Native event sequence of the child settlement.
}

// ChildSettlement identifies the durable outcome represented by an independent child point.
type ChildSettlement struct {
	Prompt    int64             // Child prompt number that settled.
	Outcome   execution.Outcome // Committed execution outcome.
	StoppedBy mo.Option[string] // Known stop attribution.
	Response  mo.Option[string] // Durable response, including an explicit empty response.
	Error     mo.Option[string] // Original terminal diagnostic, when present.
}

// block projects the visible text at the settlement's own timeline position.
func (s ChildSettlement) block(cursor int64, slot int, stamp time.Time) historyBlock {
	text := joinText(string(s.Outcome), s.Response.OrEmpty(), s.Error.OrEmpty())
	return makeBlock(memory.BlockOutcome, text, cursor, slot, stamp)
}

// DelegatedConversation carries native replay evidence and independent points for one child.
type DelegatedConversation struct {
	Conversation Conversation                         // Canonical history identity and immediate parent.
	Watermark    Watermark                            // Latest source position covered by the read.
	Events       []execution.HistoryEvent             // Affected native events in sequence order.
	Positions    map[int64]transcript.SessionPosition // Positions and outcomes by native event sequence.
	Actions      []delegation.Action                  // Verified actions used for correlation and point hydration.
	Settlements  map[ChildPointKey]ChildSettlement    // Terminal child facts by exact child event.
	Points       []transcript.SessionPoint            // Independent verified call and child settlement anchors.
}
