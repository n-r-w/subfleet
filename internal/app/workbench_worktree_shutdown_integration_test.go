//go:build integration

package app

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// workspaceFIFO creates a FIFO gate that keeps its local endpoint open across Git subprocess launches.
func workspaceFIFO(t *testing.T, dir, name string) (*os.File, string) {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, unix.Mkfifo(path, 0o600))
	handle, err := os.OpenFile(path, os.O_RDWR|unix.O_NONBLOCK, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = handle.Close() })
	return handle, path
}

// waitWorkspaceFIFO waits for a Git hook or setup script to reach its admission point.
func waitWorkspaceFIFO(t *testing.T, ctx context.Context, f *os.File) {
	t.Helper()
	deadline, ok := ctx.Deadline()
	require.True(t, ok)
	require.NoError(t, f.SetReadDeadline(deadline))
	line, err := bufio.NewReader(f).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "ready\n", line)
}

// blockBranchRemoval holds Git's prepared CAS until the test releases the branch update.
func blockBranchRemoval(t *testing.T, gitDir, branch string) (*os.File, *os.File) {
	t.Helper()
	dir := t.TempDir()
	reached, readyPath := workspaceFIFO(t, dir, "ready")
	release, releasePath := workspaceFIFO(t, dir, "release")
	hook := fmt.Sprintf(`#!/bin/sh
[ "$1" = prepared ] || exit 0
while read -r old new ref; do
 if [ "$ref" = %q ]; then
  printf 'ready\n' > %q
  read -r release < %q
 fi
done
`, "refs/heads/"+branch, readyPath, releasePath)
	hooks := filepath.Join(gitDir, "hooks")
	require.NoError(t, os.MkdirAll(hooks, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(hooks, "reference-transaction"), []byte(hook), 0o700))
	return reached, release
}

// workspaceSSERead waits for a named event on an open stream without changing cursor state.
func workspaceSSERead(t *testing.T, reader *bufio.Reader, name string) sseFrame {
	t.Helper()
	for {
		frame := readSSEFrame(t, reader)
		if frame.event == name {
			return frame
		}
	}
}

// workspaceRevision checks a cursor-free invalidation and returns its workspace revision.
func workspaceRevision(t *testing.T, reader *bufio.Reader) int64 {
	t.Helper()
	frame := workspaceSSERead(t, reader, "workspace_changed")
	require.Empty(t, frame.id)
	var payload operator.WebStreamWorkspaceChanged
	require.NoError(t, json.Unmarshal([]byte(frame.data), &payload))
	return payload.Rev
}

// createWorkspaceCheckout admits a managed checkout and waits for its committed ready event.
func createWorkspaceCheckout(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	endpoint, key, branch string,
) operator.WebWorktree {
	t.Helper()
	stream, reader := openSSEStream(t, ctx, endpoint+"/api/v1/web/stream", "", nil)
	defer func() { _ = stream.Body.Close() }()
	requireSSEConnected(t, reader)
	input := operator.WebCreateWorktree{
		OperationId:       branch,
		ProjectKey:        new(key),
		ProjectPath:       nil,
		BaseRef:           "refs/heads/main",
		BranchName:        new(branch),
		CheckoutDirectly:  nil,
		RunSetupScript:    nil,
		FetchBeforeCreate: nil,
	}
	admitted, err := c.CreateWorktreeWithResponse(ctx, input)
	require.NoError(t, err)
	require.NotNil(t, admitted.JSON202, string(admitted.Body))
	workspaceRevision(t, reader)
	completed, err := c.GetWorktreeOperationWithResponse(ctx, branch)
	require.NoError(t, err)
	require.NotNil(t, completed.JSON200)
	require.Equal(
		t,
		operator.WebWorktreeProvisionOperationStatusSucceeded,
		completed.JSON200.Status,
		completed.JSON200.Error,
	)
	require.NotNil(t, completed.JSON200.Worktree)
	return *completed.JSON200.Worktree
}

