package inspection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	"github.com/n-r-w/subfleet/internal/usecase/terminal"
)

// reviewMembersCTE enumerates sessions owned by the requested task.
const reviewMembersCTE = `members AS (
 SELECT s.id,s.physical_cwd,s.git_common_dir,s.created_at_ms FROM task_owners o
 JOIN sessions s ON s.orchestrator_id=o.owner_id WHERE o.task_id=?1
 )`

// ReviewDirectories scopes reads to real task members. Ownerless runs and
// unregistered origins have no root directory, regardless of navigation hints.
func (s *Service) ReviewDirectories(ctx context.Context, id string) (_ []checkout.ReviewOrigin, err error) {
	const query = `WITH ` + taskroot.VisibleRootsCTE + `, ` + reviewMembersCTE + `
 SELECT session_id,cwd,git_error,git_common_dir FROM (
 SELECT NULL AS session_id,coalesce(o.physical_cwd,'') AS cwd,c.git_error,o.git_common_dir,
        0 AS sort_kind,NULL AS created_at_ms FROM roots o
 LEFT JOIN managed_conversations c ON c.owner=o.id WHERE o.id=?1
 UNION ALL SELECT id,physical_cwd,NULL,git_common_dir,1,created_at_ms FROM members
 ) ORDER BY sort_kind ASC,created_at_ms ASC,session_id ASC`
	rows, err := s.reader.QueryContext(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("query review directories: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var origins []checkout.ReviewOrigin
	for rows.Next() {
		var origin checkout.ReviewOrigin
		if scanErr := rows.Scan(
			&origin.SessionID,
			&origin.PhysicalCWD,
			&origin.InitialGitError,
			&origin.GitCommonDir,
		); scanErr != nil {
			return nil, scanErr
		}
		origins = append(origins, origin)
	}
	return origins, rows.Err()
}

// TaskSessionOrigin returns the recorded origin of a selected member of a visible root.
func (s *Service) TaskSessionOrigin(ctx context.Context, taskID, sessionID string) (terminal.SessionOrigin, error) {
	const query = `WITH ` + taskroot.VisibleRootsCTE + `, ` + reviewMembersCTE + `
 SELECT m.id,coalesce(m.physical_cwd,''),m.git_common_dir FROM roots r
 LEFT JOIN members m ON m.id=?2 WHERE r.id=?1`
	var origin terminal.SessionOrigin
	var member mo.Option[string]
	err := s.reader.QueryRowContext(ctx, query, taskID, sessionID).
		Scan(&member, &origin.PhysicalCWD, &origin.GitCommonDir)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return terminal.SessionOrigin{}, terminal.ErrUnknownTask
	case err != nil:
		return terminal.SessionOrigin{}, fmt.Errorf("query terminal session origin: %w", err)
	case member.IsNone():
		return terminal.SessionOrigin{}, terminal.ErrUnknownSession
	default:
		return origin, nil
	}
}
