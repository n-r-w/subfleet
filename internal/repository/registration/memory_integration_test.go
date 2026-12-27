//go:build integration

package registration_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
)

// TestManagedIdentityLineage verifies canonical root ownership through nested delegation.
func TestManagedIdentityLineage(t *testing.T) {
	t.Parallel()
	// Arrange managed and external task trees with children in unrelated directories.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	managedKey := projectid.Key("/managed/.git", "/managed")
	externalKey := projectid.Key("", "/external")
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, seedErr := tx.ExecContext(ctx, `
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd,git_common_dir)
 VALUES ('managed',1,'/managed','/managed/.git'),('external',1,'/external',NULL);
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('managed','fixture');
 INSERT INTO projects(key,name,root_path,git_common_dir,created_at_ms,updated_at_ms,memory_excluded)
 VALUES (?,'Managed','/managed','/managed/.git',1,1,1)`, managedKey)
		if seedErr != nil {
			return seedErr
		}
		const session = `INSERT INTO sessions
 (id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,status,prompt_number,
 last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,turn_started_at_ms,
 launch_settings_json,driver_launch_json,execution_revision,attempt_id)
 VALUES (?,?,'sf-1','worker','backend','driver','parent','/child','/child','fixture','running',1,0,'h','1',1,1,1,1,
 '{"depth":1}','{}',1,1)`
		if _, seedErr = tx.ExecContext(ctx, session, "sf-1", "managed"); seedErr != nil {
			return seedErr
		}
		if _, seedErr = tx.ExecContext(
			ctx,
			`INSERT INTO orchestrators(id,initialized_at_ms,parent_session_id) VALUES ('child-owner',1,'sf-1')`,
		); seedErr != nil {
			return seedErr
		}
		if _, seedErr = tx.ExecContext(ctx, session, "sf-2", "child-owner"); seedErr != nil {
			return seedErr
		}
		_, seedErr = tx.ExecContext(ctx, session, "sf-3", "external")
		return seedErr
	}))
	svc := orchestrator.New(registration.New(db), nil, live.New(), time.Now)

	// Act and assert that the verified managed root reports the durable project policy.
	key, excluded, err := svc.ResolveManagedRoot(ctx, "managed")
	require.NoError(t, err)
	require.Equal(t, managedKey, key)
	require.True(t, excluded)
	_, _, err = svc.ResolveManagedRoot(ctx, "external")
	require.ErrorIs(t, err, memory.ErrTargetNotFound)
	_, _, err = svc.ResolveManagedRoot(ctx, "missing")
	require.ErrorIs(t, err, memory.ErrTargetNotFound)

	// Act and assert a canceled durable lookup retains its storage error instead of denying access as if absent.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, err = svc.ResolveManagedRoot(canceled, "managed")
	require.ErrorIs(t, err, context.Canceled)

	for _, id := range []string{"sf-1", "sf-2", "sf-3"} {
		// Act through the same acceptance path used by delegated MCP callers.
		identity, identifyErr := svc.Identify(ctx, mo.Some(id))
		// Assert immediate origin is unchanged and root identity comes from the task tree.
		require.NoError(t, identifyErr)
		require.Equal(t, "/child", identity.Origin.PhysicalCWD)
		if id == "sf-3" {
			require.True(t, identity.ManagedRootID.IsNone())
			require.Equal(t, externalKey, identity.RootProjectKey)
			require.False(t, identity.RootProjectExcluded)
		} else {
			require.Equal(t, "managed", identity.ManagedRootID.OrEmpty())
			require.Equal(t, managedKey, identity.RootProjectKey)
			require.True(t, identity.RootProjectExcluded)
		}
	}
}
