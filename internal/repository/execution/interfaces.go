package execution

import (
	"context"
	"database/sql"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -destination=recovery_mock_test.go -package=execution_test -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/execution Driver,RetainedDriver,AgentHandle

// AssignmentWriter binds the initial run and its failed-start disposition to session transactions.
type AssignmentWriter interface {
	ActiveStandalone(context.Context, *sql.Tx, string) (mo.Option[workflow.Run], error)
	ReplaceStandalone(context.Context, *sql.Tx, string, delegation.Origin, workflow.Run, workflow.Run) error
	CreateStandalone(context.Context, *sql.Tx, string, delegation.Origin, workflow.Run) error
	CreateAssignment(
		ctx context.Context,
		tx *sql.Tx,
		sessionID string,
		origin delegation.Origin,
		run workflow.Run,
		at time.Time,
	) (int64, error)
	FailAssignment(ctx context.Context, tx *sql.Tx, sessionID, runID string, at time.Time) error
}
