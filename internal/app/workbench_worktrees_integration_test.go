//go:build integration

package app

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// workspaceGit runs local fixture Git commands without using host Git configuration.
func workspaceGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = root
	cmd.Env = append(
		slices.DeleteFunc(cmd.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_") }),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture",
		"GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture",
		"GIT_COMMITTER_EMAIL=fixture@example.invalid",
	)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%v: %s", args, output)
	return strings.TrimSpace(string(output))
}

// workspaceRepo creates an isolated repository, optionally with metadata outside its main checkout.
func workspaceRepo(t *testing.T, separate bool) (string, string) {
	t.Helper()
	root := t.TempDir()
	args := []string{"init", "-q", "-b", "main"}
	common := filepath.Join(root, ".git")
	if separate {
		common = filepath.Join(t.TempDir(), "metadata")
		args = append(args, "--separate-git-dir", common)
	}
	workspaceGit(t, root, args...)
	workspaceGit(t, root, "commit", "-q", "--allow-empty", "-m", "initial")
	return root, common
}

// TestWorkbenchUpgradesAndSweepsWorktrees verifies populated upgrade history and crash cleanup before HTTP starts.
func TestWorkbenchUpgradesAndSweepsWorktrees(t *testing.T) {
	t.Parallel()
	// Arrange real history in opposite roles and row orders, including separate metadata and a plain directory.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	yaml := "server: {port: 0, state_dir: state, worktrees_dir: checkouts}\n"
	path := prepareWebMonitorConfig(t, yaml)
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	db, err := sqlite.New(ctx, cfg.StateDir)
	require.NoError(t, err)
	type origin struct {
		id, cwd, common string
		managed         bool
	}
	roots := make(map[string]string)
	var origins []origin
	for i, managedFirst := range []bool{false, true} {
		root, common := workspaceRepo(t, true)
		linked := filepath.Join(t.TempDir(), "linked")
		workspaceGit(t, root, "worktree", "add", "-qb", "linked", linked)
		roots[projectid.Key(common, root)] = root
		if i == 0 {
			origins = append(
				origins,
				origin{"a-linked", linked, common, managedFirst},
				origin{"b-main", root, common, !managedFirst},
			)
		} else {
			origins = append(
				origins,
				origin{"c-main", root, common, managedFirst},
				origin{"d-linked", linked, common, !managedFirst},
			)
		}
	}
	noMain, moreMetadata := workspaceRepo(t, true)
	onlyLinked := filepath.Join(t.TempDir(), "only-linked")
	workspaceGit(t, noMain, "worktree", "add", "-qb", "linked", onlyLinked)
	roots[projectid.Key(moreMetadata, onlyLinked)] = onlyLinked
	plain := t.TempDir()
	roots[projectid.Key("", plain)] = plain
	origins = append(
		origins,
		origin{"e-linked-only", onlyLinked, moreMetadata, true},
		origin{"f-plain", plain, "", true},
	)

	// Arrange an interrupted owned checkout and an operation output file left by the old process.
	sweepRoot, sweepCommon := workspaceRepo(t, false)
	require.NoError(t, os.MkdirAll(cfg.WorktreesDir, 0o700))
	interrupted := filepath.Join(cfg.WorktreesDir, "interrupted")
	workspaceGit(t, sweepRoot, "worktree", "add", "-qb", "unfinished", interrupted)
	tip := workspaceGit(t, interrupted, "rev-parse", "HEAD")
	locked := filepath.Join(cfg.WorktreesDir, "locked")
	workspaceGit(t, sweepRoot, "worktree", "add", "-qb", "locked", locked)
	workspaceGit(t, sweepRoot, "worktree", "lock", locked)
	key := projectid.Key(sweepCommon, sweepRoot)
	roots[key] = sweepRoot
	output := filepath.Join(cfg.StateDir, "tmp", "worktree-ops", "interrupted.log")
	require.NoError(t, os.MkdirAll(filepath.Dir(output), 0o700))
	require.NoError(t, os.WriteFile(output, []byte("incomplete setup"), 0o600))
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const insertOrigin = `INSERT INTO orchestrators
    (id,token_hash,initialized_at_ms,physical_cwd,git_common_dir,archived_at_ms)
    VALUES(?,?,1,?,?,2)`
		const managed = `INSERT INTO managed_chats(orchestrator_id,configuration) VALUES(?,'fixture')`
		const external = `INSERT INTO sessions
   (id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
   status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
   launch_settings_json,driver_launch_json)
   VALUES(?,?,'local','worker','fixture','pi_rpc','fixture',?,?,'','suspended',0,0,'h','1',1,1,1,'{}','{}')`
		for _, o := range origins {
			if _, err := tx.ExecContext(ctx, insertOrigin, o.id, o.id, o.cwd, o.common); err != nil {
				return err
			}
			if o.managed {
				if _, err := tx.ExecContext(ctx, managed, o.id); err != nil {
					return err
				}
			} else if _, err := tx.ExecContext(ctx, external, "s-"+o.id, o.id, o.cwd, o.cwd); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO projects(key,name,root_path,git_common_dir,explicit,created_at_ms,updated_at_ms)
   VALUES(?,'sweep',?,?,1,1,1)`,
			key,
			sweepRoot,
			sweepCommon,
		); err != nil {
			return err
		}
		_, err := tx.ExecContext(
			ctx,
			`INSERT INTO worktrees
    (id,project_key,path,ownership,last_known_branch,status,created_branch,created_branch_oid,
      created_at_ms,updated_at_ms)
    VALUES('wt_interrupted',?,?,'managed','unfinished','creating','unfinished',?,1,1),
          ('wt_locked',?,?,'managed','locked','creating','locked',?,1,1)`,
			key,
			interrupted,
			tip,
			key,
			locked,
			tip,
		)
		return err
	}))
	require.NoError(t, db.Close())

	// Act by starting the daemon from its populated durable state.
	daemon, stop := startConfiguredWebMonitorDaemon(t, ctx, path)
	defer stop()
	client, err := operator.NewClientWithResponses("http://" + daemon.Addr())
	require.NoError(t, err)
	projects, err := client.GetProjectsWithResponse(ctx)
	require.NoError(t, err)
	require.NotNil(t, projects.JSON200)

	// Assert live canonical roots and linked-only historical identity are available immediately.
	got := make(map[string]string)
	for _, project := range *projects.JSON200 {
		require.True(t, project.Explicit)
		got[project.Key] = project.RootPath
	}
	require.Equal(t, roots, got)
	require.NoFileExists(t, output)
	require.NoDirExists(t, interrupted)
	require.NotContains(t, workspaceGit(t, sweepRoot, "worktree", "list", "--porcelain"), interrupted)
	require.NotContains(t, workspaceGit(t, sweepRoot, "branch", "--list"), "unfinished")
	var count int
	require.NoError(
		t,
		daemon.db.Reader.QueryRowContext(ctx, "SELECT count(*) FROM worktrees WHERE id='wt_interrupted'").Scan(&count),
	)
	require.Zero(t, count)
	// Assert a locked checkout is not touched or hidden when startup recovery cannot remove it.
	require.DirExists(t, locked)
	retained, err := client.GetProjectWorktreesWithResponse(ctx, key, nil)
	require.NoError(t, err)
	require.NotNil(t, retained.JSON200)
	require.Len(t, retained.JSON200.Worktrees, 1)
	require.Equal(t, locked, retained.JSON200.Worktrees[0].Path)
	require.NotNil(t, retained.JSON200.Worktrees[0].CleanupDiagnostic)
	require.NotEmpty(t, *retained.JSON200.Worktrees[0].CleanupDiagnostic)
}
