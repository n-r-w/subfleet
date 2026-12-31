package lifecycle

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// AdmitDelete guards the exact roots before process teardown. Empty selection targets the whole fleet.
func (s *Service) AdmitDelete(
	ctx context.Context,
	selection uc.Selection,
	archivedOnly, stop, requireEmpty bool,
) (uc.Admission, error) {
	filter := selectAll
	if archivedOnly {
		filter = selectArchived
	}
	return s.admit(ctx, selection, filter, stop, requireEmpty)
}

// FinalizeDelete revalidates the drained roots and deletes their frozen ownership graph on the writer.
func (s *Service) FinalizeDelete(ctx context.Context, admitted uc.Admission, archivedOnly bool) (uc.Deleted, error) {
	var deleted uc.Deleted
	projectKey := mo.None[string]()
	if admitted.DeleteProjectRecord {
		projectKey = admitted.ProjectKey
	}
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := revalidateProjectDeletion(ctx, tx, admitted); err != nil {
			return err
		}
		ids, validateErr := s.deletableRoots(ctx, tx, admitted, archivedOnly)
		if validateErr != nil {
			return validateErr
		}
		deleted.TaskIDs = ids
		if len(ids) == 0 && !admitted.DeleteProjectRecord {
			return releaseDeletionGuards(ctx, tx, admitted)
		}
		closure, err := freezeClosure(ctx, tx, ids)
		if err != nil {
			return err
		}
		deleted.SessionIDs = closure[closureSessions]
		deleted.RunIDs = closure[closureRuns]
		raw, err := json.Marshal(closure)
		if err != nil {
			return err
		}
		closureJSON := string(raw)
		candidates, err := deletionDirectories(ctx, tx, closureJSON, projectKey)
		if err != nil {
			return err
		}
		if len(ids) != 0 {
			if deleteErr := deleteClosure(ctx, tx, closureJSON); deleteErr != nil {
				return deleteErr
			}
		}
		if admitted.DeleteProjectRecord {
			key := projectKey.OrEmpty()
			removed, deleteErr := workspacetx.DeleteProjectRegistryTx(ctx, tx, key)
			if deleteErr != nil {
				return deleteErr
			}
			deleted.ProjectDeleted = mo.TupleToOption(key, removed)
		}
		deleted.OrphanedDirectories, err = workspacetx.FilterOrphanedDirectoriesTx(ctx, tx, candidates)
		if err != nil {
			return err
		}
		return releaseDeletionGuards(ctx, tx, admitted)
	})
	if err != nil {
		return uc.Deleted{}, err
	}
	return deleted, nil
}

