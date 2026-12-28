package workspacetx

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
)

// FilterOrphanedDirectoriesTx returns distinct non-empty candidate paths with no visible owner.
func FilterOrphanedDirectoriesTx(ctx context.Context, tx *sql.Tx, candidates []string) ([]string, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	paths, err := json.Marshal(candidates)
	if err != nil {
		return nil, fmt.Errorf("encode candidate directories: %w", err)
	}
	// Use registered paths, not navigation's inferred origins, and match only exact ownership.
	const query = `WITH ` + taskroot.VisibleRootsCTE + `,
 candidates AS (SELECT value AS path,min(key) AS ordinal FROM json_each(?1) WHERE value<>'' GROUP BY value)
 SELECT c.path FROM candidates c
 WHERE NOT EXISTS (SELECT 1 FROM projects p WHERE p.root_path=c.path)
 AND NOT EXISTS (SELECT 1 FROM worktrees w WHERE w.path=c.path AND w.status<>?2)
 AND NOT EXISTS (SELECT 1 FROM roots r WHERE r.physical_cwd=c.path)
 AND NOT EXISTS (SELECT 1 FROM sessions s JOIN task_owners own ON own.owner_id=s.orchestrator_id
                 JOIN roots r ON r.id=own.task_id AND r.standalone=0 WHERE s.physical_cwd=c.path)
 ORDER BY c.ordinal`
	rows, err := tx.QueryContext(ctx, query, paths, workspace.WorktreeStatusRemoved)
	if err != nil {
		return nil, fmt.Errorf("filter orphaned directories: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var orphaned []string
	for rows.Next() {
		var path string
		if err = rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("read orphaned directory: %w", err)
		}
		orphaned = append(orphaned, path)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("read orphaned directories: %w", err)
	}
	return orphaned, nil
}
