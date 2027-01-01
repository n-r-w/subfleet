package web

import (
	"io"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// SessionSummary holds metadata shared by task and session views.
type SessionSummary struct {
	// MemoryEligible reports whether the managed root project allows session memory.
	MemoryEligible bool
	// TranscriptCursor is the highest committed cursor affecting the transcript.
	TranscriptCursor int64
	// Waiting reports whether the session is awaiting input or settlement.
	Waiting bool
	// ID is the global durable session identifier.
	ID string
	// LocalID is the caller-scoped session identifier.
	LocalID string
	// OrchestratorID is the immediate owning orchestrator identifier.
	OrchestratorID string
	// RootOrchestratorID is the root orchestrator of the delegation tree.
	RootOrchestratorID string
	// ParentSessionID is the delegating parent session ID when delegated.
	ParentSessionID mo.Option[string]
	// Agent names the configured subagent role.
	Agent string
	// Initiator identifies who launched the session.
	Initiator string
	// CWD is the requested working directory path.
	CWD string
	// PhysicalCWD is the resolved canonical working directory path.
	PhysicalCWD string
	// Status is the current execution state.
	Status execution.Status
	// Outcome records the settled turn outcome when present.
	Outcome mo.Option[execution.Outcome]
	// StoppedBy identifies who stopped the session when stopped.
	StoppedBy mo.Option[string]
	// Description is the task summary supplied at start.
	Description string
	// HasWriteFault reports whether a storage write fault occurred on this session.
	HasWriteFault bool
	// WriteFault carries the live write fault detail when present.
	WriteFault mo.Option[execution.FailureError]
	// Failure carries the execution failure detail when present.
	Failure mo.Option[execution.FailureError]
	// ContextUsage carries the latest reported context window footprint when available.
	ContextUsage mo.Option[execution.ContextUsage]
	// SessionUsage carries cumulative backend-reported token usage and cost when available.
	SessionUsage mo.Option[execution.SessionUsage]
	// CreatedAt is when the session was created.
	CreatedAt time.Time
	// UpdatedAt is when the session record was last updated.
	UpdatedAt time.Time
	// LastTurnAt is when the last turn completed or started.
	LastTurnAt mo.Option[time.Time]
	// LastActivityAt is the last observed activity timestamp if any.
	LastActivityAt mo.Option[time.Time]
	// LatestActivityAt is the effective timestamp used for sorting.
	LatestActivityAt time.Time
}

// SessionDetail holds full metadata for a selected session.
type SessionDetail struct {
	// Summary carries the shared session summary fields.
	Summary SessionSummary
	// Backend is the configured backend name.
	Backend string
	// Driver is the runtime driver name.
	Driver string
	// Model is the active or configured model name when known.
	Model mo.Option[string]
	// Thinking is the configured thinking/reasoning setting when known.
	Thinking mo.Option[string]
	// LastEventSeq is the highest durable event sequence number observed.
	LastEventSeq int64
	// HasRuntime reports whether a live runtime process is attached.
	HasRuntime bool
	// Response carries the latest completed response text when available.
	Response mo.Option[string]
	// TurnStartedAt is when the current or most recent turn started.
	TurnStartedAt mo.Option[time.Time]
}

// TranscriptFileLink associates a transcript or Markdown preview target with its grant.
type TranscriptFileLink struct {
	// RawTarget is the original path or link text from the transcript.
	RawTarget string
	// Token is the opaque grant token used to fetch the file.
	Token string
	// LineStart is the optional starting line number anchor.
	LineStart mo.Option[int]
	// LineEnd is the optional ending line number anchor.
	LineEnd mo.Option[int]
}

// FileOrigin identifies the owner that authorized a file and its nested links.
type FileOrigin struct {
	// Kind indicates whether ID refers to a task or a session.
	Kind FileOriginKind
	// ID is the task ID, session ID, or registered project key that owns the grant.
	ID string
}

// FileOriginKind distinguishes the owners of browser and transcript grants.
type FileOriginKind string

// Supported file-grant owner kinds.
const (
	FileOriginTask    FileOriginKind = "task"
	FileOriginSession FileOriginKind = "session"
	FileOriginProject FileOriginKind = "project"
)

// FilePreviewKind identifies the presentation offered by inspection.
type FilePreviewKind string

// Supported preview formats and metadata-only fallbacks.
const (
	PreviewMarkdown  FilePreviewKind = "markdown"
	PreviewHTML      FilePreviewKind = "html"
	PreviewText      FilePreviewKind = "text"
	PreviewImage     FilePreviewKind = "image"
	PreviewPDF       FilePreviewKind = "pdf"
	PreviewOversized FilePreviewKind = "oversized"
	PreviewBinary    FilePreviewKind = "binary"
)

// FileInlineKind restricts the raw types permitted for inline rendering.
type FileInlineKind int

// Only these image and PDF categories may be shown inline.
const (
	FileInlineNone FileInlineKind = iota
	FileInlineRasterImage
	FileInlineSVG
	FileInlinePDF
)

// FileInspectView contains metadata and optionally the bounded text preview.
type FileInspectView struct {
	// ReadOnly marks grants that cannot be used to save the document.
	ReadOnly bool
	// HomePath is the daemon host's home directory for path display.
	HomePath mo.Option[string]
	// HostUser is the daemon's OS username when known.
	HostUser mo.Option[string]
	// Token is the opaque file grant token.
	Token string
	// Origin identifies the conversation authorizing this file.
	Origin FileOrigin
	// Name is the file base name.
	Name string
	// Path is the absolute host path.
	Path string
	// Size is the file size in bytes.
	Size int64
	// MediaType is the detected MIME type.
	MediaType string
	// PreviewKind selects how the UI renders the preview.
	PreviewKind FilePreviewKind
	// Language is the optional syntax-highlighting hint for text and raw HTML previews.
	Language mo.Option[string]
	// Text carries the bounded source for text, Markdown, and HTML files.
	Text mo.Option[string]
	// ContentHash identifies the exact inline source snapshot when text is present.
	ContentHash mo.Option[string]
	// PreviewLimitBytes is the byte truncation limit when preview text was capped.
	PreviewLimitBytes mo.Option[int64]
	// FileLinks holds nested file links resolved from Markdown previews.
	FileLinks []TranscriptFileLink
}

// FileBlameStatusView describes eligibility and, when available, the current HEAD.
type FileBlameStatusView struct {
	Status  string            // Semantic availability status.
	HeadOID mo.Option[string] // Full commit OID when blame is available.
}

// FileBlameView attributes the rows of one bounded file snapshot.
type FileBlameView struct {
	ContentHash string                // SHA-256 of the source bytes.
	LineCount   int                   // Number of verified source rows.
	Commits     []FileBlameCommitView // Deduplicated commit metadata.
	Blocks      []FileBlameBlockView  // Contiguous line attributions in source order.
}

// FileBlameCommitView describes a commit referenced by an attribution block.
type FileBlameCommitView struct {
	OID          string            // Full Git object ID.
	ShortOID     string            // Display abbreviation.
	Author       string            // Author name.
	AuthoredAt   time.Time         // Authored instant.
	Subject      string            // Commit subject.
	PreviousPath mo.Option[string] // Admitted historical path, if different and unambiguous.
}

// FileBlameBlockView describes an inclusive, one-based range of equal attribution.
type FileBlameBlockView struct {
	StartLine int               // First row in the range.
	EndLine   int               // Last row in the range.
	CommitOID mo.Option[string] // Attributing commit; absent for uncommitted lines.
}

// HTMLPreviewMediaType is the media type shared by HTML inspection and preview responses.
const HTMLPreviewMediaType = "text/html; charset=utf-8"

// HTMLPreview contains a validated document ready for sandboxed rendering.
type HTMLPreview struct {
	// Name is the file base name used for Content-Disposition.
	Name string
	// Content is the complete, bounded UTF-8 source.
	Content []byte
}

// OpenedFile transfers ownership of Content to the streaming handler.
type OpenedFile struct {
	// Name is the file base name used for Content-Disposition.
	Name string
	// Path is the absolute host path.
	Path string
	// Size is the file size in bytes.
	Size int64
	// MediaType is the detected MIME type.
	MediaType string
	// InlineKind determines whether the file may be served inline.
	InlineKind FileInlineKind
	// Content is the seekable file stream owned and closed by the caller.
	Content io.ReadSeekCloser
}

// FileGrantError adds host context only for failures of a valid grant.
type FileGrantError struct {
	// Path is the resolved host path of the granted file.
	Path string
	// Origin identifies the conversation that authorized the grant.
	Origin FileOrigin
	// Err is the underlying filesystem failure.
	Err error
}

// Error returns the underlying filesystem error message.
func (e *FileGrantError) Error() string { return e.Err.Error() }

// Unwrap returns the underlying filesystem error.
func (e *FileGrantError) Unwrap() error { return e.Err }

// FileConflictError reports that the file on disk no longer matches the caller's expected SHA-256 hash.
type FileConflictError struct {
	// CurrentHash is the lowercase hex SHA-256 currently observed on disk.
	CurrentHash string
	// Message describes the conflict for the operator.
	Message string
}

// Error returns the conflict diagnostic.
func (e *FileConflictError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return ErrFileConflict.Error()
}

// Unwrap exposes ErrFileConflict for sentinel classification.
func (e *FileConflictError) Unwrap() error { return ErrFileConflict }

// SaveFileCommand carries a conditional atomic save request for an active file grant.
type SaveFileCommand struct {
	// Token identifies the active file grant to save through.
	Token string
	// Content holds the exact UTF-8 text to write atomically.
	Content string
	// ExpectedHash is the lowercase hex SHA-256 expected on disk before replacing the file.
	ExpectedHash string
}

// TranscriptToolArgument holds one formatted tool argument key-value pair.
type TranscriptToolArgument struct {
	// FileLinks holds file references parsed from the argument value.
	FileLinks []TranscriptFileLink
	// Key is the argument name.
	Key string
	// Value is the formatted argument value.
	Value string
}

// TranscriptSubagentListItem holds one role entry returned by subagent_list or init.
type TranscriptSubagentListItem struct {
	// Name is the subagent role identifier.
	Name string
	// Description summarizes the role.
	Description string
}

// TranscriptSubagentWorkflowItem holds one workflow entry returned by init.
type TranscriptSubagentWorkflowItem struct {
	// ID is the workflow definition identifier.
	ID string
	// Description summarizes the workflow.
	Description string
}

// TranscriptSubagentWaitResult holds one settled session entry returned by subagent_wait.
type TranscriptSubagentWaitResult struct {
	// ID is the caller-scoped session identifier.
	ID string
	// Outcome is the settled outcome label.
	Outcome string
	// StoppedBy identifies who stopped the target when present.
	StoppedBy mo.Option[string]
	// Response carries the subagent reply when completed.
	Response mo.Option[string]
}

// TranscriptSubagentStatusSession holds one session entry returned by subagent_status.
type TranscriptSubagentStatusSession struct {
	// ID is the caller-scoped session identifier.
	ID string
	// Subagent names the configured role.
	Subagent string
	// Description is the task summary supplied at start.
	Description string
	// Status is the session execution status string.
	Status string
	// Outcome is the settled outcome string when present.
	Outcome string
}

// TranscriptSubagentCall holds structured arguments and parsed results for one subagent_* or init call.
type TranscriptSubagentCall struct {
	// Op is the MCP operation name (init or subagent_*).
	Op string
	// State is the projected call lifecycle state.
	State string
	// TargetRole is the subagent role requested by subagent_start.
	TargetRole string
	// TargetSessionID is the session targeted by send, status, or stop.
	TargetSessionID string
	// SessionIDs lists session IDs passed to subagent_wait.
	SessionIDs []string
	// CWD is the requested working directory.
	CWD string
	// Description is the task summary passed to subagent_start.
	Description string
	// Prompt is the initial prompt passed to subagent_start.
	Prompt string
	// Message is the follow-up message passed to subagent_send.
	Message string
	// TimeoutSeconds is the optional wait timeout.
	TimeoutSeconds mo.Option[float64]
	// RawResult is the unparsed tool result payload.
	RawResult string
	// ErrorText carries the tool error message when failed.
	ErrorText string
	// ListParsed reports whether subagent_list results were parsed.
	ListParsed bool
	// StartedID is the session ID returned by subagent_start.
	StartedID string
	// WaitParsed reports whether subagent_wait results were parsed.
	WaitParsed bool
	// WaitTimeout reports whether subagent_wait timed out.
	WaitTimeout bool
	// StatusParsed reports whether subagent_status results were parsed.
	StatusParsed bool
	// StopOutcome is the outcome returned by subagent_stop.
	StopOutcome string
	// WaitResults holds parsed entries from subagent_wait.
	WaitResults []TranscriptSubagentWaitResult
	// WaitInactiveSessionIDs lists caller-local IDs with no running task or unread result.
	WaitInactiveSessionIDs []string
	// Sessions holds parsed entries from subagent_status.
	Sessions []TranscriptSubagentStatusSession
	// InitSubagents holds roles returned by init.
	InitSubagents []TranscriptSubagentListItem
	// ListItems holds roles returned by subagent_list.
	ListItems []TranscriptSubagentListItem
	// AvailableWorkflows holds workflows returned by init.
	AvailableWorkflows []TranscriptSubagentWorkflowItem
}

// SessionEntryDetail holds the complete payload of one delegated tool entry.
type SessionEntryDetail struct {
	// ToolState is the current lifecycle state of the tool.
	ToolState string
	// CompletedAt records the terminal observation time when known.
	CompletedAt mo.Option[time.Time]
	// Subject identifies the invocation's subject.
	Subject string
	// ToolPreview is the bounded label used for history summaries.
	ToolPreview string
	// ToolArgs contains formatted arguments and their nested file grants.
	ToolArgs []TranscriptToolArgument
	// Result is the canonical tool output.
	Result string
	// Detail carries distinct pending text or diagnostics, not a copy of Result or Subject.
	Detail string
	// ToolBackground reports whether the invocation moved to the background.
	ToolBackground bool
	// NestedTools records child observations under the parent tool ID.
	NestedTools execution.NestedTools
}

// TranscriptEntry holds one projected semantic transcript entry for the Web API.
type TranscriptEntry struct {
	// FileLinks holds file references extracted from this entry.
	FileLinks []TranscriptFileLink
	// Index is the zero-based position in the session transcript.
	Index int
	// Kind classifies the entry type.
	Kind string
	// Hidden marks entries suppressed from the default transcript view.
	Hidden bool
	// TurnNumber is the one-based turn index containing this entry.
	TurnNumber int64
	// CreatedAt is when the entry was recorded.
	CreatedAt time.Time
	// CompletedAt is the result time when the tool call start is known.
	CompletedAt mo.Option[time.Time]
	// Settlement describes how a tool call or turn settled.
	Settlement string
	// EventKind is the underlying durable event kind when present.
	EventKind string
	// Outcome carries the settled outcome label when present.
	Outcome string
	// ToolName is the invoked tool name for tool entries.
	ToolName string
	// ToolServer holds the canonical MCP server when known.
	ToolServer string
	// ToolState is the current lifecycle state for tool entries.
	ToolState string
	// ToolBackground marks an invocation that moved to the background.
	ToolBackground bool
	// NestedTools records child observations under the parent tool ID.
	NestedTools execution.NestedTools
	// ToolPreview is the bounded collapsed label for a tool.
	ToolPreview string
	// ToolPayloadDeferred marks a tool whose logical payload requires another read.
	ToolPayloadDeferred bool
	// Text is the primary display text.
	Text string
	// Detail carries secondary detail text.
	Detail string
	// Subject carries the original tool subject when distinct from its arguments.
	Subject string
	// Result carries formatted tool result text.
	Result string
	// ToolArgs holds structured arguments for tool entries.
	ToolArgs []TranscriptToolArgument
	// Workflow carries workflow event metadata when applicable.
	Workflow mo.Option[workflow.Event]
	// WorkflowCall holds a structured workflow read invocation.
	WorkflowCall mo.Option[WorkflowCall]
	// Subagent carries structured delegation call data when applicable.
	Subagent mo.Option[TranscriptSubagentCall]
	// Status is the entry display status.
	Status string
}

// SessionAction carries a verified action and any historical answers for its targets.
type SessionAction struct {
	Action          delegation.Action // Journaled invocation and target outcomes.
	TargetResponses map[int]string    // Historical answers keyed by index in Action.Targets.
}

// ChildSettlement carries one terminal execution event from an immediate child.
type ChildSettlement struct {
	SessionID    string            // Global child session identifier.
	Agent        string            // Child's role.
	Description  string            // Child's task description.
	PromptNumber int64             // Prompt that settled in the child session.
	Outcome      execution.Outcome // Terminal execution outcome.
	StoppedBy    mo.Option[string] // Stop attribution when known.
	Response     mo.Option[string] // Final response, including explicit empty output.
	Error        mo.Option[string] // Complete original diagnostic, when present.
}

// SessionActivity refers to an entry, an observed settlement or a verified action.
type SessionActivity struct {
	// Cursor is the global timeline cursor.
	Cursor int64
	// Seq is the durable session event sequence number.
	Seq int64
	// PromptNumber is the turn number containing this activity.
	PromptNumber int64
	// CreatedAt is when the activity occurred.
	CreatedAt time.Time
	// Kind classifies the execution event type.
	Kind execution.EventKind
	// Slot distinguishes rows from the same cursor.
	Slot int
	// Entry carries the projected semantic entry at its original cursor.
	Entry mo.Option[TranscriptEntry]
	// ChildSettlement carries the terminal event of a direct child, not this session.
	ChildSettlement mo.Option[ChildSettlement]
	// Action carries delegation action metadata when applicable.
	Action mo.Option[SessionAction]
	// Outcome carries the settled execution outcome when present.
	Outcome mo.Option[execution.Outcome]
	// StoppedBy identifies who stopped the work when stopped.
	StoppedBy mo.Option[string]
}

// SessionDetailView holds a session detail header together with its bounded transcript snapshot.
type SessionDetailView struct {
	// HomePath is the daemon host's home directory for path shortening.
	HomePath mo.Option[string]
	// HostUser is the daemon's OS username when known.
	HostUser mo.Option[string]
	// Cursor is the high-water timeline cursor at snapshot time.
	Cursor int64
	// History holds durable session activity entries.
	History []SessionActivity
	// Position locates the history among eligible source cursors.
	Position HistoryPosition
	// ProjectKey is the canonical project key containing the session.
	ProjectKey string
	// Session holds the full session metadata header.
	Session SessionDetail
	// LastEventSeq is the highest durable event sequence number included.
	LastEventSeq int64
	// HasBefore reports whether older visible items exist.
	HasBefore bool
	// HasAfter reports whether newer visible items exist.
	HasAfter bool
	// ActiveTurn is the starting prompt of the active unsettled run.
	ActiveTurn mo.Option[int64]
	// SubagentRoles maps local session IDs to their configured role names.
	SubagentRoles map[string]string
}

// StreamRequest specifies optional watched session and starting event cursor for an SSE connection.
type StreamRequest struct {
	// TaskID selects a task root stream when set.
	TaskID mo.Option[string]
	// SessionID selects a session transcript stream when set.
	SessionID mo.Option[string]
	// AfterSeq resumes events strictly after this sequence or cursor.
	AfterSeq int64
	// TaskDigest is the metadata proof from the selected task's snapshot.
	TaskDigest mo.Option[string]
	// FleetCut identifies the accepted fleet snapshot.
	FleetCut mo.Option[string]
	// OutcomesCut identifies the accepted outcomes snapshot.
	OutcomesCut mo.Option[string]
	// Monitor opts into live workspace events.
	Monitor bool
	// MonitorOnly suppresses fleet, workspace revision and transcript events.
	MonitorOnly bool
}

// StreamEventKind identifies one SSE event type emitted on /api/v1/web/stream.
type StreamEventKind string

// Supported SSE event kinds.
const (
	StreamEventTaskChanged  StreamEventKind = "task_changed"
	StreamEventTaskReset    StreamEventKind = "task_reset"
	StreamEventTasksDeleted StreamEventKind = "tasks_deleted"
	StreamEventTaskActivity StreamEventKind = "task_activity"
	StreamEventFleetChanged StreamEventKind = "fleet_changed"
	// StreamEventOutcomesChanged invalidates unread attention without changing fleet metadata.
	StreamEventOutcomesChanged  StreamEventKind = "outcomes_changed"
	StreamEventStreamSynced     StreamEventKind = "stream_synced"
	StreamEventWorkspaceChanged StreamEventKind = "workspace_changed"
	// StreamEventQuotaChanged announces a change to cached subscription quota.
	StreamEventQuotaChanged      StreamEventKind = "quota_changed"
	StreamEventSessionUpdated    StreamEventKind = "session_updated"
	StreamEventSessionMissing    StreamEventKind = "session_missing"
	StreamEventTranscriptPatches StreamEventKind = "transcript_patches"
	StreamEventMonitorReady      StreamEventKind = "monitor_ready"
	StreamEventMonitorUpdate     StreamEventKind = "monitor_update"
	StreamEventMonitorRemoved    StreamEventKind = "monitor_removed"
)

// TranscriptPatch represents one append or in-place update inside a transcript_patches frame.
type TranscriptPatch struct {
	// Op selects the patch operation (append or replace).
	Op string
	// Entry is the transcript entry payload to apply.
	Entry TranscriptEntry
}

// TranscriptPatchesEvent carries transcript updates at a durable session sequence.
type TranscriptPatchesEvent struct {
	// Seq is the durable event sequence number for this patch batch.
	Seq int64
	// Patches lists the ordered entry mutations.
	Patches []TranscriptPatch
	// Actions contains verified delegation actions to insert or replace by call ID.
	Actions []SessionAction
	// SubagentRoles maps newly observed local session IDs to role names.
	SubagentRoles map[string]string
}

// StreamSync confirms the daemon identity and optionally the selected task metadata.
type StreamSync struct {
	// BootID identifies the daemon serving this connection.
	BootID string
	// TaskSynced reports whether the supplied digest matched, if a task was selected.
	TaskSynced mo.Option[bool]
}

// StreamEvent carries one discriminated SSE update returned by TranscriptStream.ReadNext.
type StreamEvent struct {
	// Activity carries the event payload for task_activity.
	Activity mo.Option[TaskActivity]
	// DeletedTaskIDs lists the roots removed in a tasks_deleted event.
	DeletedTaskIDs []string
	// Kind selects which payload field is populated.
	Kind StreamEventKind
	// Sync carries the opening continuity result for stream_synced.
	Sync mo.Option[StreamSync]
	// WorkspaceRev carries the independent revision for workspace_changed.
	WorkspaceRev mo.Option[int64]
	// QuotaRev carries the independent revision for quota_changed.
	QuotaRev mo.Option[int64]
	// Session carries the updated header for session_updated.
	Session mo.Option[SessionDetail]
	// MissingSessionID identifies the absent session for session_missing.
	MissingSessionID string
	// TranscriptPatches carries the patch batch for transcript_patches.
	TranscriptPatches mo.Option[TranscriptPatchesEvent]
	// Monitor carries an independent, cursor-free workspace event.
	Monitor mo.Option[MonitorEvent]
}
