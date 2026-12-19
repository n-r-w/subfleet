package inspection

import (
	"context"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// ReviewDirectories scopes reads to real task members. Ownerless runs and
// unregistered origins have no root directory, regardless of navigation hints.
func (s *Service) ReviewDirectories(ctx context.Context, id string) (_ []workbench.ReviewOrigin, err error) {
	const query = `WITH members AS (
 SELECT s.id,s.physical_cwd FROM task_owners o JOIN sessions s ON s.orchestrator_id=o.owner_id WHERE o.task_id=?1
 )
 SELECT NULL,coalesce(o.physical_cwd,''),c.git_error FROM orchestrators o
 LEFT JOIN managed_conversations c ON c.owner=o.id WHERE o.id=?1 AND o.parent_session_id IS NULL
 AND (EXISTS (SELECT 1 FROM managed_chats WHERE orchestrator_id=o.id)
   OR EXISTS (SELECT 1 FROM members)
   OR EXISTS (SELECT 1 FROM workflow_runs WHERE orchestrator_id=o.id))
 UNION ALL SELECT NULL,'',NULL FROM workflow_runs WHERE id=?1 AND orchestrator_id IS NULL AND session_id IS NULL
 UNION ALL SELECT id,physical_cwd,NULL FROM members`
	rows, err := s.reader.QueryContext(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("query review directories: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var origins []workbench.ReviewOrigin
	for rows.Next() {
		var origin workbench.ReviewOrigin
		if scanErr := rows.Scan(&origin.SessionID, &origin.PhysicalCWD, &origin.InitialGitError); scanErr != nil {
			return nil, scanErr
		}
		origins = append(origins, origin)
	}
	return origins, rows.Err()
}
