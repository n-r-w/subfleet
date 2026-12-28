package workspace

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
)

// ListProjectWorktrees includes removed rows so durable associations remain identifiable.
func (s *Service) ListProjectWorktrees(ctx context.Context, key string) ([]workspace.Worktree, error) {
	const query = workspacetx.WorktreeProjection + ` WHERE project_key=? ORDER BY created_at_ms,id`
	return selectMany(ctx, s.db.Reader, query, workspacetx.ScanWorktree, key)
}

// ListAllReadyWorktrees reads ready registered worktrees without probing Git.
func (s *Service) ListAllReadyWorktrees(ctx context.Context) ([]workspace.Worktree, error) {
	return s.listWorktreesWithStatus(ctx, workspace.WorktreeStatusReady)
}

// ListCreatingWorktrees includes interrupted and failed provision attempts.
func (s *Service) ListCreatingWorktrees(ctx context.Context) ([]workspace.Worktree, error) {
	return s.listWorktreesWithStatus(ctx, workspace.WorktreeStatusCreating)
}

// listWorktreesWithStatus reads a registry lifecycle partition.
func (s *Service) listWorktreesWithStatus(
	ctx context.Context,
	status workspace.WorktreeStatus,
) ([]workspace.Worktree, error) {
	const query = workspacetx.WorktreeProjection + ` WHERE status=? ORDER BY created_at_ms,id`
	return selectMany(ctx, s.db.Reader, query, workspacetx.ScanWorktree, status)
}

// GetWorktree resolves the durable row even after disk removal.
func (s *Service) GetWorktree(ctx context.Context, id string) (workspace.Worktree, error) {
	return getWorktree(ctx, s.db.Reader, id)
}

// getWorktree looks up a stable worktree identity, independently of lifecycle status.
func getWorktree(ctx context.Context, db queryer, id string) (workspace.Worktree, error) {
	const query = workspacetx.WorktreeProjection + ` WHERE id=?`
	tree, err := workspacetx.ScanWorktree(db.QueryRowContext(ctx, query, id))
	return tree, replaceNoRows(err, workspace.ErrWorktreeNotFound)
}

// ListActiveWorktreePaths returns paths that still reserve a checkout across all projects.
func (s *Service) ListActiveWorktreePaths(ctx context.Context) ([]string, error) {
	const query = `SELECT path FROM worktrees WHERE status IN (?,?) ORDER BY path`
	return selectMany(
		ctx,
		s.db.Reader,
		query,
		scanPath,
		workspace.WorktreeStatusCreating,
		workspace.WorktreeStatusReady,
	)
}

// scanPath reads a singleton path projection.
func scanPath(row workspacetx.Scanner) (string, error) {
	var path string
	err := row.Scan(&path)
	return path, err
}

// InsertCreatingWorktree pins the project and reserves its managed checkout before Git runs.
func (s *Service) InsertCreatingWorktree(
	ctx context.Context,
	project workspace.Project,
	tree workspace.Worktree,
) error {
	return s.insertWorktree(ctx, project, tree, workspace.OwnershipManaged, workspace.WorktreeStatusCreating)
}

// InsertExternalWorktree pins the project and registers a ready operator-owned checkout.
func (s *Service) InsertExternalWorktree(
	ctx context.Context,
	project workspace.Project,
	tree workspace.Worktree,
) error {
	return s.insertWorktree(ctx, project, tree, workspace.OwnershipExternal, workspace.WorktreeStatusReady)
}

// insertWorktree atomically ensures the project and writes the new registry row.
func (s *Service) insertWorktree(
	ctx context.Context,
	p workspace.Project,
	w workspace.Worktree,
	owner workspace.Ownership,
	status workspace.WorktreeStatus,
) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := ensureProject(ctx, tx, p); err != nil {
			return err
		}
		const insert = `INSERT INTO worktrees(id,project_key,path,ownership,base_ref,last_known_branch,status,
 created_branch,created_branch_oid,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?)`
		_, err := tx.ExecContext(ctx, insert, w.ID, p.Key, w.Path, owner, w.BaseRef, w.LastKnownBranch, status,
			w.CreatedBranch, w.CreatedBranchOID, w.CreatedAtMs, w.UpdatedAtMs)
		if err != nil {
			if e, ok := errors.AsType[*sqlite.Error](err); ok && (e.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE ||
				e.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY) {
				return errors.Join(workspace.ErrWorktreeBusy, err)
			}
		}
		return err
	})
}

