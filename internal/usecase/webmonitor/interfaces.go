// Package webmonitor provides project-scoped monitoring queries and unified live SSE streams.
package webmonitor

import (
	"context"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=webmonitor -build_constraint=!integration

// FaultOverride injects an in-memory live write fault into SQLite task and session queries.
type FaultOverride struct {
	SessionID string            // Session identifier affected by the live write fault.
	Expected  execution.Version // Persisted version required for the fault overlay to apply.
	Status    execution.Status  // Effective session status substituted when the version matches.
}

// SessionRecord holds durable session metadata together with its resolved root project and hierarchy identity.
type SessionRecord struct {
	MemoryEligible     bool                 // Whether the managed root project allows session memory.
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
	Launch             driver.SavedLaunch   // Persisted launch payload used to inspect model and thinking.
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
	// WorktreeID is the checkout binding selected by the operator.
	WorktreeID                                             mo.Option[string]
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
	// Workflow is the current root or standalone workflow run, if any.
	Workflow mo.Option[RunRow]

	// WorkStage is the catalog entry assigned to the root, if any.
	WorkStage mo.Option[workstage.Stage]
}

// RunRow identifies a saved standalone or delegated workflow and its current progress.
type RunRow struct {
	ID, WorkflowID, StageID, Status, Description, CWD, PhysicalCWD string            // Run identity, state, scope.
	StageSummary, SessionID, Reason                                mo.Option[string] // Stage summary, session, reason.
	Revision                                                       int64             // Latest workflow revision.
}

// ActivityRow describes one observed task event at its committed position.
type ActivityRow struct {
	Outgoing          OutgoingFact                  // Original placement metadata, if applicable.
	OutgoingChange    mo.Option[OutgoingChangeFact] // Live-only return or exception.
	ActiveManagedRoot bool                          // Whether the managed fact belongs to the non-archived task root.
	ChildSettlement   mo.Option[ChildSettlement]    // Terminal facts for a direct child.
	ManagedCWD        string                        // Canonical working directory of the managed task.
	AttemptID         int64                         // Managed attempt associated with native or journal activity.
	Action            mo.Option[delegation.Action]  // Optional delegation action recorded at this position.
	Seq               mo.Option[int64]              // Optional underlying session history sequence number.
	Chat              mo.Option[chat.Item]          // Optional managed chat item payload.
	Cursor            int64                         // Monotonic task timeline cursor for this event.
	CreatedAt         time.Time                     // Activity time, or start of a paired tool call.
	CompletedAt       mo.Option[time.Time]          // Result time when the tool call start is known.
	ToolFirstCursor   int64                         // First committed fact of a keyed tool.
	ToolLastCursor    int64                         // Last committed fact of a keyed tool.
	ToolCompletedAt   mo.Option[time.Time]          // Settlement known after native correlation.
	ToolResultFailed  bool                          // Failure flag of that settlement.
	Kind              execution.EventKind           // Execution event kind for the activity.
	SessionID         mo.Option[string]             // Associated session identifier, when present.
	PromptNumber      mo.Option[int64]              // Prompt turn number associated with the event.
	Outcome           mo.Option[execution.Outcome]  // Settlement outcome, when the event closes a turn.
	StoppedBy         mo.Option[string]             // Identity that stopped the turn, when stopped.
	Workflow          mo.Option[workflow.Event]     // Workflow lifecycle event payload, when present.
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
	Task      TaskRow                   // Task navigation metadata row.
	Backend   mo.Option[config.Backend] // Frozen managed chat backend configuration for detail refresh capability checks.
	Sessions  []SessionRecord           // Sessions associated with the task.
	Workflows []RunRow                  // Workflow runs associated with the task.
}

// RefreshCapability reports whether a managed chat's current state and backend support on-demand model refresh.
type RefreshCapability interface {
	// CanRefreshChatModels evaluates refresh availability for one managed chat snapshot and its frozen backend.
	CanRefreshChatModels(state chat.State, backend config.Backend) bool
}

// OutcomeRow separates checkout freshness from operator attention for a task.
type OutcomeRow struct {
	ID              string           // Task root identifier.
	ProjectKey      string           // Canonical project key owning the task root.
	GroupIDs        []string         // Sorted project group IDs assigned to the task's project.
	Cursor          int64            // Latest subtree settlement or workflow exit; zero if none.
	AttentionCursor int64            // Latest event requiring operator attention; zero if none.
	FailureCursor   mo.Option[int64] // Latest failure requiring operator attention, if any.
	// Latest terminal alert: stopped managed completion/failure, or external workflow exit/delegated failure.
	AlertCursor mo.Option[int64]
}

// SessionPosition associates a transcript event with its task cursor and any committed settlement.
type SessionPosition = transcript.SessionPosition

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

// TaskItemSpan classifies a multi-cursor managed item for window closure.
type TaskItemSpan struct {
	First  int64 // First cursor, inclusive.
	Last   int64 // Last cursor, inclusive.
	IsTool bool  // Tool spans may be split to stay within the page budget.
}

// TaskBatch selects raw task activity on one side of an exclusive cursor.
type TaskBatch struct {
	ID        string                    // Target task.
	Boundary  int64                     // Exclusive read edge.
	Through   int64                     // Inclusive upper cursor for forward reads.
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
type SessionPoint = transcript.SessionPoint

// SessionWindow contains only the metadata needed to locate and replay a bounded session window.
type SessionWindow struct {
	Record     SessionRecord     // Durable session metadata.
	Cursor     int64             // High-water mark of the enclosing task.
	ActiveTurn mo.Option[int64]  // Starting prompt of an active run.
	Roles      map[string]string // Unambiguous caller-local child roles.
	Prompts    []PromptSpan      // Native event bounds by prompt.
	Points     []SessionPoint    // Independent verified invocations and settlements.
	Cursors    []int64           // Ordered, unique eligible source cursors.
}

// TaskNavigation groups the task and registry facts read in one SQLite snapshot.
type TaskNavigation struct {
	Tasks            []TaskRow           // Full navigation metadata before filtering and pagination.
	Registry         CheckoutRegistry    // Project and checkout metadata.
	GroupMemberships map[string][]string // Sorted project group IDs keyed by canonical project key.
}

// CheckoutRegistry carries durable checkout facts without filesystem observations.
type CheckoutRegistry struct {
	Projects  []workspace.Project  // Registered projects, including projects with no tasks.
	Worktrees []workspace.Worktree // Worktrees of the selected projects, including durable removals.
}

// CheckoutOrigin holds the task facts needed to associate a checkout without reading activity.
type CheckoutOrigin struct {
	PhysicalCWD string            // Canonical working directory.
	WorktreeID  mo.Option[string] // Durable association when explicitly selected.
}

// SessionReadSnapshot exposes reads pinned to the same committed view for one REST page.
type SessionReadSnapshot interface {
	// ReadPendingOrigins reads Queue creation coordinates in the same cut as controls.
	ReadPendingOrigins(context.Context, string) (map[int64]PendingOrigin, error)
	// ReadSteering reads the exact pending count and a bounded slice of correction bodies.
	ReadSteering(context.Context, string, int64, int64, int) (SteeringFacts, error)
	// ReadReturnedAttempt checks the exact detached history boundary for a suppressed placement.
	ReadReturnedAttempt(context.Context, string, int64) (mo.Option[int64], error)
	ReadTask(context.Context, TaskRead) (TaskRecord, bool, error)
	ReadTaskBatch(context.Context, TaskBatch) (ActivityPage, error)
	// ReadTaskCursors returns the ordered task candidate positions without projecting bodies.
	ReadTaskCursors(context.Context, string) ([]int64, error)
	// ReadTaskItemSpans lists multi-cursor managed items in ascending first-cursor order.
	ReadTaskItemSpans(context.Context, string) ([]TaskItemSpan, error)
	// ReadTaskActivityDetail loads all facts of the managed tool at an exact task cursor.
	ReadTaskActivityDetail(context.Context, string, int64) (ActivityPage, bool, error)
	ReadSessionWindow(context.Context, string) (SessionWindow, bool, error)
	ReadWebEventPage(context.Context, WebEventQuery) ([]execution.HistoryEvent, error)
	ReadCheckoutRegistry(context.Context, string) (CheckoutRegistry, error)
	ReadCheckoutOrigins(context.Context, string, string) ([]CheckoutOrigin, error)
	ReadPositions(ctx context.Context, id string, after, upper int64) (map[int64]SessionPosition, error)
	ReadCorrelationActions(ctx context.Context, id string, prompts []int64) ([]delegation.Action, error)
	ReadSessionActions(ctx context.Context, ids []string) ([]delegation.Action, map[WaitTargetKey]string, error)
	ReadChildSettlement(ctx context.Context, id string, seq int64) (ChildSettlement, error)
}

// TaskActivityStatus distinguishes a resumable cursor from a stale cursor and an absent task.
type TaskActivityStatus uint8

// Task activity read outcomes.
const (
	TaskActivityOK      TaskActivityStatus = iota // The task and cursor are valid and the backlog fits.
	TaskActivityMissing                           // The task is no longer visible.
	TaskActivityGap                               // The cursor is invalid or the backlog is too large.
)

// SessionQueryRepository queries canonical project summaries, paginated sessions, session detail, and history pages.
type SessionQueryRepository interface {
	ReadSessionHistory(context.Context, string) (SessionHistory, bool, error)
	// ReadTaskActivity validates the cursor and eligible backlog; a zero page limit only validates.
	ReadTaskActivity(
		ctx context.Context,
		id string,
		after int64,
		limit, maxGap int,
	) (ActivityPage, TaskActivityStatus, error)
	ListTaskRows(context.Context, []FaultOverride) (TaskNavigation, error)
	ListOutcomeRows(context.Context) ([]OutcomeRow, error)
	WithReadSnapshot(context.Context, func(SessionReadSnapshot) error) error
	ReadWebEventPage(ctx context.Context, query WebEventQuery) ([]execution.HistoryEvent, error)
}

// CheckoutInspector observes original working directories and the branches of their checkouts.
type CheckoutInspector interface {
	InspectCheckouts(context.Context, []string) ([]workspace.CheckoutInfo, error)
	// InspectLiveCheckout verifies Git's current top-level before returning scoped branch facts.
	InspectLiveCheckout(context.Context, string) (workspace.CheckoutInfo, error)
	BranchAvailability(context.Context, string, string) (workspace.BranchAvailability, error)
}

// BranchObservationStore persists a changed live branch after the read snapshot closes.
type BranchObservationStore interface {
	UpdateLastKnownBranch(context.Context, string, string) error
}

// SessionSource exposes live write faults and fleet/session notification subscriptions.
type SessionSource interface {
	// FleetCut samples the fleet and registry revisions together.
	FleetCut() FleetCut
	// OutcomesCut samples the outcome and attention revision.
	OutcomesCut() OutcomesCut
	// BackgroundProgress returns counts only when the owner, handle epoch, and attempt match.
	BackgroundProgress(owner string, epoch, attemptID int64) mo.Option[chat.BackgroundProgress]
	// StartupStatus returns ephemeral startup progress only when the owner and handle epoch match.
	StartupStatus(owner string, epoch int64) mo.Option[string]
	// ChatFaults returns live storage failures keyed by managed task ID.
	ChatFaults() map[string]chat.Fault
	InspectLiveFaults() map[string]delegation.View
	SubscribeChanges() <-chan struct{}
	WorkspaceState() (int64, <-chan struct{})
	// RegistryState subscribes to workspace registry and configuration changes, not Git writes.
	RegistryState() (int64, <-chan struct{})
	// QuotaState returns the current subscription quota revision and its next invalidation signal.
	QuotaState() (revision int64, wake <-chan struct{})
	SubscribeDeletedTasks() (<-chan struct{}, func() []string, func())
	SubscribeHistory(id string) (<-chan struct{}, func())
	// SubscribeTaskActivity receives output-only commits to the selected task.
	SubscribeTaskActivity(id string) (<-chan struct{}, func())
	// SubscribeOutcomes receives attention updates from chats other than excludeTask.
	SubscribeOutcomes(excludeTask string) (<-chan struct{}, func())
}

// cutSeparator separates the daemon identity and decimal revisions in continuity cuts.
const cutSeparator = ":"

// FleetCut identifies the live task inventory and workspace registry before a snapshot read.
type FleetCut struct {
	// BootID identifies the daemon that produced the cut.
	BootID string
	// FleetRev advances on fleet changes.
	FleetRev int64
	// RegistryRev advances on workspace registry and configuration changes.
	RegistryRev int64
}

// Format returns the opaque fleet cut sent over HTTP.
func (c FleetCut) Format() string {
	fleet, registry := strconv.FormatInt(c.FleetRev, 10), strconv.FormatInt(c.RegistryRev, 10)
	return c.BootID + cutSeparator + fleet + cutSeparator + registry
}

// ParseFleetCut decodes a fleet cut, returning false if it cannot prove continuity.
func ParseFleetCut(raw string) (FleetCut, bool) {
	boot, revisions, valid := splitCut(raw)
	fleetRaw, registryRaw, found := strings.Cut(revisions, cutSeparator)
	if !valid || !found {
		return FleetCut{}, false
	}
	fleet, fleetOK := parseCutRevision(fleetRaw)
	registry, registryOK := parseCutRevision(registryRaw)
	return FleetCut{
		BootID:      boot,
		FleetRev:    fleet,
		RegistryRev: registry,
	}, fleetOK && registryOK
}

// OutcomesCut identifies live settlement and unread attention before a snapshot read.
type OutcomesCut struct {
	// BootID identifies the daemon that produced the cut.
	BootID string
	// OutcomesRev advances when settlement or unread attention may change.
	OutcomesRev int64
}

// Format returns the opaque outcomes cut sent over HTTP.
func (c OutcomesCut) Format() string {
	return c.BootID + cutSeparator + strconv.FormatInt(c.OutcomesRev, 10)
}

// ParseOutcomesCut decodes an outcomes cut, returning false if it cannot prove continuity.
func ParseOutcomesCut(raw string) (OutcomesCut, bool) {
	boot, rawRevision, valid := splitCut(raw)
	if !valid {
		return OutcomesCut{}, false
	}
	revision, ok := parseCutRevision(rawRevision)
	return OutcomesCut{
		BootID:      boot,
		OutcomesRev: revision,
	}, ok
}

// splitCut separates and validates the common hexadecimal daemon identity.
func splitCut(raw string) (boot, revisions string, valid bool) {
	boot, revisions, found := strings.Cut(raw, cutSeparator)
	if !found || boot == "" {
		return "", "", false
	}
	_, err := hex.DecodeString(boot)
	return boot, revisions, err == nil
}

// parseCutRevision accepts nonnegative revisions representable by the live source.
func parseCutRevision(raw string) (int64, bool) {
	rev, err := strconv.ParseInt(raw, 10, 64)
	return rev, err == nil && rev >= 0
}

// LaunchReader extracts saved model and thinking selections without performing I/O.
type LaunchReader func(driver.SavedLaunch) (driver.LaunchSelection, error)

// FileGrantIssuer returns an opaque grant or an empty string for denied paths.
type FileGrantIssuer interface {
	IssueGrant(origin web.FileOrigin, resolvedPath string) string
}

// QuotaClientTracker tracks active non-monitor-only Workbench streams for subscription quota polling.
type QuotaClientTracker interface {
	// AttachClient registers an active stream and returns an idempotent release function the caller must invoke on close.
	AttachClient() func()
}
