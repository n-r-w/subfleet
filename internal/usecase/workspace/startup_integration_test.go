//go:build integration

package workspace_test

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	ws "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// TestStartupSweepProtectsNestedCheckout reconciles persisted creation state without erasing a nested repository.
func TestStartupSweepProtectsNestedCheckout(t *testing.T) {
	t.Parallel()
	// Arrange a genuinely interrupted provision and stale operation output on disk.
	ctx := t.Context()
	storage, output := canonicalTemp(t), canonicalTemp(t)
	s, repo, _ := newWorkspaceWithOptions(t, ws.Options{
		StorageRoot:          storage,
		AgentScratchPatterns: nil,
		Now:                  nil,
		OperationTTL:         0,
	}, output)
	root, other := fixtureRepository(t), fixtureRepository(t)
	p, err := s.AddProject(ctx, root, "", nil)
	require.NoError(t, err)
	w := workspace.Worktree{
		ID:                "wt_interrupted",
		ProjectKey:        p.Project.Key,
		Path:              filepath.Join(storage, "interrupted"),
		Ownership:         workspace.OwnershipManaged,
		BaseRef:           mo.Some("refs/heads/main"),
		LastKnownBranch:   mo.None[string](),
		Status:            workspace.WorktreeStatusCreating,
		CreatedBranch:     mo.Some("interrupted"),
		CreatedBranchOID:  mo.None[string](),
		CleanupDiagnostic: mo.None[string](),
		CreatedAtMs:       1,
		UpdatedAtMs:       1,
		RemovedAtMs:       mo.None[int64](),
	}
	require.NoError(t, repo.InsertCreatingWorktree(ctx, p.Project, w))
	require.NoError(t, repo.UpdateCreatingBranchIntent(ctx, w.ID, "interrupted", runGit(t, root, "rev-parse", "HEAD")))
	runGit(t, root, "worktree", "add", "-qb", "interrupted", w.Path)
	nested := filepath.Join(w.Path, "nested")
	runGit(t, other, "worktree", "add", "-qb", "nested", nested)
	staleLog := filepath.Join(output, "stranded.log")
	require.NoError(t, os.WriteFile(staleLog, []byte("previous output"), 0o600))

	// Act on startup reconciliation while the foreign worktree is still present.
	err = s.SweepInterruptedWorktrees(ctx)
	// Assert the unknown checkout is protected and the failed cleanup remains visible.
	require.ErrorIs(t, err, workspace.ErrWorktreeContainsNestedCheckout)
	require.FileExists(t, filepath.Join(nested, ".git"))
	require.NoFileExists(t, staleLog)
	retained, err := repo.GetWorktree(ctx, w.ID)
	require.NoError(t, err)
	require.True(t, retained.CleanupDiagnostic.IsSome())

	// Act again after the owner removes the foreign worktree.
	runGit(t, other, "worktree", "remove", nested)
	runGit(t, root, "worktree", "lock", w.Path)
	// Act with an operator lock and assert the recovery path cannot bypass it.
	require.ErrorIs(t, s.SweepInterruptedWorktrees(ctx), workspace.ErrWorktreeLocked)
	require.DirExists(t, w.Path)
	runGit(t, root, "worktree", "unlock", w.Path)
	// Act again after both obstructions are gone.
	require.NoError(t, s.SweepInterruptedWorktrees(ctx))
	// Assert the same reconciliation path now removes the managed checkout and its rollback ref.
	require.NoDirExists(t, w.Path)
	_, err = repo.GetWorktree(ctx, w.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)
	require.Empty(t, runGit(t, root, "branch", "--list", "interrupted"))
}

