//go:build integration

package tests

import (
	"context"
	"embed"
	"path/filepath"
	"testing"

	"github.com/n-r-w/itestkit/v2"
	"github.com/n-r-w/itestkit/v2/httpkit"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// projectCases run separately because the daemon's Git process needs an isolated home.
//
//go:embed fixtures/project-creation
var projectCases embed.FS

// TestProjectCreation exercises project registration and real clones without a network or user credentials.
func TestProjectCreation(t *testing.T) {
	// Arrange a test-only Git URL rewrite in a private home, outside parallel cases.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	redirect := func(ctx context.Context, h *runtimeCase, in struct {
		// Source is a repository belonging to this case.
		Source string `json:"source"`
		// URL is the remote spelling redirected by Git.
		URL string `json:"url"`
	},
	) (any, error) {
		if err := requireFixturePath(h, in.Source); err != nil {
			return nil, err
		}
		return harness.GitOutput(
			ctx,
			in.Source,
			"config",
			"--file",
			filepath.Join(home, ".gitconfig"),
			"url."+in.Source+".insteadOf",
			in.URL,
		)
	}
	registry, err := httpkit.NewRegistry(map[string]itestkit.Handler[*runtimeCase]{
		"RedirectRemote":      itestkit.JSONHandler(redirect),
		"LinkReloadDirectory": itestkit.JSONHandler(linkReloadDirectory),
		"WorktreeGit":         itestkit.JSONHandler(worktreeGit),
		"Prepare":             itestkit.JSONHandler(prepare),
		"Start":               itestkit.JSONHandler(start),
		"Verify":              itestkit.JSONHandler(verify),
	}, operatorHTTPOptions()...)
	require.NoError(t, err)
	loaded, err := itestkit.LoadCases(projectCases, "fixtures/project-creation", registry, defaultAwaitRetry)
	require.NoError(t, err)
	// Act and assert each request and persisted result through the real daemon.
	itestkit.RunCases(t, loaded, suite{}, suite{})
}
