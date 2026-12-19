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
	Key              string
	Name             string
	Path             string
	Kind             ProjectKind
	TotalCount       int64
	ActiveCount      int64
	ErrorCount       int64
	FaultCount       int64
	LatestActivityAt time.Time
}

// ProjectSessionsQuery filters and paginates sessions within one selected project.
type ProjectSessionsQuery struct {
	ProjectKey string
	Status     mo.Option[execution.Status]
	Role       mo.Option[string]
	Query      mo.Option[string]
	Limit      int
	Offset     int
}

// ProjectSessionsSummary holds unfiltered session status counts for one selected project.
type ProjectSessionsSummary struct {
	Total   int64
	Active  int64
	Errored int64
	Faulted int64
}

// SessionSummary holds one session row displayed in the selected project's session list.
type SessionSummary struct {
	Waiting            bool
	ID                 string
	LocalID            string
	OrchestratorID     string
	RootOrchestratorID string
	ParentSessionID    mo.Option[string]
	Agent              string
	Initiator          string
	CWD                string
	PhysicalCWD        string
	Status             execution.Status
	Outcome            mo.Option[execution.Outcome]
	StoppedBy          mo.Option[string]
	Description        string
	HasWriteFault      bool
	WriteFault         mo.Option[execution.FailureError]
	Failure            mo.Option[execution.FailureError]
	CreatedAt          time.Time
	UpdatedAt          time.Time
	LastTurnAt         mo.Option[time.Time]
	LastActivityAt     mo.Option[time.Time]
	LatestActivityAt   time.Time
	ContextOnly        bool
}

// ProjectSessionsPage contains project metadata, unfiltered roles, and one paginated slice of root-orchestrator trees.
type ProjectSessionsPage struct {
	Project        ProjectSummary
	Summary        ProjectSessionsSummary
	AvailableRoles []string
	Sessions       []SessionSummary
	TotalMatching  int64
	TotalGroups    int64
	HasMore        bool
}

// SessionDetail holds full metadata for a selected session.
type SessionDetail struct {
	Summary       SessionSummary
	Backend       string
	Driver        string
	Model         mo.Option[string]
	Thinking      mo.Option[string]
	LastEventSeq  int64
	HasRuntime    bool
	Response      mo.Option[string]
	TurnStartedAt mo.Option[time.Time]
}

// TranscriptFileLink associates a transcript or Markdown preview target with its grant.
type TranscriptFileLink struct {
	RawTarget string
	Token     string
	LineStart mo.Option[int]
	LineEnd   mo.Option[int]
}

// FileOrigin identifies the conversation that authorized a file and its nested links.
type FileOrigin struct {
	Kind FileOriginKind
	ID   string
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
	HomePath          mo.Option[string]
	Token             string
	Origin            FileOrigin
	Name              string
	Path              string
	Size              int64
	MediaType         string
	PreviewKind       FilePreviewKind
	Language          mo.Option[string]
	Text              mo.Option[string]
	PreviewLimitBytes mo.Option[int64]
	FileLinks         []TranscriptFileLink
}

// OpenedFile transfers ownership of Content to the streaming handler.
type OpenedFile struct {
	Name       string
	Path       string
	Size       int64
	MediaType  string
	InlineKind FileInlineKind
	Content    io.ReadSeekCloser
}

// FileGrantError adds host context only for failures of a valid grant.
type FileGrantError struct {
	Path   string
	Origin FileOrigin
	Err    error
}

func (e *FileGrantError) Error() string { return e.Err.Error() }
func (e *FileGrantError) Unwrap() error { return e.Err }

// TranscriptToolArgument holds one formatted tool argument key-value pair.
type TranscriptToolArgument struct {
	FileLinks []TranscriptFileLink
	Key       string
	Value     string
}

// TranscriptSubagentListItem holds one role entry returned by subagent_list or init.
type TranscriptSubagentListItem struct {
	Name        string
	Description string
}

// TranscriptSubagentWorkflowItem holds one workflow entry returned by init.
type TranscriptSubagentWorkflowItem struct {
	ID          string
	Description string
}

// TranscriptSubagentWaitResult holds one settled session entry returned by subagent_wait.
type TranscriptSubagentWaitResult struct {
	ID       string
	Outcome  string
	Response mo.Option[string]
}

