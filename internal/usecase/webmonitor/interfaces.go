// Package webmonitor provides project-scoped monitoring queries and unified live SSE streams.
package webmonitor

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=webmonitor -build_constraint=!integration

// FaultOverride injects an in-memory live write fault into SQLite project and session queries.
type FaultOverride struct {
	SessionID string
	Expected  execution.Version
	Status    execution.Status
}

// ProjectRow aggregates durable session counts for one canonical root project.
type ProjectRow struct {
	ProjectGitDir    string
	ProjectDir       string
	TotalCount       int64
	ActiveCount      int64
	ErrorCount       int64
	FaultCount       int64
	LatestActivityAt time.Time
}

// ProjectSessionsQuery filters and paginates sessions belonging to one canonical project.
type ProjectSessionsQuery struct {
	ProjectGitDir string
	ProjectDir    string
	Status        mo.Option[execution.Status]
	Role          mo.Option[string]
	Query         mo.Option[string]
	Limit         int
	Offset        int
	Faults        []FaultOverride
}

// SessionRecord holds durable session metadata together with its resolved root project and hierarchy identity.
type SessionRecord struct {
	LegacyToolSeq      int64
	Waiting            bool
	View               delegation.View
	Owner              string
	RootOrchestratorID string
	ParentSessionID    mo.Option[string]
	Initiator          string
	Backend            string
	Driver             string
	CWD                string
	PhysicalCWD        string
	ProjectGitDir      string
	ProjectDir         string
	CreatedAt          time.Time
	UpdatedAt          time.Time
	LastActivityAt     time.Time
	TurnStartedAt      mo.Option[time.Time]
	LastTurnAt         mo.Option[time.Time]
	LatestActivityAt   time.Time
	HasWriteFault      bool
	ContextOnly        bool
	Launch             driver.SavedLaunch
}

// ProjectSessionsResult holds one consistent transaction snapshot of project counters, roles, and session trees.
type ProjectSessionsResult struct {
	Found          bool
	Project        ProjectRow
	AvailableRoles []string
	Sessions       []SessionRecord
	TotalMatching  int64
	TotalGroups    int64
	HasMore        bool
}

// WebEventQuery selects one bounded page of durable session history events.
type WebEventQuery struct {
	ID    string
	After int64
	Upper int64
	Limit int
}

// TaskRow contains navigation facts, not transcript bodies or launch credentials.
type TaskRow struct {
	Waiting                                                bool
	Chat                                                   mo.Option[chat.State]
	ID                                                     string
	Configuration, Title                                   mo.Option[string]
	Registered                                             bool
	CWD, PhysicalCWD, GitCommonDir, Initiator, Description string
	ActiveCount                                            int
	CreatedAt, LatestActivityAt                            time.Time
	Cursor                                                 int64
	Workflow                                               mo.Option[RunRow]
}

// RunRow identifies a saved standalone or delegated workflow and its current progress.
type RunRow struct {
	ID, WorkflowID, StageID, Status, Description, CWD, PhysicalCWD string
	StageSummary, SessionID, Reason                                mo.Option[string]
	Revision                                                       int64
}

// ActivityRow describes one observed task event at its committed position.
type ActivityRow struct {
	ManagedCWD   string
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

// TaskRead selects the latest or a preceding timeline page.
type TaskRead struct {
	ID     string
	Before mo.Option[int64]
	Limit  int
	Faults []FaultOverride
}

// TaskRecord is a single committed snapshot including the timeline boundary.
type TaskRecord struct {
	Task      TaskRow
	Sessions  []SessionRecord
	Workflows []RunRow
	Timeline  []ActivityRow
	HasMore   bool
}

// OutcomeRow keeps the latest failure noticeable even when another child finishes later.
type OutcomeRow struct {
	ID            string
	Cursor        int64
	FailureCursor mo.Option[int64]
}

// SessionPosition associates a transcript event with its task cursor and any committed settlement.
type SessionPosition struct {
	Cursor     int64
	Settlement mo.Option[execution.Outcome]
}

// SessionHistory pins the immutable event range and action updates to one task cursor.
type SessionHistory struct {
	Record    SessionRecord
	Cursor    int64
	Positions map[int64]SessionPosition
	Actions   []delegation.Action
}

// SessionQueryRepository queries canonical project summaries, paginated sessions, session detail, and history pages.
type SessionQueryRepository interface {
	ReadSessionHistory(context.Context, string) (SessionHistory, bool, error)
	ReadTaskActivity(context.Context, string, int64, int) ([]ActivityRow, bool, error)
	ListTaskRows(context.Context, []FaultOverride) ([]TaskRow, error)
	ListOutcomeRows(context.Context) ([]OutcomeRow, error)
	ReadTask(context.Context, TaskRead) (TaskRecord, bool, error)
	ListProjects(ctx context.Context, faults []FaultOverride) ([]ProjectRow, error)
	ListProjectSessions(ctx context.Context, query ProjectSessionsQuery) (ProjectSessionsResult, error)
	GetWebSession(ctx context.Context, sessionID string) (SessionRecord, bool, error)
	ReadWebEventPage(ctx context.Context, query WebEventQuery) ([]execution.HistoryEvent, error)
}

// SessionSource exposes live write faults and fleet/session notification subscriptions.
type SessionSource interface {
	ChatFaults() map[string]chat.State
	InspectLiveFaults() map[string]delegation.View
	SubscribeChanges() <-chan struct{}
	SubscribeHistory(id string) (<-chan struct{}, func())
}

// LaunchReader extracts saved model and thinking selections without performing I/O.
type LaunchReader func(driver.SavedLaunch) (driver.LaunchSelection, error)

// FileGrantIssuer returns an opaque grant or an empty string for denied paths.
type FileGrantIssuer interface {
	IssueGrant(origin web.FileOrigin, resolvedPath string) string
}
