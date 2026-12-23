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
	SessionID string            // Session identifier affected by the live write fault.
	Expected  execution.Version // Persisted version required for the fault overlay to apply.
	Status    execution.Status  // Effective session status substituted when the version matches.
}

// ProjectRow aggregates durable session counts for one canonical root project.
type ProjectRow struct {
	ProjectGitDir    string    // Canonical Git common directory when scoped to a repository.
	ProjectDir       string    // Canonical directory path when not inside a Git repository.
	TotalCount       int64     // Total number of sessions belonging to the project.
	ActiveCount      int64     // Number of currently active sessions in the project.
	ErrorCount       int64     // Number of sessions currently in an error state.
	FaultCount       int64     // Number of sessions carrying a write fault.
	LatestActivityAt time.Time // Timestamp of the newest activity across the project.
}

// ProjectSessionsQuery filters and paginates sessions belonging to one canonical project.
type ProjectSessionsQuery struct {
	ProjectGitDir string                      // Canonical Git common directory filter.
	ProjectDir    string                      // Canonical working directory filter for non-Git projects.
	Status        mo.Option[execution.Status] // Optional session status filter.
	Role          mo.Option[string]           // Optional subagent role filter.
	Query         mo.Option[string]           // Optional free-text search query.
	Limit         int                         // Maximum number of sessions to return.
	Offset        int                         // Pagination offset within matching sessions.
	Faults        []FaultOverride             // Live write-fault overrides applied during querying.
}

// SessionRecord holds durable session metadata together with its resolved root project and hierarchy identity.
type SessionRecord struct {
	TranscriptCursor   int64                // Highest cursor influencing the projected transcript.
	Waiting            bool                 // Reports whether the session is waiting on external input or tools.
	View               delegation.View      // Durable execution and delegation view snapshot.
	Owner              string               // Direct owning orchestrator identifier.
	RootOrchestratorID string               // Root orchestrator identifier at the top of the tree.
	ParentSessionID    mo.Option[string]    // Parent session identifier for nested delegations.
	Initiator          string               // Identity that initiated the session.
	Backend            string               // Configured backend identifier.
	Driver             string               // Driver kind string managing the session runtime.
	CWD                string               // Requested working directory path.
	PhysicalCWD        string               // Resolved canonical working directory path.
	ProjectGitDir      string               // Canonical Git common directory for project grouping.
	ProjectDir         string               // Canonical non-Git directory for project grouping.
	CreatedAt          time.Time            // Session creation timestamp.
	UpdatedAt          time.Time            // Timestamp of the latest session update.
	LastActivityAt     time.Time            // Timestamp of the latest recorded session activity.
	TurnStartedAt      mo.Option[time.Time] // Start timestamp of the active turn, if running.
	LastTurnAt         mo.Option[time.Time] // Timestamp of the most recent turn.
	LatestActivityAt   time.Time            // Combined latest activity timestamp across session and turns.
	HasWriteFault      bool                 // Reports whether a durable write fault is recorded.
	ContextOnly        bool                 // Reports whether the session is retained only as tree context.
	Launch             driver.SavedLaunch   // Persisted launch payload used to inspect model and thinking.
}

// ProjectSessionsResult holds one consistent transaction snapshot of project counters, roles, and session trees.
type ProjectSessionsResult struct {
	Found          bool            // Reports whether the requested project existed in the snapshot.
	Project        ProjectRow      // Aggregated project summary counters.
	AvailableRoles []string        // Distinct subagent roles present in the project.
	Sessions       []SessionRecord // Paginated session records matching the query.
	TotalMatching  int64           // Total number of sessions matching the filter.
	TotalGroups    int64           // Total number of root session groups matching the filter.
	HasMore        bool            // Reports whether additional sessions exist past this page.
}

// WebEventQuery selects one bounded page of durable session history events.
type WebEventQuery struct {
	ID    string // Target session identifier.
	After int64  // Exclusive lower sequence bound.
	Upper int64  // Inclusive upper sequence bound.
	Limit int    // Maximum number of events to return.
}

// TaskRow contains navigation facts, not transcript bodies or launch credentials.
type TaskRow struct {
	ArchivedAt                                             mo.Option[time.Time]  // Archive timestamp, if archived.
	Waiting                                                bool                  // Active wait flag on the task.
	Chat                                                   mo.Option[chat.State] // Optional managed chat state.
	ID                                                     string                // Unique task identifier.
	Configuration, Title                                   mo.Option[string]     // Managed config name and title.
	Registered                                             bool                  // Whether task is registered.
	CWD, PhysicalCWD, GitCommonDir, Initiator, Description string                // Scope paths, initiator, summary.
	ActiveCount                                            int                   // Active child session count.
	CreatedAt, LatestActivityAt                            time.Time             // Creation and latest activity times.
	Cursor                                                 int64                 // Latest committed task cursor.
	Workflow                                               mo.Option[RunRow]     // Current workflow run, if any.
}

