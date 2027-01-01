package execution

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// selectRecovery includes outstanding admissions even on cold suspended conversations.
const selectRecovery = `SELECT ` + viewrow.Columns + `,` + launchColumns + `,
 s.turn_started_at_ms, s.pending_run_id` + viewrow.CurrentResult + `
 WHERE s.status IN (?,?,?) OR a.phase IN (?,?,?) ORDER BY s.rowid`

// ReadRecovery reads the sessions that cannot be left cold, together with their saved evidence.
func (s *Service) ReadRecovery(ctx context.Context) (_ []executionuc.RecoveryRecord, err error) {
	rows, err := s.db.Reader.QueryContext(
		ctx,
		selectRecovery,
		execution.Starting,
		execution.Running,
		execution.Idle,
		execution.Preparing,
		execution.Dispatching,
		execution.Queued,
	)
	if err != nil {
		return nil, fmt.Errorf("select sessions for recovery: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var records []executionuc.RecoveryRecord
	for rows.Next() {
		var record executionuc.RecoveryRecord
		var settings []byte
		var started sql.NullInt64
		fields := launchFields(&record.Saved, &settings)
		fields = append(fields, &started, &record.PendingRunID)
		view, scanErr := viewrow.Scan(rows, fields...)
		if scanErr != nil {
			return nil, fmt.Errorf("read session for recovery: %w", scanErr)
		}
		record.View, record.Saved.Request.ID = view, view.ID
		record.LaunchError = decodeLaunchSettings(&record.Saved, settings)
		if started.Valid {
			record.StartedAt = time.UnixMilli(started.Int64)
		}
		records = append(records, record)
	}
	return records, rows.Err()
}
