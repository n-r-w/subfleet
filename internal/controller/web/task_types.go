package web

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// ProjectSort chooses the order of project sections in task navigation.
type ProjectSort string

// Project sort modes for task navigation.
const (
	ProjectSortLatestChat ProjectSort = "latest_chat"
	ProjectSortName       ProjectSort = "name"
)

// TaskSort chooses the order of active tasks inside each project.
type TaskSort string

// Active task order modes.
const (
	TaskSortCreated TaskSort = "created"
	TaskSortStage   TaskSort = "stage"
)

// TaskSearchMode selects which project and chat fields active text search inspects.
type TaskSearchMode string

// Sidebar text search modes.
const (
	TaskSearchAll      TaskSearchMode = "all"
	TaskSearchProjects TaskSearchMode = "projects"
	TaskSearchChats    TaskSearchMode = "chats"
)

// StageFilter selects tasks matching any of the listed IDs or an absent stage.
type StageFilter struct {
	// StageIDs lists eligible assigned stages.
	StageIDs []string
	// IncludeUnstaged also admits tasks with no assignment.
	IncludeUnstaged bool
}

// Active reports whether a stage restriction was requested.
func (f StageFilter) Active() bool { return len(f.StageIDs) > 0 || f.IncludeUnstaged }

// TasksQuery filters the entire navigation list before slicing it into pages.
type TasksQuery struct {
	// Archived selects archived instead of active tasks.
	Archived bool
	// ProjectSort selects the order of the project sections.
	ProjectSort ProjectSort
	// TaskSort selects the within-project order for active tasks.
	TaskSort TaskSort
	// ParkedLast places parked tasks after the other active tasks under creation sorting.
	ParkedLast bool
	// StageFilter limits results by work-stage assignment.
	StageFilter StageFilter
	// Project optionally filters tasks by canonical project key.
	Project mo.Option[string]
	// GroupFilter restricts tasks and projects by assigned project groups and ungrouped status.
	GroupFilter projectgroup.Filter
	// Search optionally filters tasks by a text query.
	Search mo.Option[string]
	// SearchMode selects which project and chat fields active text search inspects.
	SearchMode TaskSearchMode
	// Limit bounds the number of task cards returned per page.
	Limit int
	// Offset is the zero-based pagination offset.
	Offset int
}

// TaskQuery addresses one task independently of navigation filters.
type TaskQuery struct {
	// ID is the task root identifier.
	ID string
	// Page selects a chronological window independently of task metadata.
	Page TimelinePage
}

// TaskKind distinguishes a managed registration from observed work.
type TaskKind string

// Task ownership modes.
const (
	TaskExternal TaskKind = "external"
	TaskManaged  TaskKind = "managed"
)

// TaskProject is a grouping hint, not a file grant.
type TaskProject struct {
	// MemoryExcluded is the durable project memory policy.
	MemoryExcluded bool
	// Key is the canonical project grouping key.
	Key string
	// Name is the display label for the project.
	Name string
	// Path is the representative host path when known.
	Path mo.Option[string]
	// IsGit reports whether the project has Git metadata.
	IsGit bool
	// Registered reports whether the project has a registry record.
	Registered bool
}

// TaskWorktree describes the checkout associated with a task's original directory.
type TaskWorktree struct {
	ID             mo.Option[string]              // Durable or observed registration identifier.
	Path           string                         // Checkout root, or original path if the root cannot be observed.
	Branch         mo.Option[string]              // Live or last known branch.
	IsLinked       bool                           // Whether this is a linked checkout.
	Ownership      mo.Option[workspace.Ownership] // Registration ownership, when associated.
	ChatCount      int                            // Number of task roots associated with this checkout.
	Removed        bool                           // Whether the directory or checkout is gone.
	BranchExists   bool                           // Whether the local recovery branch still exists.
	BranchOccupied bool                           // Whether the branch is checked out elsewhere.
}