// TestProvisionFetchFailureOutputExpires retains complete fetch diagnostics until the provision TTL.
func TestProvisionFetchFailureOutputExpires(t *testing.T) {
	t.Parallel()
	// Arrange a cached remote ref and make the local upload-pack emit a large failure diagnostic.
	ctx := t.Context()
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	const ttl = time.Hour
	storage, output := canonicalTemp(t), canonicalTemp(t)
	s, repo, signals := newWorkspaceWithOptions(t, ws.Options{
		StorageRoot:          storage,
		AgentScratchPatterns: nil,
		Now:                  func() time.Time { return time.Unix(0, clock.Load()) },
		OperationTTL:         ttl,
	}, output)
	root, remote := fixtureRepository(t), filepath.Join(canonicalTemp(t), "remote.git")
	runGit(t, root, "clone", "--bare", root, remote)
	runGit(t, root, "remote", "add", "origin", remote)
	refs, err := s.FetchPathRefs(ctx, root, mo.None[string]())
	require.NoError(t, err)
	require.Len(t, refs.Remote, 1)
	inspection, err := s.InspectPath(ctx, root)
	require.NoError(t, err)
	require.False(t, inspection.Registered)
	const body = "remote diagnostic\n"
	const head, tail = "BEGIN-FETCH-STDERR\n", "END-FETCH-STDERR\n"
	uploadPack := filepath.Join(canonicalTemp(t), "reject-fetch")
	require.NoError(t, os.WriteFile(uploadPack, []byte(
		"#!/bin/sh\nprintf '"+head+"' >&2\nyes 'remote diagnostic' | head -n 9000 >&2\nprintf '"+tail+"' >&2\nexit 1\n",
	), 0o700))
	runGit(t, root, "config", "remote.origin.uploadpack", uploadPack)
	_, wake := signals.WorkspaceState()

	// Act by provisioning from the remote ref with refresh explicitly enabled.
	started, err := s.StartProvision(ctx, ws.ProvisionRequest{
		OperationID:       "fetch-failed",
		ProjectKey:        "",
		ProjectPath:       root,
		BaseRef:           "refs/remotes/origin/main",
		BranchName:        "failed",
		CheckoutDirectly:  false,
		RunSetupScript:    mo.None[bool](),
		FetchBeforeCreate: true,
	})
	require.NoError(t, err)
	waitWorkspace(t, wake)
	// Assert polling reports a compact failure while full diagnostics remain available separately.
	failed, err := s.GetOperation(t.Context(), started.ID)
	require.NoError(t, err)
	require.Equal(t, workspace.ProvisionPhaseFailed, failed.Phase)
	require.ErrorIs(t, failed.Err, workspace.ErrGitFetchFailed)
	require.Less(t, len(failed.Err.Error()), 128)
	file, err := s.OpenOperationOutput(started.ID)
	require.NoError(t, err)
	full, err := io.ReadAll(file)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	require.EqualValues(t, len(full), failed.OutputBytes)
	require.Equal(t, string(full[:4096]), failed.OutputPreview)
	text := string(full)
	first, last := strings.Index(text, head), strings.LastIndex(text, tail)
	require.GreaterOrEqual(t, first, 0, "missing first stderr marker")
	require.Greater(t, last, first, "missing last stderr marker")
	require.Equal(t, 9000, strings.Count(text[first:last], body))
	creating, err := repo.ListCreatingWorktrees(ctx)
	require.NoError(t, err)
	require.Empty(t, creating)

	// Act by crossing the terminal retention boundary without sleeping.
	clock.Add(int64(ttl))
	_, err = s.GetOperation(t.Context(), started.ID)
	// Assert polling and output both expire, and the temp file is gone.
	require.ErrorIs(t, err, workspace.ErrOperationNotFound)
	_, err = s.OpenOperationOutput(started.ID)
	require.ErrorIs(t, err, workspace.ErrOperationNotFound)
	_, err = s.CancelOperation(t.Context(), started.ID)
	require.ErrorIs(t, err, workspace.ErrOperationNotFound)
	require.NoFileExists(t, filepath.Join(output, "fetch-failed.log"))
}

// TestProvisionRejectsEscapingProjectParent verifies canonical containment before creating any registry reservation.
func TestProvisionRejectsEscapingProjectParent(t *testing.T) {
	t.Parallel()
	// Arrange a repository and a managed parent directory that resolves outside the storage root.
	ctx := t.Context()
	storage, outside, output := canonicalTemp(t), canonicalTemp(t), canonicalTemp(t)
	s, repo, _ := newWorkspaceWithOptions(t, ws.Options{
		StorageRoot:          storage,
		AgentScratchPatterns: nil,
		Now:                  nil,
		OperationTTL:         0,
	}, output)
	root := filepath.Join(canonicalTemp(t), "repo")
	require.NoError(t, os.Mkdir(root, 0o700))
	runGit(t, root, "init", "-qb", "main")
	runGit(t, root, "commit", "-qm", "initial", "--allow-empty")
	p, err := s.AddProject(ctx, root, "", nil)
	require.NoError(t, err)
	parent := filepath.Join(storage, "repo-"+strings.TrimPrefix(p.Project.Key, "p_"))
	require.NoError(t, os.Symlink(outside, parent))

	// Act and assert neither the database nor the foreign target is changed.
	_, err = s.StartProvision(ctx, ws.ProvisionRequest{
		OperationID:       "escape",
		ProjectKey:        p.Project.Key,
		ProjectPath:       "",
		BaseRef:           "refs/heads/main",
		BranchName:        "topic",
		CheckoutDirectly:  false,
		RunSetupScript:    mo.None[bool](),
		FetchBeforeCreate: false,
	})
	require.ErrorIs(t, err, workspace.ErrWorktreeOutsideStorageRoot)
	rows, err := repo.ListCreatingWorktrees(ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Empty(t, entries)
}
