package lifecycle

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/branch"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=lifecycle -build_constraint=!integration

// Selection identifies one root or the full canonical project, with optional exact batch filtering.
type Selection struct {
	// Task is the root ID for a single-item action.
	Task string
	// Project is the project key for a batch action.
	Project string
	// RestoringIDs limits batch restore to the IDs admitted by an earlier archive.
	RestoringIDs mo.Option[[]string]
}

// Admission identifies the guarded archive targets and their stop generations.
type Admission struct {
	// IDs are the exact guarded roots to finalize, never re-selected after drain.
	IDs []string
	// Members are the active or retained handles and reservations to release.
	Members []branch.Node
}

// Store owns the short writer phases and authoritative project summaries.
type Store interface {
	AdmitArchive(context.Context, Selection, bool) (Admission, error)
	FinalizeArchive(context.Context, Admission) ([]string, error)
	AbortArchive(context.Context, Admission) error
	Restore(context.Context, Selection) ([]string, error)
	ProjectSummary(context.Context, string) (web.LifecycleSummary, error)
}

// Execution releases admitted handles without holding the storage writer.
type Execution interface {
	ReleaseTasks(context.Context, []branch.Node) error
}

// Live notifies observers of committed lifecycle transitions.
type Live interface {
	NotifyTasksChanged([]string)
}