// TaskWorkflow describes known progress, not the state of the calling client.
type TaskWorkflow struct {
	// RunID is the workflow run identifier.
	RunID string
	// WorkflowID is the workflow definition identifier.
	WorkflowID string
	// StageID is the current or final stage identifier.
	StageID string
	// Status is the workflow run lifecycle status.
	Status string
	// CWD is the working directory recorded for the run.
	CWD string
	// PhysicalCWD is the resolved canonical path for the run.
	PhysicalCWD string
	// Revision is the run's optimistic concurrency revision.
	Revision int64
	// SessionID identifies the delegated session owning the run when applicable.
	SessionID mo.Option[string]
	// Description is the optional task summary supplied at activation.
	Description mo.Option[string]
	// StageSummary briefly describes the current stage when authored.
	StageSummary mo.Option[string]
	// Reason records why the run ended when closed.
	Reason mo.Option[string]
}

// Task is the shared header for navigation and direct selection.
type Task struct {
	// ArchivedAt is set only when the task is archived.
	ArchivedAt mo.Option[time.Time]
	// Waiting reports whether the active chat is waiting for background results.
	Waiting bool
	// Background is the current automatic background snapshot, if known.
	Background mo.Option[chat.BackgroundProgress]
	// ID is the task root identifier.
	ID string
	// Title is the display title of the task.
	Title string
	// Status is the aggregated task status string.
	Status string
	// Outcome holds the recorded managed chat outcome, independently of lifecycle status.
	Outcome mo.Option[execution.Outcome]
	// Origin describes how the task was created or discovered.
	Origin string
	// Kind distinguishes managed tasks from external tasks.
	Kind TaskKind
	// Configuration is the agent configuration name for managed tasks.
	Configuration mo.Option[string]
	// Initiator is the originating orchestrator/agent label when known.
	Initiator mo.Option[string]
	// CWD is the task working directory when known.
	CWD mo.Option[string]
	// PhysicalCWD is the resolved canonical working directory when known.
	PhysicalCWD mo.Option[string]
	// Project is the grouping metadata for navigation.
	Project TaskProject
	// Worktree records the associated checkout when the task has a known directory.
	Worktree mo.Option[TaskWorktree]
	// WorkStage is the operator-assigned catalog stage, if any.
	WorkStage mo.Option[workstage.Stage]
	// ActiveCount is the number of currently active sessions in the task.
	ActiveCount int
	// CreatedAt is when the chat or standalone workflow run was created.
	CreatedAt time.Time
	// LatestActivityAt is the timestamp of the most recent recorded activity.
	LatestActivityAt time.Time
	// Workflow holds the active or latest workflow summary when present.
	Workflow mo.Option[TaskWorkflow]
}

// TaskGroup summarizes matching tasks in one project.
type TaskGroup struct {
	// Key is the canonical project key.
	Key string
	// Count is the total number of matching tasks in this group.
	Count int
	// WaitingCount counts matches in Waiting across all pages.
	WaitingCount int
	// OnHoldCount counts matches in On hold across all pages.
	OnHoldCount int
	// RemainingTaskIDs lists later matches when this page opens a split non-archived group.
	RemainingTaskIDs []string
}

// ActiveAgentWorktree identifies the linked worktree of an active task.
type ActiveAgentWorktree struct {
	// Branch is the live or last known branch name, absent for detached HEAD.
	Branch mo.Option[string]
	// Removed reports whether the linked worktree directory or checkout is gone.
	Removed bool
}

// ActiveAgentWorkflow identifies the active workflow stage of an active task.
type ActiveAgentWorkflow struct {
	// WorkflowID is the workflow definition identifier.
	WorkflowID string
	// StageID is the current stage identifier.
	StageID string
}

// ActiveAgent summarizes one non-archived task with active chat or subagent work.
type ActiveAgent struct {
	// ID is the task root identifier.
	ID string
	// Kind distinguishes managed chats from observed external sessions.
	Kind TaskKind
	// Title is the display title of the task.
	Title string
	// Configuration is the agent configuration name when managed.
	Configuration mo.Option[string]
	// ProjectKey is the canonical project grouping key.
	ProjectKey string
	// ProjectName is the display label of the task's project.
	ProjectName string
	// Worktree holds linked checkout metadata when the task runs in a linked worktree.
	Worktree mo.Option[ActiveAgentWorktree]
	// Workflow holds the active workflow summary when the task has an active workflow run.
	Workflow mo.Option[ActiveAgentWorkflow]
	// RunningChat reports whether the managed root chat currently has active work.
	RunningChat bool
	// ActiveSubagents is the number of active child sessions under this task.
	ActiveSubagents int
}

