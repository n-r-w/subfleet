package inspection

import (
	"context"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// selectOwned reads only sessions owned by the authenticated orchestrator.
const selectOwned = `SELECT ` + viewrow.Columns + viewrow.CurrentResult +
	`WHERE s.orchestrator_id=? AND (?='' OR s.local_session_id=?) ORDER BY s.created_at_ms,s.rowid`

// ReadSessions selects one owner's summaries in one read snapshot.
func (s *Service) ReadSessions(ctx context.Context, owner, localID string) (_ []delegation.View, err error) {
	rows, err := s.reader.QueryContext(ctx, selectOwned, owner, localID, localID)
	if err != nil {
		return nil, fmt.Errorf("query owned sessions: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close owned session rows: %w", closeErr))
		}
	}()
	views := make([]delegation.View, 0)
	for rows.Next() {
		view, scanErr := viewrow.Scan(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("read owned session: %w", scanErr)
		}
		views = append(views, view)
	}
	if readErr := rows.Err(); readErr != nil {
		return nil, fmt.Errorf("read owned sessions: %w", readErr)
	}
	return views, nil
}
