//go:build integration

package workspace_test

import (
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	projectgroupuc "github.com/n-r-w/subfleet/internal/usecase/projectgroup"
)

// TestProjectGroupCatalogCRUDAndCounts verifies catalog CRUD, Unicode duplicates, origin counts, and cascades.
func TestProjectGroupCatalogCRUDAndCounts(t *testing.T) {
	t.Parallel()
	// Arrange a durable repository with groups and explicit, observed, hidden, and pathless projects.
	ctx := t.Context()
	repo, db, p1 := registry(t)

	work, err := repo.CreateGroup(ctx, projectgroupuc.CreateGroupInput{
		ID:   "grp_work",
		Name: "Work",
	})
	require.NoError(t, err)
	require.Equal(t, "Work", work.Group.Name)
	require.Zero(t, work.ProjectCount)

	infra, err := repo.CreateGroup(ctx, projectgroupuc.CreateGroupInput{
		ID:   "grp_infra",
		Name: "infra",
	})
	require.NoError(t, err)
	cyrillic, err := repo.CreateGroup(ctx, projectgroupuc.CreateGroupInput{
		ID:   "grp_ru",
		Name: "Работа",
	})
	require.NoError(t, err)

	// Act and assert ASCII and Unicode case-folded duplicate creations are rejected.
	_, err = repo.CreateGroup(ctx, projectgroupuc.CreateGroupInput{
		ID:   "grp_dup1",
		Name: "WORK",
	})
	require.ErrorIs(t, err, projectgroup.ErrDuplicateName)
	_, err = repo.CreateGroup(ctx, projectgroupuc.CreateGroupInput{
		ID:   "grp_dup2",
		Name: "РАБОТА",
	})
	require.ErrorIs(t, err, projectgroup.ErrDuplicateName)

	// Arrange two explicit projects: p1 in Work + infra, p2 unassigned, plus a hidden implicit-only project.
	p1.DisplayName = mo.Some("zeta-app")
	_, p1Groups, err := repo.UpsertExplicitProject(ctx, p1, []string{work.Group.ID, infra.Group.ID}, false)
	require.NoError(t, err)
	require.Equal(t, []string{infra.Group.ID, work.Group.ID}, p1Groups)

	p2 := workspace.Project{
		MemoryExcluded: false,
		Key:            projectid.Key("", "/explicit-ungrouped"),
		DisplayName:    mo.Some("Alpha"),
		Name:           "explicit-ungrouped",
		RootPath:       "/explicit-ungrouped",
		GitCommonDir:   mo.None[string](),
		Explicit:       true,
		SetupScript:    mo.None[string](),
		CreatedAtMs:    10,
		UpdatedAtMs:    10,
	}
	_, _, err = repo.UpsertExplicitProject(ctx, p2, nil, false)
	require.NoError(t, err)

	// Hidden implicit-only project (memory_excluded=1, explicit=0, no chats/worktrees/script) must not inflate totals.
	hidden := workspace.Project{
		MemoryExcluded: true,
		Key:            projectid.Key("", "/hidden-implicit"),
		DisplayName:    mo.None[string](),
		Name:           "hidden-implicit",
		RootPath:       "/hidden-implicit",
		GitCommonDir:   mo.None[string](),
		Explicit:       false,
		SetupScript:    mo.None[string](),
		CreatedAtMs:    10,
		UpdatedAtMs:    10,
	}
	_, err = repo.UpdateMemoryExclusion(ctx, hidden, true)
	require.NoError(t, err)

	// Arrange an unregistered observed directory chat and a pathless external chat.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const seed = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd,git_common_dir)
 VALUES ('orch_obs','t1',10,'/observed-dir',''),('orch_pathless','t2',20,'','');
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('orch_obs','cfg');
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('sess_pathless','orch_pathless','loc','','','','','','','','finished',0,0,'','',20,20,20,'{}','{}');`
		_, writeErr := tx.ExecContext(ctx, seed)
		return writeErr
	}))

	// Arrange a third explicit project in Work to test case-insensitive ProjectNames sorting.
	p3 := workspace.Project{
		MemoryExcluded: false,
		Key:            projectid.Key("", "/beta"),
		DisplayName:    mo.Some("Beta"),
		Name:           "beta",
		RootPath:       "/beta",
		GitCommonDir:   mo.None[string](),
		Explicit:       true,
		SetupScript:    mo.None[string](),
		CreatedAtMs:    10,
		UpdatedAtMs:    10,
	}
	_, _, err = repo.UpsertExplicitProject(ctx, p3, []string{work.Group.ID}, false)
	require.NoError(t, err)

	// Act by listing the full catalog.
	catalog, err := repo.ListGroups(ctx)

	// Assert alphabetical group order, sorted project names, and distinct ungrouped/total counts
	// (distinct visible projects: p1, p2, p3, observed-dir, pathless = 5 total; p2, observed-dir, pathless = 3 ungrouped).
	require.NoError(t, err)
	require.Equal(t, 5, catalog.TotalProjectCount)
	require.Equal(t, 3, catalog.UngroupedCount)
	require.Len(t, catalog.Groups, 3)
	require.Equal(t, infra.Group.ID, catalog.Groups[0].Group.ID)
	require.Equal(t, 1, catalog.Groups[0].ProjectCount)
	require.Equal(t, []string{"zeta-app"}, catalog.Groups[0].ProjectNames)
	require.Equal(t, work.Group.ID, catalog.Groups[1].Group.ID)
	require.Equal(t, 2, catalog.Groups[1].ProjectCount)
	require.Equal(t, []string{"Beta", "zeta-app"}, catalog.Groups[1].ProjectNames)
	require.Equal(t, cyrillic.Group.ID, catalog.Groups[2].Group.ID)
	require.Zero(t, catalog.Groups[2].ProjectCount)

	// Act by renaming Work, verifying duplicate rejection, missing-ID rejection, and preserved memberships.
	_, err = repo.UpdateGroup(ctx, projectgroupuc.UpdateGroupInput{
		ID:   "grp_missing",
		Name: "Nope",
	})
	require.ErrorIs(t, err, projectgroup.ErrNotFound)
	_, err = repo.UpdateGroup(ctx, projectgroupuc.UpdateGroupInput{
		ID:   work.Group.ID,
		Name: "INFRA",
	})
	require.ErrorIs(t, err, projectgroup.ErrDuplicateName)
	renamed, err := repo.UpdateGroup(ctx, projectgroupuc.UpdateGroupInput{
		ID:   work.Group.ID,
		Name: "Work-Core",
	})
	require.NoError(t, err)
	require.Equal(t, "Work-Core", renamed.Group.Name)
	require.Equal(t, 2, renamed.ProjectCount)
	require.Equal(t, []string{"Beta", "zeta-app"}, renamed.ProjectNames)

	// Act by deleting Work-Core and assert ClearedCount=2 while projects remain intact.
	_, err = repo.DeleteGroup(ctx, "grp_missing")
	require.ErrorIs(t, err, projectgroup.ErrNotFound)
	deleted, err := repo.DeleteGroup(ctx, work.Group.ID)
	require.NoError(t, err)
	require.Equal(t, projectgroupuc.DeleteOutput{
		DeletedID:    work.Group.ID,
		ClearedCount: 2,
	}, deleted)

	_, p1AfterDelete, err := repo.GetProjectWithGroups(ctx, p1.Key)
	require.NoError(t, err)
	require.Equal(t, []string{infra.Group.ID}, p1AfterDelete)
	_, p3AfterDelete, err := repo.GetProjectWithGroups(ctx, p3.Key)
	require.NoError(t, err)
	require.Empty(t, p3AfterDelete)

	// Act by deleting p1 via DeleteProjectRegistryTx and assert its remaining infra membership cascades away.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		removed, delErr := workspacetx.DeleteProjectRegistryTx(ctx, tx, p1.Key)
		require.NoError(t, delErr)
		require.True(t, removed)
		memberships, loadErr := workspacetx.LoadProjectGroupMembershipsTx(ctx, tx)
		require.NoError(t, loadErr)
		require.Empty(t, memberships)
		return nil
	}))
}

// TestProjectGeneralAndRegistrationGroupAtomicity verifies rollback, explicit-only guards, and snapshot consistency.
func TestProjectGeneralAndRegistrationGroupAtomicity(t *testing.T) {
	t.Parallel()
	// Arrange a durable repository with two project groups.
	ctx := t.Context()
	repo, db, p := registry(t)
	g1, err := repo.CreateGroup(ctx, projectgroupuc.CreateGroupInput{
		ID:   "grp_1",
		Name: "One",
	})
	require.NoError(t, err)
	g2, err := repo.CreateGroup(ctx, projectgroupuc.CreateGroupInput{
		ID:   "grp_2",
		Name: "Two",
	})
	require.NoError(t, err)

	// Act and assert ValidateProjectGroupIDs succeeds for existing IDs and fails for unknown IDs.
	require.NoError(t, repo.ValidateProjectGroupIDs(ctx, []string{g2.Group.ID, g1.Group.ID}))
	require.ErrorIs(
		t,
		repo.ValidateProjectGroupIDs(ctx, []string{g1.Group.ID, "grp_missing"}),
		projectgroup.ErrNotFound,
	)

	// Act and assert AddProject (ignoreMissing=false) rolls back the project insert when a group is missing.
	_, _, err = repo.UpsertExplicitProject(ctx, p, []string{g1.Group.ID, "grp_missing"}, false)
	require.ErrorIs(t, err, projectgroup.ErrNotFound)
	_, err = repo.GetProject(ctx, p.Key)
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)

	// Act and assert UpdateProjectGeneral rejects group assignment on missing or observed projects without inserting.
	_, _, err = repo.UpdateProjectGeneral(ctx, p, mo.Some("ShouldNotWrite"), mo.Some([]string{g1.Group.ID}))
	require.ErrorIs(t, err, workspace.ErrProjectNotRegistered)
	_, err = repo.GetProject(ctx, p.Key)
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)

	// Act by doing a display-name-only UpdateProjectGeneral on an observed project (non-promoting).
	namedObserved, observedGroups, err := repo.UpdateProjectGeneral(ctx, p, mo.Some("Observed"), mo.None[[]string]())
	require.NoError(t, err)
	require.False(t, namedObserved.Explicit)
	require.Equal(t, mo.Some("Observed"), namedObserved.DisplayName)
	require.Empty(t, observedGroups)

	// Act and assert group assignment on an explicit=0 row is still rejected with ErrProjectNotRegistered.
	_, _, err = repo.UpdateProjectGeneral(ctx, namedObserved, mo.None[string](), mo.Some([]string{g1.Group.ID}))
	require.ErrorIs(t, err, workspace.ErrProjectNotRegistered)

	// Act by registering with ignoreMissing=true (mid-clone surviving groups) and asserting surviving subset commits.
	saved, committed, err := repo.UpsertExplicitProject(ctx, p, []string{g1.Group.ID, "grp_deleted_mid_clone"}, true)
	require.NoError(t, err)
	require.True(t, saved.Explicit)
	require.Equal(t, []string{g1.Group.ID}, committed)

	// Act by sending an atomic General update with a new name and a missing group ID; assert the name rolls back too.
	_, _, err = repo.UpdateProjectGeneral(ctx, saved, mo.Some("RolledBack"), mo.Some([]string{g2.Group.ID, "grp_gone"}))
	require.ErrorIs(t, err, projectgroup.ErrNotFound)
	afterRollback, groupsAfterRollback, err := repo.GetProjectWithGroups(ctx, p.Key)
	require.NoError(t, err)
	require.Equal(t, mo.Some("Observed"), afterRollback.DisplayName)
	require.Equal(t, []string{g1.Group.ID}, groupsAfterRollback)

	// Act by committing both display name clear and replacement groups atomically.
	updated, updatedGroups, err := repo.UpdateProjectGeneral(
		ctx,
		saved,
		mo.Some("   "),
		mo.Some([]string{g2.Group.ID, g1.Group.ID}),
	)
	require.NoError(t, err)
	require.True(t, updated.DisplayName.IsNone())
	require.Equal(t, []string{g1.Group.ID, g2.Group.ID}, updatedGroups)

	// Act by updating setup script and asserting snapshot-consistent group IDs are returned.
	withScript, scriptGroups, err := repo.UpdateSetupScript(ctx, saved, mo.Some("echo ok"))
	require.NoError(t, err)
	require.Equal(t, mo.Some("echo ok"), withScript.SetupScript)
	require.Equal(t, []string{g1.Group.ID, g2.Group.ID}, scriptGroups)

	// Assert LoadProjectGroupMembershipsTx reads sorted memberships across projects.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		all, loadErr := workspacetx.LoadProjectGroupMembershipsTx(ctx, tx)
		require.NoError(t, loadErr)
		require.Equal(t, map[string][]string{p.Key: {g1.Group.ID, g2.Group.ID}}, all)
		return nil
	}))
}
