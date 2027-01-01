package lifecycle

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/internal/controller/web"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// MemoryPurger clears derived history for deleted task roots after the durable commit.
type MemoryPurger interface {
	PurgeTasks(ctx context.Context, rootIDs []string)
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=lifecycle -build_constraint=!integration

// Selection identifies one root or the full canonical project, with optional exact batch filtering.
type Selection struct {
	// Task is the root ID for a single-item action.
	Task string
	// Project is the project key for a batch action.
	Project string
	// RestoringIDs limits batch restore to the IDs admitted by an earlier archive.
	RestoringIDs mo.Option[[]string]
	// Groups restricts archived deletion to projects matching the requested group scope.
	Groups projectgroup.Filter
	// ScopeFingerprint verifies the confirmed archived root set at admission.
	ScopeFingerprint mo.Option[string]
}

// Admission identifies the guarded archive targets and their stop generations.
type Admission struct {
	// IDs are the exact guarded roots to finalize, never re-selected after drain.
	IDs []string
	// Members are teardown candidates, including idle members that might own a live handle.
	Members []branch.Node
	// ProjectKey identifies a project-scoped deletion.
	ProjectKey mo.Option[string]
	// DeleteProjectRecord admits removal of the registry and its retained worktrees.
	DeleteProjectRecord bool
	// Groups records an active group filter for finalization membership intersection.
	Groups projectgroup.Filter
}

// Deleted contains the exact IDs removed by a committed deletion.
type Deleted struct {
	// TaskIDs lists deleted Workbench roots.
	TaskIDs []string
	// SessionIDs lists deleted delegated sessions.
	SessionIDs []string
	// RunIDs lists deleted workflow runs.
	RunIDs []string
	// ProjectDeleted identifies the registry record removed by this commit.
	ProjectDeleted mo.Option[string]
	// OrphanedDirectories contains exact removed directories with no surviving owner.
	OrphanedDirectories []string
}

// Project identifies the canonical navigation group of a set of roots.
type Project struct {
	// MemoryExcluded is the durable project memory policy.
	MemoryExcluded bool
	// Key is the opaque project identifier.
	Key string
	// Name labels the project in navigation.
	Name string
	// Path is the canonical workspace path, when known.
	Path mo.Option[string]
	// IsGit reports whether the project has Git metadata.
	IsGit bool
}

// WorkCounts reports work that needs stop confirmation, excluding idle resources.
type WorkCounts struct {
	// RunningChats counts managed roots with an outstanding turn or action.
	RunningChats int
	// ActiveSubagents counts running, starting or reserved delegated sessions.
	ActiveSubagents int
	// ExternalActiveSessions counts external roots with active delegated work.
	ExternalActiveSessions int
}

// add accumulates one root's confirmation counts.
func (total *WorkCounts) add(part WorkCounts) {
	total.RunningChats += part.RunningChats
	total.ActiveSubagents += part.ActiveSubagents
	total.ExternalActiveSessions += part.ExternalActiveSessions
}

// ActiveWorkError carries counts from the writer decision that required stop confirmation.
type ActiveWorkError WorkCounts

// Error explains why the store did not admit the mutation.
func (ActiveWorkError) Error() string {
	const message = "active work requires stop confirmation"
	return message
}

// ProjectSummary reports unpaginated lifecycle membership and live work counts.
type ProjectSummary struct {
	// Project identifies the group counted in this read snapshot.
	Project Project
	// ActiveCount counts roots outside Archive.
	ActiveCount int
	// ArchivedCount counts roots in Archive.
	ArchivedCount int
	// Work counts active execution under the project's active roots.
	Work WorkCounts
	// Registered reports whether the project exists in the registry.
	Registered bool
	// ManagedWorktreesCount counts managed worktrees that still need cleanup.
	ManagedWorktreesCount int
	// ExternalWorktreesCount counts registered external worktrees.
	ExternalWorktreesCount int
}

// Missing lifecycle targets and admission drift are distinct from empty scopes.
var (
	ErrUnknownTask         = errors.New("unknown task")
	ErrUnknownProject      = errors.New("unknown project")
	ErrArchiveScopeChanged = errors.New("archive scope changed; refresh and confirm again")
)

// Store owns the writer transactions and consistent project reads.
type Store interface {
	// Admit installs the guards and fences chosen on the writer.
	Admit(context.Context, AdmissionQuery, func(AdmissionSnapshot) (AdmissionPlan, error)) (Admission, error)
	// FinalizeArchive checks fresh facts before committing archive state.
	FinalizeArchive(context.Context, Admission, func(FinalizeArchiveSnapshot) error) ([]string, error)
	// InactiveRootIDs prefilters roots by last activity.
	InactiveRootIDs(ctx context.Context, cutoffMS int64) ([]string, error)
	// AdmitAutoArchive returns an empty admission for a missing or no longer inactive candidate.
	AdmitAutoArchive(context.Context, string, int64, func(RootSnapshot) (AdmissionPlan, error)) (Admission, error)
	// FinalizeDelete deletes the approved subset and releases the original guards.
	FinalizeDelete(context.Context, Admission, func(FinalizeDeleteSnapshot) ([]string, error)) (Deleted, error)
	// Abort releases guards after failed teardown or finalization.
	Abort(context.Context, Admission) error
	// Restore reactivates the selected archived roots.
	Restore(context.Context, Selection) ([]string, error)
	// ReadProjectSummary captures registry and root facts together.
	ReadProjectSummary(context.Context, string) (ProjectSummarySnapshot, error)
}

// Execution releases admitted handles without holding the storage writer.
type Execution interface {
	ReleaseTasks(context.Context, []branch.Node) error
	EvictDeleted([]string)
}

// Live notifies observers of committed lifecycle transitions.
type Live interface {
	NotifyTasksChanged([]string)
	NotifyWorkspaceChanged()
	ForgetTasks([]string, []string)
	// NotifyOwnerRemoved publishes a committed workspace owner removal.
	NotifyOwnerRemoved(web.MonitorRemoved)
}

// Files invalidates grants attributed to deleted owners.
type Files interface {
	// RevokeOrigins invalidates grants for the deleted tasks and sessions.
	RevokeOrigins(taskIDs, sessionIDs []string)
	// RevokeProject invalidates grants attributed to a deleted registered project.
	RevokeProject(projectKey string)
}

// Workflows removes process-local diagnostics for deleted records.
type Workflows interface {
	ForgetDeleted([]string, []string)
}

// Terminals releases directory-scoped shells after a committed deletion.
type Terminals interface {
	// CloseDirectories cancels launches and closes exact orphaned directory pools.
	CloseDirectories(ctx context.Context, cwds []string)
}
