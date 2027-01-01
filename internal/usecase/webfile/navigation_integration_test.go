//go:build integration

package webfile_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	"github.com/n-r-w/subfleet/internal/usecase/codenav"
	"github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

//go:generate go tool mockgen -destination=checkout_mock_test.go -package=webfile_test -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/gitops CheckoutAuthorizer

// TestNavigationSession verifies that jumps retain the selected checkout and external files cannot be saved.
func TestNavigationSession(t *testing.T) {
	t.Parallel()
	// Arrange a session checkout with a sibling module, an external import and a denied dependency.
	ctx := t.Context()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	root := filepath.Join(base, "checkout")
	require.NoError(t, os.Mkdir(root, 0o700))
	source := filepath.Join(root, "main.ts")
	sibling := filepath.Join(root, "local.ts")
	external := filepath.Join(base, "shared.ts")
	blocked := filepath.Join(base, "blocked.ts")
	const raw = "\ufeffexport const answer = 42\r\n"
	for _, path := range []string{source, sibling, external, blocked} {
		require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))
	}
	host := hostfile.New(func(path string) bool { return path == blocked })
	browser := projectdir.NewBrowser(host, base)
	files := webfile.New(host, host, browser, time.Now, base, mo.None[string](), nil, nil, nil)
	authorizer := NewMockCheckoutAuthorizer(gomock.NewController(t))
	selection := codenav.Selection{
		Token:      "",
		TaskID:     "task",
		SessionID:  mo.Some("member"),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
		Root:       root,
		Path:       "main.ts",
	}
	authTarget := gitops.CheckoutAuthTarget{
		TaskID:       mo.Some("task"),
		SessionID:    selection.SessionID,
		ProjectKey:   mo.None[string](),
		WorktreeID:   mo.None[string](),
		ExpectedRoot: root,
	}
	authorizer.EXPECT().AuthorizeCheckout(ctx, authTarget).Return(gitops.AuthorizedCheckout{
		Root:            root,
		ProjectKey:      mo.None[string](),
		WorktreeBaseRef: mo.None[string](),
	}, nil).Times(4)
	nav := webfile.NewNavigation(files, browser, authorizer)
	// Act on the selected working file.
	opened, err := nav.OpenNavigation(ctx, selection)
	// Assert the revision preserves raw bytes and the engine sees normalized imports.
	require.NoError(t, err)
	require.Equal(t, source, opened.Path)
	require.Equal(t, root, opened.Root)
	require.Equal(t, raw, opened.Raw)
	text, err := opened.Files.Read(ctx, external)
	require.NoError(t, err)
	require.Equal(t, "export const answer = 42\n", text)
	// Act on denied imports and checkout escapes through links.
	require.NoError(t, os.Symlink(external, filepath.Join(root, "link.ts")))
	for _, path := range []string{blocked, filepath.Join(root, "link.ts")} {
		_, readErr := opened.Files.Read(ctx, path)
		_, grantErr := opened.Files.Grant(ctx, path)
		// Assert neither snippets nor tokens can escape admission.
		require.Error(t, readErr)
		require.Error(t, grantErr)
	}
	// Act on a symlink supplied as a working-diff source.
	invalid := selection
	invalid.Path = "link.ts"
	_, err = nav.OpenNavigation(ctx, invalid)
	// Assert the project rejection is reported as an ordinary file-admission error.
	require.ErrorIs(t, err, web.ErrFileNonRegular)
	// Act on an external file also reachable through a normal host grant.
	target, err := opened.Files.Grant(ctx, external)
	require.NoError(t, err)
	view, err := files.InspectFile(ctx, target.Token)
	require.NoError(t, err)
	writable := files.IssueGrant(view.Origin, external)
	_, err = nav.SaveFile(ctx, web.SaveFileCommand{
		Token:        target.Token,
		Content:      "changed",
		ExpectedHash: view.ContentHash.MustGet(),
	})
	// Assert both the viewer and save endpoint respect the grant-specific restriction.
	require.True(t, target.ReadOnly)
	require.True(t, view.ReadOnly)
	require.NotEqual(t, writable, target.Token)
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
	// Act on a sibling and navigate again using only its token.
	local, err := opened.Files.Grant(ctx, sibling)
	require.NoError(t, err)
	next, err := nav.OpenNavigation(ctx, tokenSelection(local.Token))
	// Assert a second jump still uses the selected checkout, not the parent task base.
	require.NoError(t, err)
	require.Equal(t, root, next.Root)
	require.Equal(t, "local.ts", local.DisplayPath)
	require.False(t, local.ReadOnly)
	// Act on a session-scoped save.
	saved, err := nav.SaveFile(ctx, web.SaveFileCommand{
		Token:        local.Token,
		Content:      "next",
		ExpectedHash: view.ContentHash.MustGet(),
	})
	// Assert the authorized write targets the checkout sibling.
	require.NoError(t, err)
	require.Equal(t, sibling, saved.Path)
	// Arrange a lost checkout and a removed session with unchanged target bytes.
	for _, tc := range []struct{ cause, want error }{
		{review.ErrStale, workspace.ErrStaleCheckout},
		{web.ErrUnknownSession, web.ErrFileGrantInvalid},
		{review.ErrProtected, web.ErrFileProtectedPath},
		{review.ErrGitUnavailable, review.ErrGitUnavailable},
	} {
		authorizer.EXPECT().AuthorizeCheckout(ctx, authTarget).Return(gitops.AuthorizedCheckout{}, tc.cause)
		// Act with a matching hash.
		_, saveErr := nav.SaveFile(ctx, web.SaveFileCommand{
			Token:        local.Token,
			Content:      "unexpected",
			ExpectedHash: saved.ContentHash.MustGet(),
		})
		// Assert authorization precedes replacement.
		require.ErrorIs(t, saveErr, tc.want)
		require.ErrorIs(t, saveErr, tc.cause)
		data, readErr := os.ReadFile(sibling)
		require.NoError(t, readErr)
		require.Equal(t, "next", string(data))
	}
	// Act by revoking only the selected session and reopening its grant.
	files.RevokeOrigins(nil, []string{"member"})
	_, err = files.InspectFile(ctx, local.Token)
	// Assert the session capability expires independently of its parent task.
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
	// Act on an ordinary host grant without checkout provenance.
	hostSource, err := nav.OpenNavigation(ctx, tokenSelection(writable))
	require.NoError(t, err)
	paths, _, err := hostSource.Files.Paths(ctx)
	// Assert no implicit crawl and same-file jumps preserve existing rights.
	require.NoError(t, err)
	require.Empty(t, paths)
	same, err := hostSource.Files.Grant(ctx, external)
	require.NoError(t, err)
	require.Equal(t, writable, same.Token)
	require.False(t, same.ReadOnly)
}

