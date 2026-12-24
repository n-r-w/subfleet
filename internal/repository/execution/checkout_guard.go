package execution

import (
	"context"
	"database/sql"
	"path/filepath"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
)

// checkExecutionCheckout rejects pending checkout mutations and durable removals on the writer.
func checkExecutionCheckout(
	ctx context.Context,
	tx *sql.Tx,
	physicalCWD string,
	worktreeID mo.Option[string],
) error {
	guarded, err := taskroot.CheckCheckoutGuarded(ctx, tx, physicalCWD, worktreeID)
	if err != nil {
		return err
	}
	if guarded {
		return workspace.ErrWorktreeBusy
	}
	const query = `SELECT EXISTS(
 SELECT 1 FROM worktrees WHERE status = ?1
 AND (id = ?2 OR path = ?3 OR instr(?3, rtrim(path, ?4) || ?4) = 1)
)`
	var removed bool
	err = tx.QueryRowContext(ctx, query, workspace.WorktreeStatusRemoved, worktreeID, physicalCWD,
		string(filepath.Separator)).Scan(&removed)
	if err != nil {
		return err
	}
	if removed {
		return workspace.ErrWorktreeRemoved
	}
	return nil
}

// checkOwnerCheckout checks a delegated target and its root task's durable checkout binding.
func checkOwnerCheckout(ctx context.Context, tx *sql.Tx, owner, physicalCWD string) error {
	const query = `SELECT (
 SELECT root.worktree_id FROM task_owners own
 JOIN orchestrators root ON root.id = own.task_id WHERE own.owner_id = ?
)`
	var worktreeID mo.Option[string]
	if err := tx.QueryRowContext(ctx, query, owner).Scan(&worktreeID); err != nil {
		return err
	}
	return checkExecutionCheckout(ctx, tx, physicalCWD, worktreeID)
}
