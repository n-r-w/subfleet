//go:build integration

package execution_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
	dbstate "github.com/n-r-w/subfleet/internal/repository/sqlite"
	registry "github.com/n-r-w/subfleet/internal/repository/workspace"
	execuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	lifeuc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// TestMigration28MemoryExclusion verifies upgrade defaults, registry writes, and readback after promotion.
func TestMigration28MemoryExclusion(t *testing.T) {
	t.Parallel()
	// Arrange a migration-27 database and an existing Git project.
	ctx := t.Context()
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 27)
	require.NoError(t, err)
	_, err = writer.ExecContext(
		ctx,
		`INSERT INTO projects(key,name,root_path,git_common_dir,created_at_ms,updated_at_ms)
 VALUES ('git','Git','/git','/git/.git',1,1)`,
	)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	// Act by upgrading through the normal daemon database open.
	db, err := dbstate.New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	projects := registry.New(db, nil)

	// Assert existing records retain their label and default to inclusion.
	git, err := projects.GetProject(ctx, "git")
	require.NoError(t, err)
	require.Equal(t, "Git", git.Label())
	require.True(t, git.DisplayName.IsNone())
	var excluded int
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT memory_excluded FROM projects WHERE key='git'`).Scan(&excluded),
	)
	require.Zero(t, excluded)
	require.False(t, git.MemoryExcluded)
	git, err = projects.UpdateMemoryExclusion(ctx, git, true)
	require.NoError(t, err)
	require.True(t, git.MemoryExcluded)
	require.Equal(t, "/git/.git", git.GitCommonDir.OrEmpty())
	require.EqualValues(t, 1, git.CreatedAtMs)
	require.False(t, git.Explicit)

	// Arrange a non-Git directory with no prior registry row.
	const path = "/missing-workspace"
	project := workspace.Project{
		Key:            projectid.Key("", path),
		Name:           "Directory",
		RootPath:       path,
		GitCommonDir:   mo.None[string](),
		Explicit:       true,
		DisplayName:    mo.None[string](),
		SetupScript:    mo.None[string](),
		CreatedAtMs:    0,
		UpdatedAtMs:    0,
		MemoryExcluded: false,
	}

	// Act by excluding it before any launch or registration.
	saved, err := projects.UpdateMemoryExclusion(ctx, project, true)
	// Assert the write is non-promoting and binds SQL NULL for the non-Git directory.
	require.NoError(t, err)
	require.True(t, saved.MemoryExcluded)
	require.False(t, saved.Explicit)
	var isNull bool
	require.NoError(t, db.Reader.QueryRowContext(ctx,
		`SELECT git_common_dir IS NULL FROM projects WHERE key=?`, project.Key).Scan(&isNull))
	require.True(t, isNull)

	// Act by naming the implicit project before a launch with the original folder metadata.
	const label = "Team workspace"
	_, _, err = projects.UpdateProjectGeneral(ctx, saved, mo.Some(label), mo.None[[]string]())
	require.NoError(t, err)

	// Act by launching a managed chat in that project and replaying backfill.
	launch := store.New(db, nil)
	receipt, err := launch.ReserveChat(ctx,
		chat.Intent{
			ID:     "memory-migration-launch",
			Kind:   chat.Create,
			Target: "",
			Digest: "launch",
		},
		execuc.Reservation{
			Configuration: "Review",
			Settings:      execuc.ManagedSettings{},
			Run:           mo.None[workflow.Run](),
			Origin: delegation.Origin{
				Initiator:    "orchestrator",
				CWD:          path,
				PhysicalCWD:  path,
				GitCommonDir: mo.None[string](),
			},
			Project:    project,
			WorktreeID: mo.None[string](),
		}, "memory-migration-verifier")
	require.NoError(t, err)
	require.True(t, receipt.Registered)
	require.NoError(t, projects.BackfillProjects(ctx, []wsuc.BackfillProject{{Project: project, ResolvedMain: false}}))
	// Assert registry and checkout readbacks preserve the name and policy after both writes.
	saved, err = projects.GetProject(ctx, project.Key)
	require.NoError(t, err)
	require.Equal(t, label, saved.Label())
	require.True(t, saved.Explicit)
	require.True(t, saved.MemoryExcluded)
	require.True(t, saved.GitCommonDir.IsNone())
	navigation, err := inspection.New(db.Reader).ListTaskRows(ctx, nil)
	require.NoError(t, err)
	require.Contains(t, navigation.Registry.Projects, saved)

	// Act by looking up lifecycle metadata after archiving the launched chat.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(
			ctx,
			`UPDATE orchestrators SET archived_at_ms=2 WHERE id=?`,
			receipt.Receipt.TaskID,
		)
		return updateErr
	}))
	lifecycleService := lifeuc.New(lifecycle.New(db, nil), nil, nil, nil, nil, nil, nil)
	summary, err := lifecycleService.ProjectSummary(ctx, project.Key)
	// Assert lifecycle uses the same durable exclusion for archived projects.
	require.NoError(t, err)
	require.Equal(t, label, summary.Project.Name)
	require.True(t, summary.Project.MemoryExcluded)
	require.Equal(t, 1, summary.ArchivedCount)
}

// TestArchivedMemoryProjectOrigin verifies the historical fallback without a Git or filesystem dependency.
func TestArchivedMemoryProjectOrigin(t *testing.T) {
	t.Parallel()
	// Arrange an archived managed root whose recorded directory has no registry row.
	ctx := t.Context()
	db, err := dbstate.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const path = "/missing-archived-memory-project"
	key := projectid.Key("", path)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, seedErr := tx.ExecContext(ctx, `
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd,archived_at_ms) VALUES ('archived',1,?,2);
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('archived','Review');`, path)
		return seedErr
	}))
	projects := registry.New(db, nil)
	svc := lifeuc.New(lifecycle.New(db, nil), nil, nil, nil, nil, nil, nil)

	// Act by reading the legacy project through both historical metadata paths.
	workspaces := wsuc.New(wsuc.Options{}, projects, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	project, err := workspaces.ResolveMemoryProject(ctx, key)
	// Assert active lookup is unchanged, and the historical origin and lifecycle fallback remain available.
	require.NoError(t, err)
	require.Equal(t, path, project.RootPath)
	require.Equal(t, key, project.Key)
	require.False(t, project.Explicit)
	require.True(t, project.GitCommonDir.IsNone())
	_, err = projects.FindProjectOrigin(ctx, key)
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)
	summary, err := svc.ProjectSummary(ctx, key)
	require.NoError(t, err)
	require.False(t, summary.Project.MemoryExcluded)
	require.False(t, summary.Project.Registered)
	require.Equal(t, 1, summary.ArchivedCount)
}
