package inspection

import (
	"context"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// ReviewDirectories scopes reads to real task members. Ownerless runs and
// unregistered origins have no root directory, regardless of navigation hints.
func (s *Service) ReviewDirectories(ctx context.Context, id string) (_ []workbench.ReviewOrigin, err error) {
	const query = `WITH ` + taskroot.VisibleRootsCTE + `, members AS (
 SELECT s.id,s.physical_cwd,s.git_common_dir FROM task_owners o
 JOIN sessions s ON s.orchestrator_id=o.owner_id WHERE o.task_id=?1
 )
 SELECT NULL,coalesce(o.physical_cwd,''),c.git_error,o.git_common_dir FROM roots o
 LEFT JOIN managed_conversations c ON c.owner=o.id WHERE o.id=?1
 UNION ALL SELECT id,physical_cwd,NULL,git_common_dir FROM members`
	rows, err := s.reader.QueryContext(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("query review directories: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var origins []workbench.ReviewOrigin
	for rows.Next() {
		var origin workbench.ReviewOrigin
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
