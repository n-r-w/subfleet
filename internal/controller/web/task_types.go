package web

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Grouping chooses the order and keys of task groups.
type Grouping string

// Task list grouping modes.
const (
	GroupFeed     Grouping = "feed"
	GroupActivity Grouping = "activity"
	GroupProject  Grouping = "project"
)

// TasksQuery filters the entire navigation list before slicing it into pages.
type TasksQuery struct {
	Grouping                     Grouping
	Project, Search              mo.Option[string]
	HideExternal, ActiveWorkflow bool
	Limit, Offset                int
}

// TaskQuery addresses one task independently of navigation filters.
type TaskQuery struct {
	ID     string
	Before mo.Option[int64]
	Limit  int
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
	Key, Name string
	Path      mo.Option[string]
}

// TaskWorkflow describes known progress, not the state of the calling client.
type TaskWorkflow struct {
	RunID, WorkflowID, StageID, Status, CWD, PhysicalCWD string
	Revision                                             int64
	SessionID, Description, StageSummary, Reason         mo.Option[string]
}

// Task is the shared header for navigation and direct selection.
type Task struct {
	Waiting                                    bool
	ID, Title, Status, Origin                  string
	Kind                                       TaskKind
	Configuration, Initiator, CWD, PhysicalCWD mo.Option[string]
	Project                                    TaskProject
	ActiveCount                                int
	LatestActivityAt                           time.Time
	Workflow                                   mo.Option[TaskWorkflow]
}

// TaskCard associates a navigation item with its group before pagination.
type TaskCard struct {
	Task
	GroupKey string
}

// TaskGroup counts matches across all pages.
type TaskGroup struct {
	Key   string
	Count int
}

// TasksPage includes unfiltered choices even for an empty search result.
type TasksPage struct {
	HomePath        mo.Option[string]
	Tasks           []TaskCard
	Groups          []TaskGroup
	Projects        []TaskProject
	Total, Matching int
	HasMore         bool
}

// TaskOutcome supplies the two high-water marks compared against local read state.
type TaskOutcome struct {
	ID            string
	Cursor        int64
	FailureCursor mo.Option[int64]
}

// TaskActivity identifies one immutable fact and its originating session or workflow.
type TaskActivity struct {
	FileLinks    []TranscriptFileLink
	Action       mo.Option[delegation.Action]
	Seq          mo.Option[int64]
	Chat         mo.Option[chat.Item]
	Cursor       int64
	CreatedAt    time.Time
	Kind         execution.EventKind
	SessionID    mo.Option[string]
	PromptNumber mo.Option[int64]
	Outcome      mo.Option[execution.Outcome]
	StoppedBy    mo.Option[string]
	Workflow     mo.Option[workflow.Event]
}

// TaskSnapshot combines the current tree with a page from the same committed history.
type TaskSnapshot struct {
	Chat      mo.Option[chat.State]
	Task      Task
	Cursor    int64
	Sessions  []SessionSummary
	Workflows []TaskWorkflow
	Timeline  []TaskActivity
	HasMore   bool
}