// deletionDirectories snapshots exact recorded paths before the owning rows are deleted.
func deletionDirectories(
	ctx context.Context, tx *sql.Tx, closureJSON string, projectKey mo.Option[string],
) (_ []string, err error) {
	const query = `WITH ` + taskroot.VisibleRootsCTE + `
 SELECT physical_cwd FROM roots WHERE id IN (SELECT value FROM json_each(?1,'$.` + closureRoots + `'))
 UNION SELECT physical_cwd FROM sessions WHERE id IN (SELECT value FROM json_each(?1,'$.` + closureSessions + `'))
 UNION SELECT root_path FROM projects WHERE key=?2
 UNION SELECT path FROM worktrees WHERE project_key=?2`
	rows, err := tx.QueryContext(ctx, query, closureJSON, projectKey)
	if err != nil {
		return nil, fmt.Errorf("query directories for deletion: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var candidates []string
	for rows.Next() {
		var path mo.Option[string]
		if scanErr := rows.Scan(&path); scanErr != nil {
			return nil, fmt.Errorf("read directory for deletion: %w", scanErr)
		}
		if dir := path.OrEmpty(); dir != "" {
			candidates = append(candidates, dir)
		}
	}
	return candidates, rows.Err()
}

// deletableRoots filters the admission by current archive status, group membership, and drain state.
func (s *Service) deletableRoots(
	ctx context.Context,
	tx *sql.Tx,
	admitted uc.Admission,
	archivedOnly bool,
) ([]string, error) {
	var memberships map[string][]string
	var projectKeys map[string]string
	if admitted.Groups.Active() {
		var err error
		memberships, err = workspacetx.LoadProjectGroupMembershipsTx(ctx, tx)
		if err != nil {
			return nil, err
		}
		projectKeys, err = rootProjectKeys(ctx, tx, admitted.IDs)
		if err != nil {
			return nil, err
		}
	}
	ids := make([]string, 0, len(admitted.IDs))
	for _, id := range admitted.IDs {
		r, err := lookupRoot(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if archivedOnly && !r.archived {
			continue
		}
		if admitted.Groups.Active() {
			key, ok := projectKeys[id]
			if !ok || !admitted.Groups.Matches(memberships[key]) {
				continue
			}
		}
		if drainErr := s.ensureDrained(ctx, tx, r); drainErr != nil {
			return nil, drainErr
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// rootProjectKeys resolves canonical project keys for the admitted root IDs inside the final writer transaction.
func rootProjectKeys(ctx context.Context, tx *sql.Tx, ids []string) (_ map[string]string, err error) {
	if len(ids) == 0 {
		return map[string]string{}, nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	const query = `WITH ` + taskroot.NavigationCTE + `
 SELECT id,origin_git_common_dir,origin_physical_cwd
 FROM navigation_roots
 WHERE id IN (SELECT value FROM json_each(?))`
	rows, err := tx.QueryContext(ctx, query, string(raw))
	if err != nil {
		return nil, fmt.Errorf("query admitted root project keys: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	keys := make(map[string]string, len(ids))
	for rows.Next() {
		var id, gitDir, dir string
		if scanErr := rows.Scan(&id, &gitDir, &dir); scanErr != nil {
			return nil, fmt.Errorf("scan admitted root project key: %w", scanErr)
		}
		keys[id] = projectid.Key(gitDir, dir)
	}
	return keys, rows.Err()
}

// Closure keys shared by the SQL snapshot and deletion plan.
const (
	closureRoots    = "roots"
	closureSessions = "sessions"
	closureRuns     = "runs"
)

// freezeClosure snapshots every dependent ID before any links in the live ownership view are changed.
func freezeClosure(ctx context.Context, tx *sql.Tx, ids []string) (_ map[string][]string, err error) {
	if len(ids) == 0 {
		return map[string][]string{}, nil
	}
	const query = `WITH
 roots(id) AS (SELECT value FROM json_each(?)),
 orchs(id) AS (SELECT owner_id FROM task_owners WHERE task_id IN roots),
 sessions_set(id) AS (SELECT id FROM sessions WHERE orchestrator_id IN orchs),
 runs(id) AS (SELECT id FROM workflow_runs WHERE orchestrator_id IN orchs OR session_id IN sessions_set
  OR (orchestrator_id IS NULL AND session_id IS NULL AND id IN roots)),
 calls(id) AS (SELECT id FROM managed_calls WHERE owner IN orchs OR caller_session IN sessions_set),
 ops(id) AS (SELECT id FROM managed_operations WHERE owner IN orchs),
 events(id) AS (SELECT id FROM managed_events WHERE owner IN orchs)
 SELECT 'orchs',id FROM orchs UNION ALL SELECT '` + closureSessions + `',id FROM sessions_set
 UNION ALL SELECT '` + closureRuns + `',id FROM runs UNION ALL SELECT 'calls',id FROM calls
 UNION ALL SELECT 'ops',id FROM ops UNION ALL SELECT 'events',id FROM events ORDER BY 1,2`
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, query, string(raw))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	closure := map[string][]string{closureRoots: ids}
	for rows.Next() {
		var set, id string
		if scanErr := rows.Scan(&set, &id); scanErr != nil {
			return nil, scanErr
		}
		closure[set] = append(closure[set], id)
	}
	return closure, rows.Err()
}

// deleteClosure removes children before parents, breaking the two reference cycles explicitly.
func deleteClosure(ctx context.Context, tx *sql.Tx, closureJSON string) error {
	const sets = `WITH
 roots(id) AS (SELECT value FROM json_each(?1,'$.` + closureRoots + `')),
 orchs(id) AS (SELECT value FROM json_each(?1,'$.orchs')),
 owned_sessions(id) AS (SELECT value FROM json_each(?1,'$.` + closureSessions + `')),
 runs(id) AS (SELECT value FROM json_each(?1,'$.` + closureRuns + `')),
 calls(id) AS (SELECT value FROM json_each(?1,'$.calls')),
 ops(id) AS (SELECT value FROM json_each(?1,'$.ops')),
 events(id) AS (SELECT CAST(value AS INTEGER) FROM json_each(?1,'$.events'))
 `
	statements := [...]string{
		`DELETE FROM session_activity WHERE task_id IN roots OR caller_id IN orchs OR session_id IN owned_sessions
   OR run_id IN runs OR call_id IN calls OR managed_event IN events`,
		`DELETE FROM call_targets WHERE call_id IN calls OR session_id IN owned_sessions`,
		`DELETE FROM managed_calls WHERE id IN calls`,
		`DELETE FROM stop_members WHERE operation IN ops`,
		`DELETE FROM stop_exclusions WHERE operation IN ops`,
		`DELETE FROM managed_operations WHERE id IN ops`,
		`DELETE FROM managed_members WHERE owner IN orchs`,
		`DELETE FROM managed_events WHERE id IN events`,
		`DELETE FROM managed_attempts WHERE owner IN orchs`,
		`DELETE FROM managed_messages WHERE owner IN orchs`,
		`DELETE FROM managed_image_blobs WHERE owner IN orchs`,
		`DELETE FROM managed_conversations WHERE owner IN orchs`,
		`DELETE FROM managed_chats WHERE orchestrator_id IN orchs`,
		`DELETE FROM workflow_events WHERE run_id IN runs`,
		`UPDATE workflow_runs SET successor_id=NULL WHERE id IN runs OR successor_id IN runs`,
		`DELETE FROM workflow_runs WHERE id IN runs`,
		`DELETE FROM turn_results WHERE session_id IN owned_sessions`,
		`DELETE FROM session_events WHERE session_id IN owned_sessions`,
		`DELETE FROM execution_attempts WHERE session_id IN owned_sessions`,
		`DELETE FROM launch_reservations WHERE owner IN orchs`,
		`UPDATE orchestrators SET parent_session_id=NULL WHERE id IN orchs`,
		`DELETE FROM sessions WHERE id IN owned_sessions`,
		`DELETE FROM orchestrators WHERE id IN orchs`,
	}
	for _, statement := range statements {
		if _, deleteErr := tx.ExecContext(ctx, sets+statement, closureJSON); deleteErr != nil {
			return fmt.Errorf("delete task closure (%s): %w", statement, deleteErr)
		}
	}
	return nil
}