// TestWorkbenchWorktreeShutdown drains an active setup and a detached CAS removal before SQLite closes.
func TestWorkbenchWorktreeShutdown(t *testing.T) {
	t.Parallel()
	// Arrange a clean managed checkout and gates for a second provisioning job and the optional branch delete.
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	path := prepareWebMonitorConfig(t, "server: {port: 0, state_dir: state}\n")
	daemon, done, shutdown := serveWebMonitorDaemon(t, ctx, path)
	defer shutdown()
	endpoint := "http://" + daemon.Addr()
	client, err := operator.NewClientWithResponses(endpoint)
	require.NoError(t, err)
	root, gitDir := workspaceRepo(t, false)
	added, err := client.AddProjectWithResponse(ctx, operator.WebAddProject{
		Path:        root,
		DisplayName: nil,
		GroupIds:    nil,
	})
	require.NoError(t, err)
	require.NotNil(t, added.JSON201)
	key := added.JSON201.Key
	const retire, setup = "retire", "blocked-setup"
	retiring := createWorkspaceCheckout(t, ctx, client, endpoint, key, retire)
	// Use a separate repository so the held Git reference transaction does not lock the setup rollback.
	setupRoot, _ := workspaceRepo(t, false)
	setupProject, err := client.AddProjectWithResponse(ctx, operator.WebAddProject{
		Path:        setupRoot,
		DisplayName: nil,
		GroupIds:    nil,
	})
	require.NoError(t, err)
	require.NotNil(t, setupProject.JSON201)
	setupKey := setupProject.JSON201.Key
	started, startPath := workspaceFIFO(t, t.TempDir(), "start")
	_, holdPath := workspaceFIFO(t, t.TempDir(), "hold")
	script := fmt.Sprintf("printf 'ready\\n' > %q\nread -r release < %q\n", startPath, holdPath)
	saved, err := client.UpdateProjectSetupScriptWithResponse(
		ctx,
		setupKey,
		operator.WebProjectSetupScript{SetupScript: mo.Some(script)},
	)
	require.NoError(t, err)
	require.NotNil(t, saved.JSON200)
	job, err := client.CreateWorktreeWithResponse(ctx, operator.WebCreateWorktree{
		OperationId:       setup,
		ProjectKey:        new(setupKey),
		ProjectPath:       nil,
		BaseRef:           "refs/heads/main",
		BranchName:        new(setup),
		CheckoutDirectly:  nil,
		RunSetupScript:    nil,
		FetchBeforeCreate: nil,
	})
	require.NoError(t, err)
	require.NotNil(t, job.JSON202, string(job.Body))
	waitWorkspaceFIFO(t, ctx, started)
	reached, release := blockBranchRemoval(t, gitDir, retire)
	defer func() { _, _ = release.WriteString("continue\n") }()
	tip := workspaceGit(t, retiring.Path, "rev-parse", "HEAD")
	removal := make(chan error, 1)
	go func() {
		_, err := client.RemoveManagedWorktreeWithResponse(
			ctx,
			key,
			*retiring.Id,
			&operator.RemoveManagedWorktreeParams{
				ForceDiscardUncommitted: nil,
				DeleteBranchName:        new(retire),
				ExpectedBranchOid:       new(tip),
			},
		)
		removal <- err
	}()
	waitWorkspaceFIFO(t, ctx, reached)

	// Act by canceling the daemon while the setup and post-commit branch work are both tracked.
	shutdown()
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		operation, err := daemon.workspaces.GetOperation(ctx, setup)
		require.NoError(check, err)
		require.Equal(check, workspace.ProvisionPhaseCanceled, operation.Phase)
	}, 3*time.Second, 5*time.Millisecond)

	// Assert the detached operation still owns live storage and may finish its branch update.
	var state string
	require.NoError(
		t,
		daemon.db.Reader.QueryRowContext(ctx, "SELECT status FROM worktrees WHERE id=?", *retiring.Id).Scan(&state),
	)
	require.Equal(t, "removed", state)
	_, err = release.WriteString("continue\n")
	require.NoError(t, err)
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		require.NoError(t, ctx.Err())
	}
	select {
	case <-removal:
	case <-ctx.Done():
		require.NoError(t, ctx.Err())
	}
	require.NotContains(t, workspaceGit(t, root, "branch", "--list"), retire)
	require.NotContains(t, workspaceGit(t, setupRoot, "branch", "--list"), setup)
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	db, err := sqlite.New(ctx, cfg.StateDir)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	var rows int
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, "SELECT count(*) FROM worktrees WHERE status='creating'").Scan(&rows),
	)
	require.Zero(t, rows)
}

