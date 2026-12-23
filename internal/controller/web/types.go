package web

import (
	"io"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// ProjectKind distinguishes Git repositories from plain directories.
type ProjectKind string

// Canonical project kinds.
const (
	ProjectKindGit ProjectKind = "git"
	ProjectKindDir ProjectKind = "dir"
)

// ProjectSummary aggregates session counts and latest activity for one canonical project.
type ProjectSummary struct {
	// Key is the canonical project grouping key.
	Key string
	// Name is the human-readable project label.
	Name string
	// Path is the representative host directory path.
	Path string
	// Kind indicates whether the project is a Git repository or plain directory.
	Kind ProjectKind
	// TotalCount is the total number of sessions in the project.
	TotalCount int64
	// ActiveCount is the number of currently active sessions.
	ActiveCount int64
	// ErrorCount is the number of sessions in error state.
	ErrorCount int64
	// FaultCount is the number of sessions with write faults.
	FaultCount int64
	// LatestActivityAt is the most recent activity timestamp across project sessions.
	LatestActivityAt time.Time
}

// ProjectSessionsQuery filters and paginates sessions within one selected project.
type ProjectSessionsQuery struct {
	// ProjectKey selects the canonical project to query.
	ProjectKey string
	// Status optionally filters sessions by execution status.
	Status mo.Option[execution.Status]
	// Role optionally filters sessions by configured agent role.
	Role mo.Option[string]
	// Query optionally filters sessions by a text search string.
	Query mo.Option[string]
	// Limit bounds the number of sessions returned per page.
	Limit int
	// Offset is the zero-based pagination offset.
	Offset int
}

// ProjectSessionsSummary holds unfiltered session status counts for one selected project.
type ProjectSessionsSummary struct {
	// Total is the unfiltered session count.
	Total int64
	// Active is the count of active sessions.
	Active int64
	// Errored is the count of errored sessions.
	Errored int64
	// Faulted is the count of sessions with write faults.
	Faulted int64
}

// SessionSummary holds one session row displayed in the selected project's session list.
type SessionSummary struct {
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
	// ContextOnly marks ancestor rows included only to preserve tree context.
	ContextOnly bool
}

// ProjectSessionsPage contains project metadata, unfiltered roles, and one paginated slice of root-orchestrator trees.
type ProjectSessionsPage struct {
	// Project is the summary for the selected project.
	Project ProjectSummary
	// Summary holds unfiltered status counts for the project.
	Summary ProjectSessionsSummary
	// AvailableRoles lists distinct agent roles present in the project.
	AvailableRoles []string
	// Sessions holds the paginated slice of session rows.
	Sessions []SessionSummary
	// TotalMatching is the number of sessions matching the filters.
	TotalMatching int64
	// TotalGroups is the number of root-orchestrator groups matching the filters.
	TotalGroups int64
	// HasMore reports whether additional pages exist.
	HasMore bool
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

// FileOrigin identifies the conversation that authorized a file and its nested links.
type FileOrigin struct {
	// Kind indicates whether ID refers to a task or a session.
	Kind FileOriginKind
	// ID is the task or session identifier that granted access.
	ID string
}

// FileOriginKind distinguishes task IDs from delegated session IDs.
type FileOriginKind string

// Return destinations of transcript file grants.
const (
	FileOriginTask    FileOriginKind = "task"
	FileOriginSession FileOriginKind = "session"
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
	// HomePath is the daemon host's home directory for path display.
	HomePath mo.Option[string]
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
	// PreviewLimitBytes is the byte truncation limit when preview text was capped.
	PreviewLimitBytes mo.Option[int64]
	// FileLinks holds nested file links resolved from Markdown previews.
	FileLinks []TranscriptFileLink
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
	// Cursor is the high-water timeline cursor at snapshot time.
	Cursor int64
	// History holds durable session activity entries.
	History []SessionActivity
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
}

// StreamEventKind identifies one SSE event type emitted on /api/v1/web/stream.
type StreamEventKind string

// Supported SSE event kinds.
const (
	StreamEventTaskChanged       StreamEventKind = "task_changed"
	StreamEventTaskReset         StreamEventKind = "task_reset"
	StreamEventTasksDeleted      StreamEventKind = "tasks_deleted"
	StreamEventTaskActivity      StreamEventKind = "task_activity"
	StreamEventFleetChanged      StreamEventKind = "fleet_changed"
	StreamEventSessionUpdated    StreamEventKind = "session_updated"
	StreamEventSessionMissing    StreamEventKind = "session_missing"
	StreamEventTranscriptPatches StreamEventKind = "transcript_patches"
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

// StreamEvent carries one discriminated SSE update returned by TranscriptStream.ReadNext.
type StreamEvent struct {
	// Activity carries the event payload for task_activity.
	Activity mo.Option[TaskActivity]
	// DeletedTaskIDs lists the roots removed in a tasks_deleted event.
	DeletedTaskIDs []string
	// Kind selects which payload field is populated.
	Kind StreamEventKind
	// FleetRev carries the revision number for fleet_changed.
	FleetRev int64
	// Session carries the updated header for session_updated.
	Session mo.Option[SessionDetail]
	// MissingSessionID identifies the absent session for session_missing.
	MissingSessionID string
	// TranscriptPatches carries the patch batch for transcript_patches.
	TranscriptPatches mo.Option[TranscriptPatchesEvent]
}
