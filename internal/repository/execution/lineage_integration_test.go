//go:build integration

package execution

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"

	"github.com/n-r-w/subfleet/internal/testutil/lineagetest"
)

// TestOwnerCheckoutLineage checks indexed ancestry and root resolution across two delegations.
func TestOwnerCheckoutLineage(t *testing.T) {
	t.Parallel()
	// Arrange a migrated writer with a nested caller.
	ctx := t.Context()
	lineagetest.Writer(t, func(tx *sql.Tx) {
		lineagetest.Plan(t, tx, ownerCheckoutQuery, []string{"orchestrators"}, "leaf")
		// Act and assert admission without a root checkout.
		require.NoError(t, checkOwnerCheckout(ctx, tx, "leaf", "/outside"))
		// Arrange a removed checkout reachable only by the inherited binding.
		lineagetest.Exec(
			t,
			tx,
			`INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms) VALUES('p','project','/repo',1,1);
INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms,removed_at_ms)
 VALUES ('removed','p','/removed','managed','removed',1,1,1);
UPDATE orchestrators SET worktree_id='removed' WHERE id='root';`,
		)
		// Act and assert removal, then the higher priority checkout exclusion.
		require.ErrorIs(t, checkOwnerCheckout(ctx, tx, "leaf", "/outside"), workspace.ErrWorktreeRemoved)
		lineagetest.Exec(t, tx, "INSERT INTO worktree_removal_guards VALUES('other','/outside')")
		require.ErrorIs(t, checkOwnerCheckout(ctx, tx, "leaf", "/outside"), workspace.ErrWorktreeBusy)
	})
}
