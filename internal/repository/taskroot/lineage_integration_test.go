//go:build integration

package taskroot_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/testutil/lineagetest"
)

// TestOwnerGuardLineage checks indexed ancestry and root resolution across two delegations.
func TestOwnerGuardLineage(t *testing.T) {
	t.Parallel()
	// Arrange a migrated writer with a nested caller.
	ctx := t.Context()
	lineagetest.Writer(t, func(tx *sql.Tx) {
		lineagetest.Plan(t, tx, taskroot.OwnerGuardSQL, []string{"orchestrators"}, "leaf")
		// Act and assert admission before and during a temporary exclusion.
		require.NoError(t, taskroot.CheckOwnerGuard(ctx, tx, "leaf"))
		require.NoError(t, taskroot.Guard(ctx, tx, "root"))
		require.ErrorIs(t, taskroot.CheckOwnerGuard(ctx, tx, "leaf"), branch.ErrFenced)
		require.NoError(t, taskroot.Unguard(ctx, tx, "root"))
		// Act and assert the durable archive fence without a temporary guard.
		lineagetest.Exec(t, tx, "UPDATE orchestrators SET archived_at_ms=1 WHERE id='root'")
		require.ErrorIs(t, taskroot.CheckOwnerGuard(ctx, tx, "leaf"), branch.ErrFenced)
		require.ErrorIs(t, taskroot.CheckOwnerGuard(ctx, tx, "root"), branch.ErrFenced)
	})
}
