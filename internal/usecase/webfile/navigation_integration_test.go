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
	engine "github.com/n-r-w/subfleet/internal/infra/codenav"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	"github.com/n-r-w/subfleet/internal/usecase/codenav"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

//go:generate go tool mockgen -destination=checkout_mock_test.go -package=webfile_test -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/webfile RootVerifier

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
	authorizer := NewMockRootVerifier(gomock.NewController(t))
	selection := codenav.Selection{
		WorktreePath: mo.None[string](),
		Token:        "",
		TaskID:       "task",
		SessionID:    mo.Some("member"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
		Root:         root,
		Path:         "main.ts",
	}
	authTarget := webfile.FileCheckout{
		WorktreePath: mo.None[string](),
		TaskID:       "task",
		SessionID:    selection.SessionID,
		ProjectKey:   mo.None[string](),
		WorktreeID:   mo.None[string](),
		ExpectedRoot: root,
	}
	authorizer.EXPECT().VerifyFileRoot(ctx, authTarget).Return(nil).Times(5)
	files := webfile.New(host, host, browser, time.Now, base, mo.None[string](), nil, nil, nil, browser, authorizer)
	// Act on the selected working file.
	opened, err := files.OpenNavigation(ctx, selection)
	// Assert the revision preserves raw bytes and the engine sees normalized imports.
	require.NoError(t, err)
	require.Equal(t, source, opened.Path)
	require.Equal(t, root, opened.Root)
	require.Equal(t, raw, opened.Raw)
	text, err := opened.Files.Read(ctx, external)
	require.NoError(t, err)
	require.Equal(t, "export const answer = 42\n", text.Text)
	// Act on denied imports and checkout escapes through links.
	require.NoError(t, os.Symlink(external, filepath.Join(root, "link.ts")))
	for _, path := range []string{blocked, filepath.Join(root, "link.ts")} {
		_, readErr := opened.Files.Read(ctx, path)
		_, grantErr := opened.Files.Grant(ctx, path, path)
		// Assert neither snippets nor tokens can escape admission.
		require.Error(t, readErr)
		require.Error(t, grantErr)
	}
	// Act on a symlink supplied as a working-diff source.
	invalid := selection
	invalid.Path = "link.ts"
	_, err = files.OpenNavigation(ctx, invalid)
	// Assert the project rejection is reported as an ordinary file-admission error.
	require.ErrorIs(t, err, web.ErrFileNonRegular)
	// Act on an external file also reachable through a normal host grant.
	target, err := opened.Files.Grant(ctx, external, external)
	require.NoError(t, err)
	view, err := files.InspectFile(ctx, target.Token)
	require.NoError(t, err)
	writable := files.IssueGrant(view.Origin, external)
	_, err = files.SaveFile(ctx, web.SaveFileCommand{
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
	local, err := opened.Files.Grant(ctx, sibling, sibling)
	require.NoError(t, err)
	next, err := files.OpenNavigation(ctx, tokenSelection(local.Token))
	// Assert a second jump still uses the selected checkout, not the parent task base.
	require.NoError(t, err)
	require.Equal(t, root, next.Root)
	require.Equal(t, "local.ts", local.DisplayPath)
	require.False(t, local.ReadOnly)
	// Act on a session-scoped save.
	saved, err := files.SaveFile(ctx, web.SaveFileCommand{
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
		{review.ErrUnknownSession, web.ErrFileGrantInvalid},
		{review.ErrProtected, web.ErrFileProtectedPath},
		{review.ErrGitUnavailable, review.ErrGitUnavailable},
	} {
		authorizer.EXPECT().VerifyFileRoot(ctx, authTarget).Return(tc.cause)
		// Act with a matching hash.
		_, saveErr := files.SaveFile(ctx, web.SaveFileCommand{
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
	// Act after the member checkout becomes guarded.
	authorizer.EXPECT().VerifyFileRoot(ctx, authTarget).Return(review.ErrStale)
	_, err = files.InspectFile(ctx, target.Token)
	// Assert external reads still require the original review root.
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
	// Act by revoking only the selected session and reopening its grant.
	files.RevokeOrigins(nil, []string{"member"})
	_, err = files.InspectFile(ctx, local.Token)
	// Assert the session capability expires independently of its parent task.
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
	// Act on an ordinary host grant without checkout provenance.
	hostSource, err := files.OpenNavigation(ctx, tokenSelection(writable))
	require.NoError(t, err)
	paths, _, err := hostSource.Files.Paths(ctx)
	// Assert no implicit crawl and same-file jumps preserve existing rights.
	require.NoError(t, err)
	require.Empty(t, paths)
	same, err := hostSource.Files.Grant(ctx, external, external)
	require.NoError(t, err)
	require.Equal(t, writable, same.Token)
	require.False(t, same.ReadOnly)
}

// TestNavigationAliases follows multiple import routes through one physical declaration.
func TestNavigationAliases(t *testing.T) {
	t.Parallel()
	// Arrange a writable checkout and two external aliases, one through the other.
	ctx := t.Context()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	root := filepath.Join(base, "repo")
	require.NoError(t, os.Mkdir(root, 0o700))
	main, lib := filepath.Join(root, "main.ts"), filepath.Join(root, "lib.ts")
	alias, chain := filepath.Join(base, "alias.ts"), filepath.Join(base, "zchain.ts")
	const body = "export const value = 42\nconsole.log(value)\n"
	require.NoError(t, os.WriteFile(main, []byte("export const old = 1"), 0o600))
	require.NoError(t, os.WriteFile(lib, []byte(body), 0o600))
	require.NoError(t, os.Symlink(lib, alias))
	require.NoError(t, os.Symlink(alias, chain))
	require.NoError(t, os.Symlink(main, filepath.Join(base, "self.ts")))
	host := hostfile.New(func(string) bool { return false })
	browser := projectdir.NewBrowser(host, base)
	verifier := NewMockRootVerifier(gomock.NewController(t))
	verifier.EXPECT().VerifyFileRoot(ctx, gomock.Any()).Return(nil).AnyTimes()
	files := webfile.New(host, host, browser, time.Now, base, mo.None[string](), nil, nil, nil, browser, verifier)
	resolver := engine.New()
	nav := codenav.New(files, resolver)
	cmd := web.CodeNavigationCommand{
		Token:        "",
		ExpectedHash: mo.None[string](),
		Target: web.ReviewTarget{
			WorktreePath: mo.None[string](),
			Kind:         web.TargetKindTask,
			TaskID:       "task",
			SessionID:    mo.None[string](),
			ProjectKey:   "",
			WorktreeID:   mo.None[string](),
		},
		Root:       root,
		Path:       "main.ts",
		Content:    mo.None[string](),
		Line:       3,
		Character:  0,
		References: false,
	}
	const direct = "import {value as D} from './lib'\n"
	const chainImport = "import {value as B} from '../zchain'\n"
	const links = "import {value as A} from '../alias'\n" + chainImport
	var writable, external string
	// Discovery sorts paths: alias.ts precedes repo/lib.ts, while zchain.ts follows it.
	for _, draft := range []struct {
		text    string
		line    int
		columns []int
	}{
		{links + direct + "D + A + B", 3, []int{0, 4, 8}},
		{direct + chainImport + "D + B", 2, []int{0, 4}},
	} {
		cmd.Content, cmd.Line = mo.Some(draft.text), draft.line
		for _, col := range draft.columns {
			// Act on each binding against the same cached module.
			cmd.Character = col
			result, navErr := nav.NavigateCode(ctx, cmd)
			// Assert the selected spelling governs rights, not the discovery order.
			require.NoError(t, navErr)
			require.Len(t, result.Locations, 1)
			loc := result.Locations[0]
			require.Equal(t, lib, loc.Path)
			require.Equal(t, col != 0, loc.ReadOnly)
			if col == 0 {
				writable = loc.Token
			} else {
				external = loc.Token
			}
		}
	}
	// Act by opening the external grant.
	aliasView, err := files.InspectFile(ctx, external)
	// Assert inspection preserves external rights.
	require.NoError(t, err)
	require.True(t, aliasView.ReadOnly)
	// Act with a current hash through that grant.
	_, err = files.SaveFile(ctx, web.SaveFileCommand{
		Token:        external,
		ExpectedHash: aliasView.ContentHash.MustGet(),
		Content:      "bad",
	})
	// Assert the alias cannot authorize a write.
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
	// Act on the indirect alias, without a direct import.
	cmd.Content = mo.Some(links + "A + B")
	cmd.Line, cmd.Character, cmd.References = 2, 4, true
	refs, err := nav.NavigateCode(ctx, cmd)
	// Assert one copy of the rooted use with the containing file's rights.
	require.NoError(t, err)
	require.Len(t, refs.Locations, 3)
	use := refs.Locations[2]
	require.Equal(t, writable, use.Token)
	require.Equal(t, "console.log(value)", use.Preview.MustGet())
	// Act on a dirty export unavailable on disk.
	cmd.Content = mo.Some("import {fresh as F} from '../self'\nexport const fresh = 1\nF")
	cmd.Character, cmd.References = 0, false
	self, err := nav.NavigateCode(ctx, cmd)
	// Assert the alias resolves in the editor revision.
	require.NoError(t, err)
	require.Len(t, self.Locations, 1)
	require.True(t, self.Locations[0].SameFile)
	require.False(t, self.Locations[0].ReadOnly)
	require.Equal(t, 1, self.Locations[0].Line)
	// Arrange a selected route that changes after analysis.
	active, err := files.OpenNavigation(ctx, codenav.Selection{
		WorktreePath: mo.None[string](),
		Token:        "",
		TaskID:       "task",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
		Root:         root,
		Path:         "main.ts",
	})
	require.NoError(t, err)
	// Act on the second alias before either link changes.
	hits, err := resolver.Navigate(ctx, codenav.Query{
		Root:       root,
		Path:       main,
		Text:       links + direct + "B",
		Line:       3,
		Character:  0,
		References: false,
		Files:      active.Files,
	})
	// Assert the resolver selected the exact spelling even among equivalent external routes.
	require.NoError(t, err)
	require.Len(t, hits.Locations, 1)
	hit := hits.Locations[0]
	require.Equal(t, chain, hit.OpeningPath)
	require.Equal(t, lib, hit.Path)
	// Arrange a new destination for only the selected alias.
	require.NoError(t, os.Remove(chain))
	require.NoError(t, os.Symlink(main, chain))
	// Act on the original match after retargeting.
	_, err = active.Files.Grant(ctx, hit.OpeningPath, hit.Path)
	// Assert an alternative route cannot rescue the jump.
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
	// Act again after the link now points to a different file.
	cmd.Content = mo.Some(links + "B")
	stale, err := nav.NavigateCode(ctx, cmd)
	// Assert the cached module does not retain the old binding.
	require.NoError(t, err)
	require.Empty(t, stale.Locations)
	// Arrange a dependency relative to the physical target, not its alias.
	nextPath := filepath.Join(root, "next.ts")
	require.NoError(t, os.WriteFile(nextPath, []byte(body), 0o600))
	// Act on the previously issued external token.
	next, err := nav.NavigateCode(ctx, web.CodeNavigationCommand{
		Token:        external,
		ExpectedHash: mo.None[string](),
		Target:       web.ReviewTarget{},
		Root:         "",
		Path:         "",
		Content:      mo.Some("import {value} from './next'\nvalue"),
		Line:         1,
		Character:    0,
		References:   false,
	})
	// Assert the grant remains pinned and never upgrades on re-entry.
	require.NoError(t, err)
	require.Len(t, next.Locations, 1)
	require.Equal(t, nextPath, next.Locations[0].Path)
	require.True(t, next.Locations[0].ReadOnly)
	// Arrange an external route to checkout metadata.
	metadata := filepath.Join(root, ".git", "private.ts")
	require.NoError(t, os.Mkdir(filepath.Dir(metadata), 0o700))
	require.NoError(t, os.WriteFile(metadata, []byte(body), 0o600))
	denied := filepath.Join(base, "denied.ts")
	require.NoError(t, os.Symlink(metadata, denied))
	// Act by reading through the external route.
	_, err = active.Files.Read(ctx, denied)
	// Assert checkout admission applies to the destination too.
	require.Error(t, err)
	// Arrange oversized sources behind a denied alias and an admitted route.
	large := bytes.Repeat([]byte("x"), (2<<20)+1)
	require.NoError(t, os.WriteFile(metadata, large, 0o600))
	other := filepath.Join(base, "large.txt")
	require.NoError(t, os.WriteFile(other, large, 0o600))
	require.NoError(t, os.Symlink(other, filepath.Join(base, "generated.ts")))
	cmd.Content = mo.Some("import {unused} from '../generated.ts'\n" + direct + "D")
	cmd.Line, cmd.Character, cmd.References = 2, 0, false
	// Act with a compatible spelling that resolves outside the script family.
	complete, err := nav.NavigateCode(ctx, cmd)
	// Assert an incompatible physical target cannot suppress a unique jump.
	require.NoError(t, err)
	require.Len(t, complete.Locations, 1)
	require.False(t, complete.Truncated)
	// Arrange a compatible oversized file inside the checkout.
	require.NoError(t, os.WriteFile(filepath.Join(root, "large.ts"), large, 0o600))
	// Act on both routes.
	_, deniedErr := active.Files.Read(ctx, denied)
	_, sizeErr := active.Files.Read(ctx, filepath.Join(root, "large.ts"))
	// Assert only admitted files reveal a size limit.
	require.Error(t, deniedErr)
	require.NotErrorIs(t, deniedErr, codenav.ErrFileTooLarge)
	require.ErrorIs(t, sizeErr, codenav.ErrFileTooLarge)
	// Act on the independently admitted direct route.
	view, err := files.InspectFile(ctx, writable)
	// Assert inspection retains write access.
	require.NoError(t, err)
	require.False(t, view.ReadOnly)
	// Act by saving directly.
	saved, err := files.SaveFile(
		ctx,
		web.SaveFileCommand{
			Token:        writable,
			ExpectedHash: view.ContentHash.MustGet(),
			Content:      "changed",
		},
	)
	// Assert it still permits replacement.
	require.NoError(t, err)
	require.Equal(t, lib, saved.Path)
}

// TestNavigationReplacement verifies content admission after a viewer file changes on disk.
func TestNavigationReplacement(t *testing.T) {
	t.Parallel()
	// Arrange a host grant for a source path.
	base := t.TempDir()
	path := filepath.Join(base, "main.ts")
	host := hostfile.New(func(string) bool { return false })
	files := webfile.New(host, host, nil, time.Now, base, mo.None[string](), nil, nil, nil, nil, nil)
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
		_, err := files.OpenNavigation(t.Context(), tokenSelection(token))
		// Assert the viewer classification determines the navigation error.
		require.ErrorIs(t, err, tc.want)
	}
}

// tokenSelection requests navigation using only an existing viewer grant.
func tokenSelection(token string) codenav.Selection {
	return codenav.Selection{
		WorktreePath: mo.None[string](),
		Token:        token,
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
		Root:         "",
		Path:         "",
	}
}
