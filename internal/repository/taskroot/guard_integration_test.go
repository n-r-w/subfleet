//go:build integration

package taskroot_test

import (
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
)

// TestWorkspaceGuards checks writer-local exclusion by checkout identity or path and project identity.
func TestWorkspaceGuards(t *testing.T) {
	t.Parallel()
	// Arrange a writer with both temporary guards and persistent worktrees in each lifecycle state.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const fixtures = `
INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms) VALUES('p','project','/repo',1,1);
INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms,removed_at_ms)
 VALUES ('building','p','/building','managed','creating',1,1,NULL),
        ('ready','p','/ready','managed','ready',1,1,NULL),
        ('removed','p','/removed','managed','removed',1,1,1);
INSERT INTO worktree_removal_guards VALUES('removing','/wt'), ('special','/wild_%');
INSERT INTO project_deletion_guards VALUES('p');`
		_, err := tx.ExecContext(ctx, fixtures)
		return err
	}))

	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		cases := []struct {
			path, id string
			guarded  bool
		}{
			{"/wt", "", true},
			{"/wt/a/b", "", true},
			{"/wt-2", "", false},
			{"/outside", "removing", true},
			{"", "removing", true},
			{"/building", "", true},
			{"/building/a", "", true},
			{"/outside", "building", true},
			{"/building-two", "", false},
			{"/ready", "ready", false},
			{"/removed", "removed", false},
			{"/wild_%/sub", "", true},
			{"/wildXX/sub", "", false},
			{"", "", false},
		}
		for _, tc := range cases {
			// Act by checking each path and optional worktree ID.
			guarded, checkErr := taskroot.CheckCheckoutGuarded(ctx, tx, tc.path, mo.EmptyableToOption(tc.id))
			// Assert that only removal and creating worktree matches are excluded.
			require.NoError(t, checkErr)
			require.Equal(t, tc.guarded, guarded, "path=%q id=%q", tc.path, tc.id)
		}
		for _, key := range []string{"p", "other"} {
			// Act by checking a guarded or unrelated project.
			deleting, checkErr := taskroot.CheckProjectDeleting(ctx, tx, key)
			// Assert that exclusion is scoped to the exact project.
			require.NoError(t, checkErr)
			require.Equal(t, key == "p", deleting)
		}
		return nil
	}))
}