// TestWorkbenchRemovalCASInvalidations observes disk removal and subsequent branch deletion across both tabs.
func TestWorkbenchRemovalCASInvalidations(t *testing.T) {
	t.Parallel()
	// Arrange a worktree and a historical managed chat with no runtime handle to drain.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	daemon, stop := startWebMonitorDaemon(t, ctx, "server: {port: 0, state_dir: state, auto_archive_after_days: 0}\n")
	defer stop()
	endpoint := "http://" + daemon.Addr()
	client, err := operator.NewClientWithResponses(endpoint)
	require.NoError(t, err)
	root, gitDir := workspaceRepo(t, false)
	project, err := client.AddProjectWithResponse(ctx, operator.WebAddProject{
		Path:        root,
		DisplayName: nil,
		GroupIds:    nil,
	})
	require.NoError(t, err)
	require.NotNil(t, project.JSON201)
	const branch, taskID = "merged", "historical"
	key := project.JSON201.Key
	w := createWorkspaceCheckout(t, ctx, client, endpoint, key, branch)
	require.NoError(t, daemon.db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(
			ctx,
			`INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd,git_common_dir,worktree_id,managed_epoch)
    VALUES('historical','fixture',1,?,?,?,1);
    INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('historical','fixture');
    INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status)
    VALUES('historical','{}',1,0,'released')`,
			w.Path,
			gitDir,
			*w.Id,
		)
		return err
	}))
	first, a := openSSEStream(t, ctx, endpoint+"/api/v1/web/stream?task="+taskID, "", nil)
	defer func() { _ = first.Body.Close() }()
	second, b := openSSEStream(t, ctx, endpoint+"/api/v1/web/stream?task="+taskID, "", nil)
	defer func() { _ = second.Body.Close() }()
	requireSSEConnected(t, a)
	requireSSEConnected(t, b)
	workspaceSSERead(t, a, "task_changed")
	workspaceSSERead(t, b, "task_changed")
	reached, release := blockBranchRemoval(t, gitDir, branch)
	defer func() { _, _ = release.WriteString("continue\n") }()
	tip := workspaceGit(t, w.Path, "rev-parse", "HEAD")
	type removal struct {
		reply *operator.RemoveManagedWorktreeResponse
		err   error
	}
	done := make(chan removal, 1)
	go func() {
		reply, err := client.RemoveManagedWorktreeWithResponse(ctx, key, *w.Id, &operator.RemoveManagedWorktreeParams{
			ForceDiscardUncommitted: nil,
			DeleteBranchName:        new(branch),
			ExpectedBranchOid:       new(tip),
		})
		done <- removal{
			reply: reply,
			err:   err,
		}
	}()

	// Act while Git is poised to delete the branch, after disk removal has committed.
	waitWorkspaceFIFO(t, ctx, reached)
	rev := workspaceRevision(t, a)
	require.Equal(t, rev, workspaceRevision(t, b))
	workspaceSSERead(t, a, "task_changed")
	workspaceSSERead(t, b, "task_changed")
	// Assert the same historical chat is read-only but has a recovery branch for now.
	before, err := client.GetTaskWithResponse(ctx, taskID, nil)
	require.NoError(t, err)
	require.NotNil(t, before.JSON200)
	require.True(t, before.JSON200.Task.Worktree.Removed)
	require.True(t, *before.JSON200.Task.Worktree.BranchExists)
	require.False(t, before.JSON200.Chat.CanSend)

	// Act by allowing the atomic branch deletion to finish.
	_, err = release.WriteString("continue\n")
	require.NoError(t, err)
	result := <-done
	require.NoError(t, result.err)
	require.NotNil(t, result.reply.JSON200)
	require.True(t, result.reply.JSON200.BranchDeleted)
	// Assert both tabs observe the follow-up revision and updated recovery capability.
	require.Equal(t, rev+1, workspaceRevision(t, a))
	require.Equal(t, rev+1, workspaceRevision(t, b))
	workspaceSSERead(t, a, "task_changed")
	workspaceSSERead(t, b, "task_changed")
	after, err := client.GetTaskWithResponse(ctx, taskID, nil)
	require.NoError(t, err)
	require.NotNil(t, after.JSON200)
	require.False(t, *after.JSON200.Task.Worktree.BranchExists)
}