// RunRow identifies a saved standalone or delegated workflow and its current progress.
type RunRow struct {
	ID, WorkflowID, StageID, Status, Description, CWD, PhysicalCWD string            // Run identity, state, scope.
	StageSummary, SessionID, Reason                                mo.Option[string] // Stage summary, session, reason.
	Revision                                                       int64             // Latest workflow revision.
}

// ActivityRow describes one observed task event at its committed position.
type ActivityRow struct {
	ChildSettlement mo.Option[ChildSettlement]   // Terminal facts for a direct child.
	ManagedCWD      string                       // Canonical working directory of the managed task.
	AttemptID       int64                        // Managed attempt associated with native or journal activity.
	Action          mo.Option[delegation.Action] // Optional delegation action recorded at this position.
	Seq             mo.Option[int64]             // Optional underlying session history sequence number.
	Chat            mo.Option[chat.Item]         // Optional managed chat item payload.
	Cursor          int64                        // Monotonic task timeline cursor for this event.
	CreatedAt       time.Time                    // Activity time, or start of a paired tool call.
	CompletedAt     mo.Option[time.Time]         // Result time when the tool call start is known.
	Kind            execution.EventKind          // Execution event kind for the activity.
	SessionID       mo.Option[string]            // Associated session identifier, when present.
	PromptNumber    mo.Option[int64]             // Prompt turn number associated with the event.
	Outcome         mo.Option[execution.Outcome] // Settlement outcome, when the event closes a turn.
	StoppedBy       mo.Option[string]            // Identity that stopped the turn, when stopped.
	Workflow        mo.Option[workflow.Event]    // Workflow lifecycle event payload, when present.
}

// AttemptNativeTool holds native observations for correlation across page boundaries.
type AttemptNativeTool struct {
	Cursor int64               // Stable position of the tool observation.
	Kind   execution.EventKind // Call or result phase.
	Item   chat.Item           // Original tool facts, enriched from the paired call when needed.
}

// AttemptCall holds journal facts without interpreting native counterparts.
type AttemptCall struct {
	ID, Tool   string                    // Journal identity and tool name.
	Admission  int64                     // Activity cursor at which the call was admitted.
	Effect     mo.Option[workflow.Event] // Workflow event associated with a committed effect, when available.
	Committed  bool                      // Reports whether a tool_effect was recorded.
	Diagnostic string                    // Failed result diagnostic when there is no effect.
}

// AttemptEvidence holds the observations used to project visibility within one managed attempt.
type AttemptEvidence struct {
	Native      []AttemptNativeTool // Native observations in chronological order.
	Calls       []AttemptCall       // Workflow journal calls in chronological order.
	Delegations []delegation.Action // Verified delegation calls in chronological order.
}

// ActivityPage groups a bounded page with evidence for its attempts.
type ActivityPage struct {
	Rows     []ActivityRow             // Bounded page in chronological order.
	Attempts map[int64]AttemptEvidence // Evidence keyed by attempt ID within the task.
	More     bool                      // Whether another page exists in the same direction.
}

// TaskRead selects task metadata independently of the timeline window.
type TaskRead struct {
	ID     string          // Target task identifier.
	Faults []FaultOverride // Live write-fault overrides applied during reading.
}

// TaskRecord holds task metadata at the read snapshot's high-water cursor.
type TaskRecord struct {
	Task      TaskRow         // Task navigation metadata row.
	Sessions  []SessionRecord // Sessions associated with the task.
	Workflows []RunRow        // Workflow runs associated with the task.
}

// OutcomeRow keeps the latest failure noticeable even when another child finishes later.
type OutcomeRow struct {
	ID            string           // Task identifier.
	Cursor        int64            // Latest committed cursor for the task.
	FailureCursor mo.Option[int64] // Cursor of the latest failure event, if any.
}

// SessionPosition associates a transcript event with its task cursor and any committed settlement.
type SessionPosition struct {
	Cursor     int64                        // Task timeline cursor corresponding to the session event.
	Settlement mo.Option[execution.Outcome] // Turn settlement outcome committed at this position.
}

// WaitTargetKey identifies the exact child attempt whose result a wait returned.
type WaitTargetKey struct {
	SessionID string // Global child session ID.
	Attempt   int64  // Attempt that owns the returned turn result.
}

// SessionHistory pins the immutable event range and action updates to one task cursor.
type SessionHistory struct {
	Record        SessionRecord             // Durable session metadata snapshot.
	Cursor        int64                     // Task cursor pinning this history snapshot.
	Positions     map[int64]SessionPosition // Mapping from session event sequence to task position.
	Actions       []delegation.Action       // Delegation actions merged into the session timeline.
	WaitResponses map[WaitTargetKey]string  // Historical answers; presence distinguishes empty from missing.
}

