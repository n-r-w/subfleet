package execution

import (
	"context"
	"database/sql"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// AssignmentWriter binds the initial run and its failed-start disposition to session transactions.
type AssignmentWriter interface {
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