// FleetActivity summarizes daemon-wide active agent work independently of list filters and pagination.
type FleetActivity struct {
	// RunningChats counts running managed root chats across the daemon.
	RunningChats int
	// ActiveSubagents counts active subagents across the daemon.
	ActiveSubagents int
	// Items lists each active non-archived task in deterministic creation order.
	Items []ActiveAgent
}

// TasksPage includes unfiltered choices even for an empty search result.
type TasksPage struct {
	// FleetCut identifies the live state before reading this page.
	FleetCut string
	// ArchivedCount is independent of page and query filters.
	ArchivedCount int32
	// ArchiveMatches counts archived task matches for an active-list search.
	ArchiveMatches mo.Option[int32]
	// ArchiveScopeFingerprint hashes archived task IDs in the active group scope before search and pagination.
	ArchiveScopeFingerprint mo.Option[string]
	// HomePath is the daemon host's home directory for path shortening.
	HomePath mo.Option[string]
	// HostUser is the daemon's OS username when known.
	HostUser mo.Option[string]
	// Activity summarizes daemon-wide active agent work independently of query filters.
	Activity FleetActivity
	// Tasks holds the task headers in this page.
	Tasks []Task
	// Groups holds per-group match counts across all pages.
	Groups []TaskGroup
	// Projects lists the unfiltered choices in the same project order as Groups.
	Projects []TaskProject
	// Total is the unfiltered task count.
	Total int
	// Matching is the count of tasks matching the query filters.
	Matching int
	// HasMore reports whether additional pages exist.
	HasMore bool
}

// TaskOutcomes pairs freshness and attention marks with their continuity cut.
type TaskOutcomes struct {
	// Outcomes holds the visible marks.
	Outcomes []TaskOutcome
	// OutcomesCut identifies the live state before reading the marks.
	OutcomesCut string
}

// TaskOutcome separates checkout freshness from unread attention.
type TaskOutcome struct {
	// ID is the task root identifier.
	ID string
	// ProjectKey is the canonical project key owning the task root.
	ProjectKey string
	// GroupIDs lists sorted project group IDs assigned to the task's project.
	GroupIDs []string
	// Cursor is the latest subtree settlement or workflow exit; zero if none.
	Cursor int64
	// AttentionCursor is the latest event requiring operator attention; zero if none.
	AttentionCursor int64
	// FailureCursor is the latest failure requiring operator attention, if any.
	FailureCursor mo.Option[int64]
	// AlertCursor is the latest terminal alert for tab and sound notifications, if any.
	AlertCursor mo.Option[int64]
}