// ScanDirection determines which end of a bounded window is read first.
type ScanDirection uint8

// Directions used by bounded cursor scans.
const (
	Backward ScanDirection = iota
	Forward
)

// CursorSpan is an inclusive range of task activity cursors.
type CursorSpan struct {
	First int64 // Smallest cursor, inclusive.
	Last  int64 // Largest cursor, inclusive.
}

// TaskBatch selects raw task activity on one side of an exclusive cursor.
type TaskBatch struct {
	ID        string                    // Target task.
	Boundary  int64                     // Exclusive read edge.
	Limit     int                       // Maximum raw rows to decode.
	Direction ScanDirection             // Scan direction, not journal phase mode.
	Evidence  map[int64]AttemptEvidence // Cache scoped to the current snapshot.
}

// PromptSpan identifies the event and activity bounds needed to replay one prompt.
type PromptSpan struct {
	Prompt int64      // Prompt number, including zero for non-turn events.
	First  int64      // First event sequence, inclusive.
	Last   int64      // Last event sequence, inclusive.
	Cursor CursorSpan // First and last activity cursors.
}

// ChildSettlement contains durable terminal facts for a direct child.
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

// SessionPoint identifies a verified invocation or immediate child settlement without its body.
type SessionPoint struct {
	Cursor    int64               // Position in the session timeline.
	ID        string              // Call ID or child session ID.
	Seq       int64               // Child event sequence; zero for a call.
	CreatedAt time.Time           // Time the invocation or child event was recorded.
	Kind      execution.EventKind // Journal invocation or terminal execution event.
}

// SessionWindow contains only the metadata needed to locate and replay a bounded session window.
type SessionWindow struct {
	Record     SessionRecord     // Durable session metadata.
	Cursor     int64             // High-water mark of the enclosing task.
	ActiveTurn mo.Option[int64]  // Starting prompt of an active run.
	Roles      map[string]string // Unambiguous caller-local child roles.
	Prompts    []PromptSpan      // Native event bounds by prompt.
	Points     []SessionPoint    // Independent verified invocations and settlements.
}

// SessionReadSnapshot exposes reads pinned to the same committed view for one REST page.
type SessionReadSnapshot interface {
	ReadTask(context.Context, TaskRead) (TaskRecord, bool, error)
	ReadTaskBatch(context.Context, TaskBatch) (ActivityPage, error)
	TaskItemSpan(ctx context.Context, task string, attempt int64, item string, tool bool) (CursorSpan, error)
	ReadSessionWindow(context.Context, string) (SessionWindow, bool, error)
	ReadWebEventPage(context.Context, WebEventQuery) ([]execution.HistoryEvent, error)
	ReadPositions(ctx context.Context, id string, after, upper int64) (map[int64]SessionPosition, error)
	ReadCorrelationActions(ctx context.Context, id string, prompts []int64) ([]delegation.Action, error)
	ReadSessionActions(ctx context.Context, ids []string) ([]delegation.Action, map[WaitTargetKey]string, error)
	ReadChildSettlement(ctx context.Context, id string, seq int64) (ChildSettlement, error)
}

// SessionQueryRepository queries canonical project summaries, paginated sessions, session detail, and history pages.
type SessionQueryRepository interface {
	ReadSessionHistory(context.Context, string) (SessionHistory, bool, error)
	ReadTaskActivity(context.Context, string, int64, int) (ActivityPage, bool, error)
	ListTaskRows(context.Context, []FaultOverride) ([]TaskRow, error)
	ListOutcomeRows(context.Context) ([]OutcomeRow, error)
	WithReadSnapshot(context.Context, func(SessionReadSnapshot) error) error
	ListProjects(ctx context.Context, faults []FaultOverride) ([]ProjectRow, error)
	ListProjectSessions(ctx context.Context, query ProjectSessionsQuery) (ProjectSessionsResult, error)
	ReadWebEventPage(ctx context.Context, query WebEventQuery) ([]execution.HistoryEvent, error)
}

// SessionSource exposes live write faults and fleet/session notification subscriptions.
type SessionSource interface {
	ChatFaults() map[string]chat.State
	InspectLiveFaults() map[string]delegation.View
	SubscribeChanges() <-chan struct{}
	SubscribeDeletedTasks() (<-chan struct{}, func() []string, func())
	SubscribeHistory(id string) (<-chan struct{}, func())
}

// LaunchReader extracts saved model and thinking selections without performing I/O.
type LaunchReader func(driver.SavedLaunch) (driver.LaunchSelection, error)

// FileGrantIssuer returns an opaque grant or an empty string for denied paths.
type FileGrantIssuer interface {
	IssueGrant(origin web.FileOrigin, resolvedPath string) string
}
