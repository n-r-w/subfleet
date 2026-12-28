package inspection

import (
	"context"
	"database/sql"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// ReadCheckoutRegistry reads durable facts only, inside the caller's pinned snapshot.
func (s *readSnapshot) ReadCheckoutRegistry(
	ctx context.Context,
	projectKey string,
) (webmonitor.CheckoutRegistry, error) {
	const projectList = `SELECT key,name,display_name,root_path,git_common_dir,explicit,setup_script,
 created_at_ms,updated_at_ms,memory_excluded FROM projects WHERE ?1='' OR key=?1`
	projects, err := readCheckoutRows(ctx, s.tx, projectList, func(row *sql.Rows) (workspace.Project, error) {
		var p workspace.Project
		err := row.Scan(
			&p.Key,
			&p.Name,
			&p.DisplayName,
			&p.RootPath,
			&p.GitCommonDir,
			&p.Explicit,
			&p.SetupScript,
			&p.CreatedAtMs,
			&p.UpdatedAtMs,
			&p.MemoryExcluded,
		)
		return p, err
	}, projectKey)
	if err != nil {
		return webmonitor.CheckoutRegistry{}, err
	}
	const treeList = workspacetx.WorktreeProjection + " WHERE ?1='' OR project_key=?1"
	worktrees, err := readCheckoutRows(
		ctx,
		s.tx,
		treeList,
		func(row *sql.Rows) (workspace.Worktree, error) {
			return workspacetx.ScanWorktree(row)
		},
		projectKey,
	)
	return webmonitor.CheckoutRegistry{
		Projects:  projects,
		Worktrees: worktrees,
	}, err
}

// ReadCheckoutOrigins reads only the association fields for roots in the selected project.
func (s *readSnapshot) ReadCheckoutOrigins(
	ctx context.Context,
	gitCommonDir, physicalCWD string,
) ([]webmonitor.CheckoutOrigin, error) {
	const query = `WITH ` + taskroot.NavigationCTE + `
 SELECT n.origin_physical_cwd,o.worktree_id FROM navigation_roots n
 LEFT JOIN orchestrators o ON o.id=n.id AND n.standalone=0
 WHERE n.origin_git_common_dir=?1 AND (?1<>'' OR n.origin_physical_cwd=?2)`
	return readCheckoutRows(ctx, s.tx, query, func(row *sql.Rows) (webmonitor.CheckoutOrigin, error) {
		var origin webmonitor.CheckoutOrigin
		err := row.Scan(&origin.PhysicalCWD, &origin.WorktreeID)
		return origin, err
	}, gitCommonDir, physicalCWD)
}

// readCheckoutRows closes each durable row set before any subsequent query or filesystem work.
func readCheckoutRows[T any](
	ctx context.Context, tx *sql.Tx, query string, scan func(*sql.Rows) (T, error), args ...any,
) (_ []T, err error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var out []T
	for rows.Next() {
		value, scanErr := scan(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, value)
	}
	return out, rows.Err()
}