// TestNavigationReplacement verifies content admission after a viewer file changes on disk.
func TestNavigationReplacement(t *testing.T) {
	t.Parallel()
	// Arrange a host grant for a source path.
	base := t.TempDir()
	path := filepath.Join(base, "main.ts")
	host := hostfile.New(func(string) bool { return false })
	files := webfile.New(host, host, nil, time.Now, base, mo.None[string](), nil, nil, nil)
	nav := webfile.NewNavigation(files, nil, nil)
	token := files.IssueGrant(web.FileOrigin{
		Kind: web.FileOriginTask,
		ID:   "task",
	}, path)
	for _, tc := range []struct {
		data []byte
		want error
	}{
		{[]byte("x\x00"), web.ErrBinaryFile},
		{bytes.Repeat([]byte("x"), (2<<20)+1), web.ErrFileTooLarge},
	} {
		require.NoError(t, os.WriteFile(path, tc.data, 0o600))
		// Act on the replaced file.
		_, err := nav.OpenNavigation(t.Context(), tokenSelection(token))
		// Assert the viewer classification determines the navigation error.
		require.ErrorIs(t, err, tc.want)
	}
}

// tokenSelection requests navigation using only an existing viewer grant.
func tokenSelection(token string) codenav.Selection {
	return codenav.Selection{
		Token:      token,
		TaskID:     "",
		SessionID:  mo.None[string](),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
		Root:       "",
		Path:       "",
	}
}
