//go:build integration

package workspacetx_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
)

// TestFilterOrphanedDirectoriesTx keeps exact directory owners visible within the deletion transaction.
func TestFilterOrphanedDirectoriesTx(t *testing.T) {
	t.Parallel()
	// Arrange each kind of owner, including a delegated member of a visible task and an archived task.
	const fixtures = `
INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms) VALUES('p','project','/repo',1,1);
INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms,removed_at_ms) VALUES
 ('ready','p','/ready','external','ready',1,1,NULL),
 ('creating','p','/creating','managed','creating',1,1,NULL),
 ('removed','p','/removed','managed','removed',1,1,1);
INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd,archived_at_ms) VALUES
 ('visible','visible',1,'/chat',NULL), ('archived','archived',1,'/archive',2),
 ('invisible','invisible',1,'/invisible',NULL);
INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('visible','test'),('archived','test');
INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('parent','visible','parent','agent','backend','driver','user','/chat','/chat',
         'parent','done',0,0,'h','1',1,1,1,'{}','{}');
INSERT INTO orchestrators(id,token_hash,initialized_at_ms,parent_session_id,physical_cwd)
 VALUES ('child','child',2,'parent','/child-registration');
INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('member','child','member','agent','backend','driver','user','/ready/sub','/ready/sub',
         'member','done',0,0,'h','1',2,2,2,'{}','{}');`
	db := openRegistry(t, fixtures)
	ctx := t.Context()
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		// Act on candidate paths before deleting anything in this transaction.
		paths, err := workspacetx.FilterOrphanedDirectoriesTx(ctx, tx, []string{
			"/repo", "/repo-copy", "/repo/src", "/ready", "/ready/sub", "/chat", "/archive", "/creating", "/removed",
			"/invisible", "/child-registration", "/repo/src", "",
		})
		// Assert visible owners preserve only exact paths, with no duplicates or empty paths returned.
		require.NoError(t, err)
		require.ElementsMatch(
			t,
			[]string{"/repo-copy", "/repo/src", "/removed", "/invisible", "/child-registration"},
			paths,
		)

		// Act by removing the ready registration without removing the session under it.
		_, err = tx.ExecContext(ctx, `DELETE FROM worktrees WHERE id='ready'`)
		require.NoError(t, err)
		paths, err = workspacetx.FilterOrphanedDirectoriesTx(ctx, tx, []string{"/ready", "/ready/sub"})
		// Assert the uncommitted deletion releases the exact root but not the independently owned descendant.
		require.NoError(t, err)
		require.Equal(t, []string{"/ready"}, paths)
		return nil
	}))
}