// UpdateCreatingBranchIntent records CAS rollback information before Git creates a ref.
func (s *Service) UpdateCreatingBranchIntent(ctx context.Context, id, branch, oid string) error {
	const query = `UPDATE worktrees SET created_branch=?,created_branch_oid=?,updated_at_ms=? WHERE id=? AND status=?`
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, query, branch, oid, currentMs(), id, workspace.WorktreeStatusCreating)
		return requireChange(result, err, workspace.ErrWorktreeBusy)
	})
}

// MarkWorktreeReady publishes a successful checkout and retires rollback intent.
func (s *Service) MarkWorktreeReady(ctx context.Context, id, branch string) (workspace.Worktree, error) {
	var tree workspace.Worktree
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		const query = `UPDATE worktrees SET status=?,last_known_branch=?,created_branch=NULL,created_branch_oid=NULL,
 cleanup_diagnostic=NULL,updated_at_ms=? WHERE id=? AND status=?`
		result, err := tx.ExecContext(
			ctx,
			query,
			workspace.WorktreeStatusReady,
			branch,
			currentMs(),
			id,
			workspace.WorktreeStatusCreating,
		)
		if transitionErr := requireChange(result, err, workspace.ErrWorktreeBusy); transitionErr != nil {
			return transitionErr
		}
		tree, err = getWorktree(ctx, tx, id)
		return err
	})
	return tree, err
}

// SetWorktreeCleanupDiagnostic leaves an interrupted checkout visible for cleanup retry.
func (s *Service) SetWorktreeCleanupDiagnostic(ctx context.Context, id, diagnostic string) error {
	const query = `UPDATE worktrees SET cleanup_diagnostic=?,updated_at_ms=? WHERE id=? AND status=?`
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, query, diagnostic, currentMs(), id, workspace.WorktreeStatusCreating)
		return requireChange(result, err, workspace.ErrWorktreeBusy)
	})
}

// DeleteCreatingWorktree drops only a provisional entry after observed rollback.
func (s *Service) DeleteCreatingWorktree(ctx context.Context, id string) error {
	const query = `DELETE FROM worktrees WHERE id=? AND status=?`
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, query, id, workspace.WorktreeStatusCreating)
		return err
	})
}

// DeleteExternalWorktree forgets a checkout, preserving its chats and all disk state.
func (s *Service) DeleteExternalWorktree(ctx context.Context, key, id string) ([]string, mo.Option[string], error) {
	var affected []string
	var orphanedPath mo.Option[string]
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		tree, err := getWorktree(ctx, tx, id)
		if err != nil {
			return err
		}
		if tree.ProjectKey != key {
			return workspace.ErrWorktreeNotFound
		}
		if tree.Ownership != workspace.OwnershipExternal {
			return workspace.ErrWorktreeNotExternal
		}
		if guardErr := checkProjectWrite(ctx, tx, key); guardErr != nil {
			return guardErr
		}
		affected, err = s.work.CheckoutTaskIDs(ctx, tx, tree.Path, id)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM worktrees WHERE id=?`, id); err != nil {
			return err
		}
		orphaned, err := workspacetx.FilterOrphanedDirectoriesTx(ctx, tx, []string{tree.Path})
		if len(orphaned) != 0 {
			orphanedPath = mo.Some(tree.Path)
		}
		return err
	})
	if err != nil {
		return nil, mo.None[string](), fmt.Errorf("forget external checkout %q: %w", id, err)
	}
	return affected, orphanedPath, nil
}

// UpdateLastKnownBranch persists an observation only while the registry row is still ready.
func (s *Service) UpdateLastKnownBranch(ctx context.Context, id, branch string) error {
	const query = `UPDATE worktrees SET last_known_branch=?,updated_at_ms=? WHERE id=? AND status=?`
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, query, branch, currentMs(), id, workspace.WorktreeStatusReady)
		return err
	})
}
