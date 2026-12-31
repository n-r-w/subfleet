//go:build integration

package workspace_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestCancelClone waits for a real Git transport request, then cancels before publication.
func TestCancelClone(t *testing.T) {
	// Arrange an isolated Git configuration redirecting SSH syntax to a blocking local server.
	parent, home := canonicalTemp(t), canonicalTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	entered := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	const remote = "git@example.invalid:org/repo.git"
	runGit(t, home, "config", "--file", filepath.Join(home, ".gitconfig"), "url."+server.URL+".insteadOf", remote)
	s, repo, signals := newWorkspace(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := web.CreateProjectRequest{
		OperationID:   "clone",
		ParentPath:    parent,
		DisplayName:   "",
		FolderName:    "repo",
		InitializeGit: false,
		RepositoryURL: mo.Some(remote),
		GroupIDs:      nil,
	}
	// Act after the clone has reached its remote, including a retry of the same admission.
	op, err := s.StartProject(ctx, req)
	require.NoError(t, err)
	select {
	case <-entered:
	case <-ctx.Done():
		require.NoError(t, ctx.Err())
	}
	again, err := s.StartProject(ctx, req)
	require.NoError(t, err)
	require.Equal(t, op.ID, again.ID)
	req.FolderName = "other"
	_, err = s.StartProject(ctx, req)
	require.ErrorIs(t, err, workspace.ErrOperationConflict)
	_, wake := signals.WorkspaceState()
	_, err = s.CancelOperation(ctx, op.ID)
	require.NoError(t, err)
	waitWorkspace(t, wake)
	// Assert neither a temporary directory nor a registered project survived the worker.
	result, err := s.GetOperation(ctx, op.ID)
	require.NoError(t, err)
	require.Equal(t, workspace.ProvisionPhaseCanceled, result.Phase)
	entries, err := os.ReadDir(parent)
	require.NoError(t, err)
	require.Empty(t, entries)
	projects, err := repo.ListProjects(ctx)
	require.NoError(t, err)
	require.Empty(t, projects)
}

// TestPlainProjectInRepository prevents a new child silently registering the enclosing Git project.
func TestPlainProjectInRepository(t *testing.T) {
	t.Parallel()
	// Arrange a folder already governed by Git project identity.
	parent := fixtureRepository(t)
	s, repo, signals := newWorkspace(t)
	_, wake := signals.WorkspaceState()
	// Act without requesting a separate Git repository.
	op, err := s.StartProject(t.Context(), web.CreateProjectRequest{
		OperationID:   "nested",
		ParentPath:    parent,
		DisplayName:   "",
		FolderName:    "child",
		InitializeGit: false,
		RepositoryURL: mo.None[string](),
		GroupIDs:      nil,
	})
	require.NoError(t, err)
	waitWorkspace(t, wake)
	// Assert the result explains the conflict without leaving a directory or registering the parent.
	result, err := s.GetOperation(t.Context(), op.ID)
	require.NoError(t, err)
	require.ErrorIs(t, result.Err, workspace.ErrInvalidRequest)
	require.NoDirExists(t, filepath.Join(parent, "child"))
	projects, err := repo.ListProjects(t.Context())
	require.NoError(t, err)
	require.Empty(t, projects)
}