// TaskActivity identifies one immutable fact and its originating session or workflow.
type TaskActivity struct {
	Outgoing       mo.Option[Outgoing]       // Committed prompt placement metadata.
	OutgoingChange mo.Option[OutgoingChange] // Live-only exception or safe return reference.
	// AttentionEligible marks live non-blank text owned by a non-archived managed root.
	AttentionEligible bool
	// ChildSettlement carries a direct child's terminal execution facts.
	ChildSettlement mo.Option[ChildSettlement]
	// ToolArgLinks groups granted paths by the original managed tool argument key.
	ToolArgLinks map[string][]TranscriptFileLink
	// FileLinks holds transcript file references extracted from this item.
	FileLinks []TranscriptFileLink
	// Action carries delegation action metadata when applicable.
	Action mo.Option[delegation.Action]
	// Seq is the durable session event sequence number when session-scoped.
	Seq mo.Option[int64]
	// Chat holds the managed chat entry payload when applicable.
	Chat mo.Option[chat.Item]
	// Cursor is the global monotonic timeline cursor.
	Cursor int64
	// EndCursor is the last source cursor of a folded multi-fact item.
	EndCursor mo.Option[int64]
	// ToolPreview is the bounded collapsed label for a tool.
	ToolPreview string
	// ToolPayloadDeferred marks a tool whose logical payload requires another read.
	ToolPayloadDeferred bool
	// ToolAnchorCursor identifies the invocation of an isolated keyed tool observation.
	ToolAnchorCursor mo.Option[int64]
	// CreatedAt is when the activity occurred, or when a paired tool call started.
	CreatedAt time.Time
	// CompletedAt is the result time when the tool call start is known.
	CompletedAt mo.Option[time.Time]
	// Kind classifies the event type.
	Kind execution.EventKind
	// SessionID identifies the originating session when session-scoped.
	SessionID mo.Option[string]
	// PromptNumber identifies the turn number when prompt-scoped.
	PromptNumber mo.Option[int64]
	// Outcome carries the settled execution outcome when settled.
	Outcome mo.Option[execution.Outcome]
	// StoppedBy identifies who stopped the work when stopped.
	StoppedBy mo.Option[string]
	// Workflow carries workflow event details when workflow-scoped.
	Workflow mo.Option[workflow.Event]
	// WorkflowCall holds a structured workflow read invocation.
	WorkflowCall mo.Option[WorkflowCall]
	// Subagent holds a structured Subfleet setup or subagent invocation.
	Subagent mo.Option[TranscriptSubagentCall]
	// Hidden marks a redundant native observation or journal diagnostic.
	Hidden bool
	// Update marks a visibility correction for an already emitted cursor, not a new stream position.
	Update bool
}

// TaskActivityDetail holds the complete payload of one logical managed tool.
type TaskActivityDetail struct {
	// ResolvedCursor is the canonical tool anchor.
	ResolvedCursor int64
	// Kind classifies the current observation.
	Kind execution.EventKind
	// CompletedAt records the terminal observation time when known.
	CompletedAt mo.Option[time.Time]
	// ToolSubject identifies the invocation's subject.
	ToolSubject string
	// ToolPreview is the bounded label used for history summaries.
	ToolPreview string
	// ToolArgs contains the input; nil is absent and an empty map is explicit.
	ToolArgs map[string]any
	// ToolArgLinks groups file grants by original argument key.
	ToolArgLinks map[string][]TranscriptFileLink
	// Text is the display output.
	Text string
	// Error is the original tool diagnostic.
	Error string
	// ToolFailed reports a terminal failure.
	ToolFailed bool
	// ToolBackground reports whether the invocation moved to the background.
	ToolBackground bool
	// NestedTools records child observations under the parent tool ID.
	NestedTools execution.NestedTools
}

// TaskSnapshot combines the current tree with a page from the same committed history.
type TaskSnapshot struct {
	PendingOrigins    map[int64]PendingOrigin // Immutable coordinates of queued submissions.
	Steering          SteeringPage            // Bounded pending corrections in the same cut.
	ReturnedAttemptID mo.Option[int64]        // Positive safe-return witness at the detached anchor.
	// MetadataDigest identifies the task metadata independently of timeline position.
	MetadataDigest string
	// ResolvedAnchorCursor maps an interior requested cursor to its folded item's anchor.
	ResolvedAnchorCursor mo.Option[int64]
	// Chat carries the managed chat state when the task is managed.
	Chat mo.Option[chat.State]
	// CanRefreshModels reports whether the task's current chat state and assistant support model refresh.
	CanRefreshModels bool
	// StartupStatus carries ephemeral startup progress while the managed chat is starting.
	StartupStatus mo.Option[string]
	// Task holds the shared task header metadata.
	Task Task
	// Cursor is the high-water activity cursor at snapshot time.
	Cursor int64
	// Sessions lists the task's participating sessions.
	Sessions []SessionSummary
	// Workflows lists workflow runs associated with the task.
	Workflows []TaskWorkflow
	// Timeline holds the requested page of task activity entries.
	Timeline []TaskActivity
	// Position locates the timeline among eligible source cursors.
	Position HistoryPosition
	// HasBefore reports whether older visible items exist.
	HasBefore bool
	// HasAfter reports whether newer visible items exist.
	HasAfter bool
}
