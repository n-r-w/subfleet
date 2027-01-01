//go:build integration

package execution_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	gitopsinfra "github.com/n-r-w/subfleet/internal/infra/gitops"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	"github.com/n-r-w/subfleet/internal/pkg/filerevision"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	workspacerepo "github.com/n-r-w/subfleet/internal/repository/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	"github.com/n-r-w/subfleet/internal/usecase/codenav"
	gituc "github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// TestReviewScope reads a nested checkout independently and rechecks authorization after each selection.
func TestReviewScope(t *testing.T) {
	t.Parallel()
	// Arrange one registered origin, a shared subdirectory, a nested linked checkout and unrelated work.
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	mainDir, linked := filepath.Join(root, "main"), filepath.Join(root, "linked")
	sub := filepath.Join(mainDir, "sub")
	require.NoError(t, os.MkdirAll(sub, 0o700))
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = mainDir
		out, runErr := cmd.CombinedOutput()
		require.NoError(t, runErr, "%s", out)
	}
	git("init", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(sub, "file"), []byte("original\n"), 0o600))
	git("add", ".")
	git("-c", "user.name=Review", "-c", "user.email=test@example.com", "commit", "-m", "base")
	git("worktree", "add", "-b", "second", linked)
	require.NoError(t, os.WriteFile(filepath.Join(sub, "file"), []byte("first\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(linked, "sub/file"), []byte("second\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(linked, "unique"), nil, 0o600))
	dir := t.TempDir()
	state := store.OpenSeededTestDB(t, dir)
	db := openMigrationDB(t, dir)
	seedOrchestrator(t, db, "orch-1", mo.None[string]())
	seedOrchestrator(t, db, "orch-2", mo.None[string]())
	seedOperatorSession(t, db, "shared", "orchestrator", sub, execution.Idle, time.Now())
	seedOrchestrator(t, db, "nested", mo.Some("shared"))
	seedOperatorSession(t, db, "other", "orchestrator", linked, execution.Idle, time.Now())
	seedOperatorSession(t, db, "foreign", "orchestrator", mainDir, execution.Idle, time.Now())
	_, err = db.ExecContext(ctx, `UPDATE orchestrators SET physical_cwd=? WHERE id='orch-1';
 UPDATE sessions SET orchestrator_id='nested' WHERE id='other';
 UPDATE sessions SET orchestrator_id='orch-2' WHERE id='foreign';
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,git_error,revision,attempt_id,status)
 VALUES('orch-1','{"Choice":{"Backend":"saved-writer"}}','initial discovery failed',1,0,'idle')`, mainDir)
	require.NoError(t, err)
	denied := false
	files := hostfile.New(func(path string) bool { return denied && strings.HasSuffix(path, "/file") })
	gitInspector := gitworktree.New(files, 0)
	dirs := projectdir.New(files)
	queries := inspection.New(state.Reader)
	reviewFiles := projectdir.NewReview(files, "")
	checkouts := checkout.New(workspacerepo.New(state, nil), dirs, gitInspector, queries, reviewFiles, nil)
	browser := projectdir.NewBrowser(files, "")
	viewer := webfile.New(files, files, browser, time.Now, "", mo.None[string](), nil, nil, nil, browser, checkouts)
	svc := workbench.NewReviewer(
		reviewFiles,
		gitopsinfra.New(files, gitInspector),
		checkouts,
		viewer,
		mo.None[string](),
	)
	task := web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "orch-1",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}
	shared := web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "orch-1",
		SessionID:    mo.Some("shared"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}
	member := web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "orch-1",
		SessionID:    mo.Some("other"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}

	// Act from the root and a nested member.
	changes, err := svc.Changes(ctx, task, mo.None[string](), mo.None[string]())
	// Assert only this task's physical worktrees contribute to sharing.
	require.NoError(t, err)
	require.Equal(t, mainDir, changes.Root)
	require.Equal(t, mo.Some("initial discovery failed"), changes.InitialGitError)
	require.Equal(t, mo.Some("main"), changes.Branch)
	// Act on task navigation and assert the live member selector.
	roster, err := svc.Checkouts(ctx, task.TaskID)
	require.NoError(t, err)
	require.Equal(t, mainDir, roster.RootPath)
	require.Equal(t, mo.Some("main"), roster.RootBranch)
	require.Len(t, roster.Workspaces, 2)
	require.Equal(t, []string{member.SessionID.OrEmpty()}, roster.Workspaces[1].SessionIDs)
	require.Equal(t, mo.Some("second"), roster.Workspaces[1].Branch)
	// Act on a delegated checkout after Git recovered on the root.
	child, err := svc.Changes(ctx, member, mo.None[string](), mo.None[string]())
	// Assert the launch diagnostic belongs to the root, not every checkout in this task.
	require.NoError(t, err)
	require.True(t, child.InitialGitError.IsNone())
	require.Equal(t, mo.Some("second"), child.Branch)
	// Act on a watch for the same delegated member outside the task base.
	watched, err := checkouts.ResolveReviewWatch(ctx, liveworkspace.ReviewOwner{
		WorktreePath: mo.None[string](),
		TaskID:       member.TaskID,
		SessionID:    member.SessionID,
		ProjectKey:   mo.None[string](),
		WorktreeID:   mo.None[string](),
	})
	// Assert the watch observes the selected checkout, not the registered task directory.
	require.NoError(t, err)
	require.Equal(t, linked, watched)
	// Act from each checkout using the same relative path.
	first, err := svc.Diff(
		ctx,
		shared,
		mainDir,
		"sub/file",
		gitops.DiffLayerLocal,
		mo.None[string](),
		mo.None[string](),
	)
	// Assert review paths are checkout-relative, not relative to the subdirectory.
	require.NoError(t, err)
	require.Len(t, first.Sections, 1)
	require.Contains(t, first.Sections[0].Section.NewContent.OrEmpty(), "first")
	// Act with a linked checkout.
	second, err := svc.Diff(
		ctx,
		member,
		linked,
		"sub/file",
		gitops.DiffLayerLocal,
		mo.None[string](),
		mo.None[string](),
	)
	// Assert the selected session's edit is independent.
	require.NoError(t, err)
	require.Len(t, second.Sections, 1)
	require.Contains(t, second.Sections[0].Section.NewContent.OrEmpty(), "second")
	// Act and assert workspace-relative mentions, not repository-wide or sibling matches.
	matches, err := svc.Mentions(ctx, shared, "")
	require.NoError(t, err)
	require.Equal(t, sub, matches.BasePath)
	require.Len(t, matches.Items, 1)
	require.Equal(t, filepath.Join(sub, "file"), matches.Items[0].AbsPath)
	matches, err = svc.Mentions(ctx, member, "UNI")
	require.NoError(t, err)
	require.Equal(t, linked, matches.BasePath)
	require.Len(t, matches.Items, 1)
	require.Equal(t, filepath.Join(linked, "unique"), matches.Items[0].AbsPath)
	// Act and assert that neither arbitrary checkouts nor sessions outside this lineage are selectable.
	_, err = svc.Diff(ctx, member, mainDir, "sub/file", gitops.DiffLayerLocal, mo.None[string](), mo.None[string]())
	require.ErrorIs(t, err, review.ErrStale)
	_, err = svc.Mentions(ctx, web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "orch-1",
		SessionID:    mo.Some("foreign"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}, "")
	require.ErrorIs(t, err, review.ErrUnknownSession)
	_, err = svc.Changes(ctx, web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "nested",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}, mo.None[string](), mo.None[string]())
	require.ErrorIs(t, err, review.ErrUnknownTask)
	_, err = svc.Mentions(ctx, web.ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "orch-2",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}, "")
	require.ErrorIs(t, err, workspace.ErrNoWorkingDirectory)
	// Act after a policy change without changing the status row.
	denied = true
	diff, err := svc.Diff(ctx, member, linked, "sub/file", gitops.DiffLayerLocal, mo.None[string](), mo.None[string]())
	// Assert policy is checked again for file contents and mentions.
	require.ErrorIs(t, err, review.ErrProtected)
	require.Empty(t, diff.Sections)
	matches, err = svc.Mentions(ctx, shared, "")
	require.NoError(t, err)
	require.Empty(t, matches.Items)

	// Arrange a failing binding reader, independent of the visible member and its live Git root.
	denied = false
	_, err = db.ExecContext(ctx, "ALTER TABLE projects RENAME TO inaccessible_projects")
	require.NoError(t, err)

	// Act on a Git operation with an unavailable binding.
	_, err = checkouts.AuthorizeCheckout(ctx, gituc.CheckoutAuthTarget{
		WorktreePath: mo.None[string](),
		TaskID:       mo.Some(member.TaskID),
		SessionID:    member.SessionID,
		ProjectKey:   mo.None[string](),
		WorktreeID:   mo.None[string](),
		ExpectedRoot: linked,
	})
	// Assert Git enrichment propagates the lookup failure.
	require.ErrorAs(t, err, new(*sqlite.Error))
	// Act on a project file with the same unavailable registry.
	_, registryErr := viewer.OpenNavigation(ctx, codenav.Selection{
		WorktreePath: mo.None[string](),
		Token:        "",
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   "project",
		WorktreeID:   mo.None[string](),
		Root:         linked,
		Path:         "sub/file",
	})
	// Assert project selection requires the registry.
	require.ErrorAs(t, registryErr, new(*sqlite.Error))
	// Act through both file entry points.
	saved, saveErr := svc.SaveDiffFile(ctx, web.SaveDiffFileCommand{
		Target:       member,
		ExpectedRoot: linked,
		Path:         "sub/file",
		Content:      "updated",
		ExpectedHash: filerevision.Hash([]byte("second\n")),
	})
	opened, openErr := viewer.OpenNavigation(ctx, codenav.Selection{
		WorktreePath: mo.None[string](),
		Token:        "",
		TaskID:       member.TaskID,
		SessionID:    member.SessionID,
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
		Root:         linked,
		Path:         "sub/file",
	})
	// Assert neither file operation depends on the optional binding.
	require.NoError(t, saveErr)
	require.NoError(t, openErr)
	require.Equal(t, "updated", opened.Raw)
	// Act by issuing a grant for the selected member.
	localPath := filepath.Join(linked, "sub/file")
	local, err := opened.Files.Grant(ctx, localPath, localPath)
	// Assert the selected file is admitted.
	require.NoError(t, err)
	// Act through the grant with the same live selection.
	ack, err := viewer.SaveFile(
		ctx,
		web.SaveFileCommand{
			Token:        local.Token,
			Content:      "viewer",
			ExpectedHash: saved.ContentHash,
		},
	)
	// Assert the grant remains writable.
	require.NoError(t, err)
	// Arrange loss of membership while the grant and content hash remain valid.
	_, err = db.ExecContext(ctx, "UPDATE sessions SET orchestrator_id='orch-2' WHERE id='other'")
	require.NoError(t, err)
	// Act through both save paths after removal.
	_, grantErr := viewer.SaveFile(ctx, web.SaveFileCommand{
		Token:        local.Token,
		Content:      "unexpected",
		ExpectedHash: ack.ContentHash.MustGet(),
	})
	_, diffErr := svc.SaveDiffFile(ctx, web.SaveDiffFileCommand{
		Target:       member,
		ExpectedRoot: linked,
		Path:         "sub/file",
		Content:      "unexpected",
		ExpectedHash: ack.ContentHash.MustGet(),
	})
	// Assert the viewer invalidates the grant and neither save alters the file.
	require.ErrorIs(t, grantErr, web.ErrFileGrantInvalid)
	require.ErrorIs(t, diffErr, review.ErrUnknownSession)
	data, err := os.ReadFile(filepath.Join(linked, "sub/file"))
	require.NoError(t, err)
	require.Equal(t, "viewer", string(data))
}
