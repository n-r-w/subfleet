package taskroot

import (
	"context"
	"database/sql"
	"path/filepath"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// InitGuardSQL creates the process-local lifecycle exclusion set on the single writer connection.
const InitGuardSQL = `CREATE TEMP TABLE task_lifecycle_guards (id TEXT PRIMARY KEY NOT NULL) WITHOUT ROWID`

// InitWorktreeGuardSQL creates process-local worktree removal exclusions.
const InitWorktreeGuardSQL = `CREATE TEMP TABLE IF NOT EXISTS worktree_removal_guards (
 worktree_id TEXT PRIMARY KEY NOT NULL, path TEXT NOT NULL
)`

// InitProjectDeletionGuardSQL creates process-local project deletion exclusions.
const InitProjectDeletionGuardSQL = `CREATE TEMP TABLE IF NOT EXISTS project_deletion_guards (
 project_key TEXT PRIMARY KEY NOT NULL
)`

// CheckCheckoutGuarded reports whether removal or provisioning excludes a checkout.
func CheckCheckoutGuarded(
	ctx context.Context,
	tx *sql.Tx,
	physicalCWD string,
	worktreeID mo.Option[string],
) (bool, error) {
	// Match a literal prefix including the separator, not a LIKE pattern.
	const query = `WITH guarded(id, path) AS (
  SELECT worktree_id, path FROM worktree_removal_guards
  UNION ALL
  SELECT id, path FROM worktrees WHERE status = ?1
 )
 SELECT EXISTS (
  SELECT 1 FROM guarded WHERE id = ?2 OR path = ?3
  OR instr(?3, rtrim(path, ?4) || ?4) = 1
 )`
	var guarded bool
	err := tx.QueryRowContext(ctx, query, workspace.WorktreeStatusCreating, worktreeID, physicalCWD,
		string(filepath.Separator)).Scan(&guarded)
	return guarded, err
}

// CheckProjectDeleting reports whether project deletion excludes a registry write.
func CheckProjectDeleting(ctx context.Context, tx *sql.Tx, projectKey string) (bool, error) {
	const query = `SELECT EXISTS(SELECT 1 FROM project_deletion_guards WHERE project_key = ?)`
	var deleting bool
	err := tx.QueryRowContext(ctx, query, projectKey).Scan(&deleting)
	return deleting, err
}

// CheckGuard rejects concurrent lifecycle and command admissions within the writer transaction.
func CheckGuard(ctx context.Context, tx *sql.Tx, id string) error {
	const query = `SELECT EXISTS(SELECT 1 FROM task_lifecycle_guards WHERE id=?)`
	return checkGuard(tx.QueryRowContext(ctx, query, id))
}

// ownerGuardQuery checks exclusions on the root registration.
const ownerGuardQuery = BoundOwnerLineageCTE + ` SELECT EXISTS(SELECT 1 FROM lineage l
 JOIN orchestrators root ON root.id=l.id
 LEFT JOIN task_lifecycle_guards guard ON guard.id=root.id
 WHERE l.parent IS NULL AND (guard.id IS NOT NULL OR root.archived_at_ms IS NOT NULL))`

// CheckOwnerGuard checks a delegated owner's full root, not just its immediate parent.
func CheckOwnerGuard(ctx context.Context, tx *sql.Tx, owner string) error {
	return checkGuard(tx.QueryRowContext(ctx, ownerGuardQuery, owner))
}

// checkGuard translates an exclusion into the shared stop admission error.
func checkGuard(row *sql.Row) error {
	var held bool
	if err := row.Scan(&held); err != nil {
		return err
	}
	if held {
		return branch.ErrFenced
	}
	return nil
}

// Guard excludes admissions until the owning lifecycle transaction finalizes or aborts.
func Guard(ctx context.Context, tx *sql.Tx, id string) error {
	const query = `INSERT OR IGNORE INTO task_lifecycle_guards(id) VALUES(?)`
	result, err := tx.ExecContext(ctx, query, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return branch.ErrFenced
	}
	return nil
}

// Unguard drops only the exclusion for the operation's originally admitted root.
func Unguard(ctx context.Context, tx *sql.Tx, id string) error {
	const query = `DELETE FROM task_lifecycle_guards WHERE id=?`
	_, err := tx.ExecContext(ctx, query, id)
	return err
}