// TranscriptSubagentStatusSession holds one session entry returned by subagent_status.
type TranscriptSubagentStatusSession struct {
	ID          string
	Subagent    string
	Description string
	Status      string
	Outcome     string
}

// TranscriptSubagentCall holds structured arguments and parsed results for one subagent_* or init call.
type TranscriptSubagentCall struct {
	Op                 string
	State              string
	TargetRole         string
	TargetSessionID    string
	SessionIDs         []string
	CWD                string
	Description        string
	Prompt             string
	Message            string
	Mode               string
	TimeoutSeconds     mo.Option[float64]
	RawResult          string
	ErrorText          string
	ListParsed         bool
	StartedID          string
	WaitParsed         bool
	WaitTimeout        bool
	StatusParsed       bool
	StopOutcome        string
	WaitResults        []TranscriptSubagentWaitResult
	Sessions           []TranscriptSubagentStatusSession
	InitSubagents      []TranscriptSubagentListItem
	ListItems          []TranscriptSubagentListItem
	AvailableWorkflows []TranscriptSubagentWorkflowItem
}

// TranscriptEntry holds one projected semantic transcript entry for the Web API.
type TranscriptEntry struct {
	FileLinks  []TranscriptFileLink
	Index      int
	Kind       string
	Hidden     bool
	TurnNumber int64
	CreatedAt  time.Time
	Settlement string
	EventKind  string
	Outcome    string
	ToolName   string
	ToolState  string
	Text       string
	Detail     string
	Result     string
	ToolArgs   []TranscriptToolArgument
	Workflow   mo.Option[workflow.Event]
	Subagent   mo.Option[TranscriptSubagentCall]
	Status     string
}

// SessionActivity refers to an entry, an observed settlement or a verified action.
// EntryIndex addresses Entries, while Seq identifies the durable session event.
type SessionActivity struct {
	Cursor, Seq, PromptNumber int64
	CreatedAt                 time.Time
	Kind                      execution.EventKind
	EntryIndex                mo.Option[int]
	Action                    mo.Option[delegation.Action]
	Outcome                   mo.Option[execution.Outcome]
	StoppedBy                 mo.Option[string]
}

// SessionDetailView holds a session detail header together with its bounded transcript snapshot.
type SessionDetailView struct {
	HomePath      mo.Option[string]
	Cursor        int64
	History       []SessionActivity
	ProjectKey    string
	Session       SessionDetail
	LastEventSeq  int64
	Entries       []TranscriptEntry
	SubagentRoles map[string]string
}

// StreamRequest specifies optional watched session and starting event cursor for an SSE connection.
type StreamRequest struct {
	TaskID    mo.Option[string]
	SessionID mo.Option[string]
	AfterSeq  int64
}

// StreamEventKind identifies one SSE event type emitted on /api/v1/web/stream.
type StreamEventKind string

// Supported SSE event kinds.
const (
	StreamEventTaskChanged       StreamEventKind = "task_changed"
	StreamEventTaskReset         StreamEventKind = "task_reset"
	StreamEventTaskActivity      StreamEventKind = "task_activity"
	StreamEventFleetChanged      StreamEventKind = "fleet_changed"
	StreamEventSessionUpdated    StreamEventKind = "session_updated"
	StreamEventSessionMissing    StreamEventKind = "session_missing"
	StreamEventTranscriptPatches StreamEventKind = "transcript_patches"
)

// TranscriptPatch represents one append or in-place update inside a transcript_patches frame.
type TranscriptPatch struct {
	Op    string
	Entry TranscriptEntry
}

// TranscriptPatchesEvent carries all atomic patches produced by one committed HistoryEvent.
type TranscriptPatchesEvent struct {
	Seq           int64
	Patches       []TranscriptPatch
	SubagentRoles map[string]string
}

// StreamEvent carries one discriminated SSE update returned by TranscriptStream.ReadNext.
type StreamEvent struct {
	Activity          mo.Option[TaskActivity]
	Kind              StreamEventKind
	FleetRev          int64
	Session           mo.Option[SessionDetail]
	MissingSessionID  string
	TranscriptPatches mo.Option[TranscriptPatchesEvent]
}
