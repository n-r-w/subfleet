package workspace

import (
	"context"
	"database/sql"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// AdmitWorktreeRemoval establishes the reversible exclusion without writing a stop receipt.
func (s *Service) AdmitWorktreeRemoval(ctx context.Context, key, id string) (wsuc.RemovalAdmission, error) {
	var admission wsuc.RemovalAdmission
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		tree, err := getWorktree(ctx, tx, id)
		if err != nil {
			return err
		}
		if tree.ProjectKey != key {
			return workspace.ErrWorktreeNotFound
		}
		if tree.Ownership != workspace.OwnershipManaged {
			return workspace.ErrWorktreeNotManaged
		}
		if tree.Status != workspace.WorktreeStatusReady &&
			(tree.Status != workspace.WorktreeStatusCreating || tree.CleanupDiagnostic.IsNone()) {
			return workspace.ErrWorktreeBusy
		}
		if guardErr := checkProjectWrite(ctx, tx, key); guardErr != nil {
			return guardErr
		}
		const guarded = `SELECT EXISTS(SELECT 1 FROM worktree_removal_guards WHERE worktree_id=? OR path=?)`
		var busy bool
		if guardErr := tx.QueryRowContext(ctx, guarded, id, tree.Path).Scan(&busy); guardErr != nil {
			return guardErr
		}
		if busy {
			return workspace.ErrWorktreeBusy
		}
		project, err := getProject(ctx, tx, key)
		if err != nil {
			return err
		}
		work, err := s.work.InspectCheckoutWork(ctx, tx, tree.Path, id)
		if err != nil {
			return err
		}
		if idleErr := work.CheckIdle(); idleErr != nil {
			return idleErr
		}
		const insert = `INSERT INTO worktree_removal_guards(worktree_id,path) VALUES(?,?)`
		if _, insertErr := tx.ExecContext(ctx, insert, id, tree.Path); insertErr != nil {
			return insertErr
		}
		admission = wsuc.RemovalAdmission{
			Project:    project,
			Worktree:   tree,
			NeedsDrain: len(work.IdleTaskIDs)+len(work.FailedTaskIDs)+len(work.IdleSessionIDs) != 0,
		}
		return nil
	})
	return admission, err
}

// ReleaseWorktreeRemovalGuard permits new admission after a failed preflight or teardown.
func (s *Service) ReleaseWorktreeRemovalGuard(ctx context.Context, id string) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error { return dropRemovalGuard(ctx, tx, id) })
}

// dropRemovalGuard removes only the named removal exclusion.
func dropRemovalGuard(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM worktree_removal_guards WHERE worktree_id=?`, id)
	return err
}

// requireRemovalGuard verifies that the admitted operation still owns this path.
func requireRemovalGuard(ctx context.Context, tx *sql.Tx, id, path string) error {
	const query = `SELECT EXISTS(SELECT 1 FROM worktree_removal_guards WHERE worktree_id=? AND path=?)`
	var held bool
	err := tx.QueryRowContext(ctx, query, id, path).Scan(&held)
	if err != nil {
		return err
	}
	if !held {
		return workspace.ErrWorktreeBusy
	}
	return nil
}

// AdmitCheckoutDrain revalidates the guarded checkout and selects local idle handles.
func (s *Service) AdmitCheckoutDrain(ctx context.Context, id, path string) (wsuc.CheckoutDrain, error) {
	var drain wsuc.CheckoutDrain
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := requireRemovalGuard(ctx, tx, id, path); err != nil {
			return err
		}
		var err error
		drain, err = s.work.AdmitCheckoutDrain(ctx, tx, path, id)
		return err
	})
	return drain, err
}

// VerifyCheckoutIdle prevents disk teardown while an admitted checkout still owns resources.
func (s *Service) VerifyCheckoutIdle(ctx context.Context, id, path string) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := requireRemovalGuard(ctx, tx, id, path); err != nil {
			return err
		}
		work, err := s.work.InspectCheckoutWork(ctx, tx, path, id)
		if err != nil {
			return err
		}
		if idleErr := work.CheckIdle(); idleErr != nil {
			return idleErr
		}
		if len(work.IdleTaskIDs)+len(work.IdleSessionIDs) != 0 {
			return workspace.ErrWorktreeBusy
		}
		return nil
	})
}

// FinalizeWorktreeRemoval retains the row for history and commits removal before branch deletion.
func (s *Service) FinalizeWorktreeRemoval(ctx context.Context, id, branch string) ([]string, error) {
	var affected []string
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		tree, err := getWorktree(ctx, tx, id)
		if err != nil {
			return err
		}
		if guardErr := requireRemovalGuard(ctx, tx, id, tree.Path); guardErr != nil {
			return guardErr
		}
		affected, err = s.work.CheckoutTaskIDs(ctx, tx, tree.Path, id)
		if err != nil {
			return err
		}
		const update = `UPDATE worktrees SET status=?,removed_at_ms=?,updated_at_ms=?,
 last_known_branch=coalesce(nullif(?,''),last_known_branch),cleanup_diagnostic=NULL,
 created_branch=NULL,created_branch_oid=NULL WHERE id=?`
		now := currentMs()
		if _, updateErr := tx.ExecContext(
			ctx,
			update,
			workspace.WorktreeStatusRemoved,
			now,
			now,
			branch,
			id,
		); updateErr != nil {
			return updateErr
		}
		return dropRemovalGuard(ctx, tx, id)
	})
	return affected, err
}

// TaskCheckout reads the original directory and the durable removal marker, if associated.
func (s *Service) TaskCheckout(ctx context.Context, id string) (wsuc.TaskCheckout, error) {
	const query = `WITH ` + taskroot.NavigationCTE + `
 SELECT n.origin_physical_cwd,w.id,coalesce(w.project_key,''),coalesce(w.status=?,0) FROM navigation_roots n
 LEFT JOIN orchestrators o ON o.id=n.id AND n.standalone=0 LEFT JOIN worktrees w ON w.id=o.worktree_id WHERE n.id=?`
	var result wsuc.TaskCheckout
	err := s.db.Reader.QueryRowContext(ctx, query, workspace.WorktreeStatusRemoved, id).
		Scan(&result.PhysicalCWD, &result.WorktreeID, &result.ProjectKey, &result.Removed)
	return result, replaceNoRows(err, chat.ErrUnknown)
}

// CheckoutGuarded reads the process-local launch exclusion on the writer connection.
func (s *Service) CheckoutGuarded(ctx context.Context, cwd string) (bool, error) {
	var guarded bool
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		var err error
		guarded, err = taskroot.CheckCheckoutGuarded(ctx, tx, cwd, mo.None[string]())
		return err
	})
	return guarded, err
}

// RegisteredTaskCheckout reads the visible task's own registered checkout, with no observed fallback.
func (s *Service) RegisteredTaskCheckout(ctx context.Context, id string) (checkout.TaskCheckout, error) {
	const query = `WITH ` + taskroot.VisibleRootsCTE + `
 SELECT coalesce(r.physical_cwd,''),w.id,coalesce(w.project_key,''),coalesce(w.status=?,0) FROM roots r
 LEFT JOIN orchestrators o ON o.id=r.id AND r.standalone=0 LEFT JOIN worktrees w ON w.id=o.worktree_id WHERE r.id=?`
	var result checkout.TaskCheckout
	err := s.db.Reader.QueryRowContext(ctx, query, workspace.WorktreeStatusRemoved, id).
		Scan(&result.PhysicalCWD, &result.WorktreeID, &result.ProjectKey, &result.Removed)
	return result, replaceNoRows(err, chat.ErrUnknown)
}
