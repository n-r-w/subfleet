package taskroot

import (
	"context"
	"database/sql"

	"github.com/n-r-w/subfleet/internal/domain/branch"
)

// InitGuardSQL creates the process-local lifecycle exclusion set on the single writer connection.
const InitGuardSQL = `CREATE TEMP TABLE task_lifecycle_guards (id TEXT PRIMARY KEY NOT NULL) WITHOUT ROWID`

// CheckGuard rejects concurrent lifecycle and command admissions within the writer transaction.
func CheckGuard(ctx context.Context, tx *sql.Tx, id string) error {
	const query = `SELECT EXISTS(SELECT 1 FROM task_lifecycle_guards WHERE id=?)`
	return checkGuard(tx.QueryRowContext(ctx, query, id))
}

// CheckOwnerGuard checks a delegated owner's full root, not just its immediate parent.
func CheckOwnerGuard(ctx context.Context, tx *sql.Tx, owner string) error {
	const query = `SELECT EXISTS(SELECT 1 FROM task_owners own
 JOIN orchestrators root ON root.id=own.task_id
 LEFT JOIN task_lifecycle_guards guard ON guard.id=root.id
 WHERE own.owner_id=? AND (guard.id IS NOT NULL OR root.archived_at_ms IS NOT NULL))`
	return checkGuard(tx.QueryRowContext(ctx, query, owner))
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
	if err := CheckGuard(ctx, tx, id); err != nil {
		return err
	}
	const query = `INSERT INTO task_lifecycle_guards(id) VALUES(?)`
	_, err := tx.ExecContext(ctx, query, id)
	return err
}

// Unguard drops only the exclusion for the operation's originally admitted root.
func Unguard(ctx context.Context, tx *sql.Tx, id string) error {
	const query = `DELETE FROM task_lifecycle_guards WHERE id=?`
	_, err := tx.ExecContext(ctx, query, id)
	return err
}
