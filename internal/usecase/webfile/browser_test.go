//go:build !integration

package webfile

import (
	"io/fs"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/codenav"
)

// TestLinkedNavigation keeps external results bound to the originating worktree.
func TestLinkedNavigation(t *testing.T) {
	t.Parallel()
	// Arrange a linked browser grant and an imported file outside the selected checkout.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	reader := NewMockHostFileReader(ctrl)
	resolver := NewMockBrowserPathResolver(ctrl)
	svc := New(reader, nil, nil, time.Now, "", mo.None[string](), resolver, nil, nil, nil, nil)
	owner := BrowserOpenOwner{
		SessionID:    mo.None[string](),
		Kind:         BrowserOwnerProject,
		OwnerID:      "project",
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.Some("/repo"),
	}
	root := ResolvedProjectFile{
		Root: "/repo",
		Path: "/repo/index.ts",
	}
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "index.ts").Return(root, nil).Times(4)
	reader.EXPECT().IsDenied(gomock.Any()).Return(false).AnyTimes()
	for _, path := range []string{root.Path, root.Path, "/shared.ts", "/shared.ts"} {
		reader.EXPECT().Open(ctx, path).Return(HostFile{
			Path:    path,
			Size:    1,
			Content: seekable("x"),
		}, nil)
	}
	view, err := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: web.FileBrowserTarget{
			SessionID:    mo.None[string](),
			Kind:         web.TargetKindProject,
			TaskID:       "",
			ProjectKey:   owner.OwnerID,
			WorktreeID:   owner.WorktreeID,
			WorktreePath: owner.WorktreePath,
		},
		Scope: web.OpenFileProject,
		Path:  "index.ts",
	})
	require.NoError(t, err)
	// Act on a linked token and inspect its external target.
	opened, err := svc.OpenNavigation(ctx, codenav.Selection{
		WorktreePath: mo.None[string](),
		Token:        view.Token,
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
		Root:         "",
		Path:         "",
	})
	require.NoError(t, err)
	target, err := opened.Files.Grant(ctx, "/shared.ts", "/shared.ts")
	require.NoError(t, err)
	external, err := svc.InspectFile(ctx, target.Token)
	// Assert the worktree anchor remains valid even though the target itself is external.
	require.NoError(t, err)
	require.True(t, external.ReadOnly)
	// Act on a read-only external target with invalid text.
	_, saveErr := svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        target.Token,
		Content:      "\x00",
		ExpectedHash: "hash",
	})
	// Assert capability rejection precedes content processing.
	require.ErrorIs(t, saveErr, web.ErrFileGrantInvalid)
	// Act with a missing leaf first under the original root, then under a replacement.
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "index.ts").Return(ResolvedProjectFile{
		Root: root.Root,
		Path: "",
	}, fs.ErrNotExist)
	binding, watchErr := svc.ResolveGrantWatch(ctx, view.Token)
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "index.ts").Return(ResolvedProjectFile{
		Root: root.Root,
		Path: "",
	}, fs.ErrNotExist)
	_, leafErr := svc.InspectFile(ctx, view.Token)
	require.ErrorIs(t, leafErr, web.ErrFileNotFound)
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "index.ts").Return(ResolvedProjectFile{
		Root: "/replacement",
		Path: "",
	}, fs.ErrNotExist)
	_, replaced := svc.ResolveGrantWatch(ctx, view.Token)
	// Assert only the original checkout permits observing a missing file.
	require.NoError(t, watchErr)
	require.Equal(t, root.Path, binding.Path)
	require.ErrorIs(t, replaced, web.ErrFileGrantInvalid)
	// Act after the worktree is no longer admitted.
	resolver.EXPECT().
		ResolveProjectFile(ctx, owner, "index.ts").
		Return(ResolvedProjectFile{}, workspace.ErrMissingWorkingDirectory)
	_, err = svc.InspectFile(ctx, target.Token)
	// Assert losing the worktree invalidates the dependent grant.
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
	// Act by retiring the project while its worktree path remains known.
	svc.RevokeProject(owner.OwnerID)
	// Assert both the original grant and external derivative lose their leases.
	_, original := svc.LookupGrantLease(view.Token)
	_, derived := svc.LookupGrantLease(target.Token)
	require.False(t, original)
	require.False(t, derived)
}

// TestOpenBrowserFile checks authorization before granting and normal task attribution after admission.
func TestOpenBrowserFile(t *testing.T) {
	t.Parallel()
	// Arrange a denied path, a protected checkout, and a readable host file.
	ctrl := gomock.NewController(t)
	reader := NewMockHostFileReader(ctrl)
	resolver := NewMockBrowserPathResolver(ctrl)
	svc := New(reader, nil, nil, time.Now, "", mo.None[string](), resolver, nil, nil, nil, nil)
	ctx := t.Context()
	owner := BrowserOpenOwner{
		WorktreePath: mo.None[string](),
		SessionID:    mo.None[string](),
		Kind:         BrowserOwnerTask,
		OwnerID:      "task",
		WorktreeID:   mo.None[string](),
	}
	target := web.FileBrowserTarget{
		WorktreePath: mo.None[string](),
		SessionID:    mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "task",
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "blocked.txt").Return(ResolvedProjectFile{}, ErrDenied)
	resolver.EXPECT().
		ResolveProjectFile(ctx, owner, "file.txt").
		Return(ResolvedProjectFile{}, workspace.ErrWorkingDirectoryProtected)
	origin := web.FileOrigin{
		Kind: web.FileOriginTask,
		ID:   "task",
	}
	gomock.InOrder(
		resolver.EXPECT().ResolveHostFile(ctx, owner, "/notes.txt").Return("/notes.txt", nil),
		reader.EXPECT().IsDenied("/notes.txt").Return(false),
		reader.EXPECT().Open(ctx, "/notes.txt").Return(HostFile{
			Path:    "/notes.txt",
			Size:    5,
			Content: seekable("notes"),
		}, nil),
	)

	// Act on project and host selections.
	_, denied := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: target,
		Scope:  web.OpenFileProject,
		Path:   "blocked.txt",
	})
	_, protected := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: target,
		Scope:  web.OpenFileProject,
		Path:   "file.txt",
	})
	view, err := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: target,
		Scope:  web.OpenFileHost,
		Path:   "/notes.txt",
	})
	// Assert neither denial reaches the reader, and the admitted file uses a revocable task grant.
	require.ErrorIs(t, denied, web.ErrFileProtectedPath)
	require.ErrorIs(t, protected, web.ErrFileProtectedPath)
	require.ErrorIs(t, protected, workspace.ErrWorkingDirectoryProtected)
	require.NoError(t, err)
	require.NotEmpty(t, view.Token)
	require.True(t, view.HostUser.IsNone())
	require.Equal(t, origin, view.Origin)
	require.Equal(t, "notes", view.Text.OrEmpty())

	// Act by revoking the task, then attempting a token read.
	svc.RevokeOrigins([]string{"task"}, nil)
	_, err = svc.InspectFile(ctx, view.Token)
	// Assert browser grants share normal deletion revocation.
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
}

// TestMemberNavigation keeps Files grants anchored to a member subdirectory, not the Diff root.
func TestMemberNavigation(t *testing.T) {
	t.Parallel()
	// Arrange a member with a narrower Files root than its repository.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	reader := NewMockHostFileReader(ctrl)
	resolver := NewMockBrowserPathResolver(ctrl)
	svc := New(reader, nil, nil, time.Now, "", mo.None[string](), resolver, nil, nil, nil, nil)
	member := mo.Some("member")
	owner := BrowserOpenOwner{
		Kind:         BrowserOwnerTask,
		OwnerID:      "task",
		SessionID:    member,
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.None[string](),
	}
	root := ResolvedProjectFile{
		Root: "/repo/sub",
		Path: "/repo/sub/index.ts",
	}
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "index.ts").Return(root, nil).Times(3)
	reader.EXPECT().IsDenied(gomock.Any()).Return(false).AnyTimes()
	for _, path := range []string{root.Path, root.Path, "/repo/shared.ts"} {
		reader.EXPECT().Open(ctx, path).Return(HostFile{
			Path:    path,
			Size:    1,
			Content: seekable("x"),
		}, nil)
	}
	view, err := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: web.FileBrowserTarget{
			Kind:         web.TargetKindTask,
			TaskID:       "task",
			SessionID:    member,
			ProjectKey:   "",
			WorktreeID:   mo.None[string](),
			WorktreePath: mo.None[string](),
		},
		Scope: web.OpenFileProject,
		Path:  "index.ts",
	})
	require.NoError(t, err)
	opened, err := svc.OpenNavigation(ctx, codenav.Selection{
		Token:        view.Token,
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.None[string](),
		Root:         "",
		Path:         "",
	})
	require.NoError(t, err)
	// Act on a module outside the member's directory, then lose the member.
	external, err := opened.Files.Grant(ctx, "/repo/shared.ts", "/repo/shared.ts")
	require.NoError(t, err)
	resolver.EXPECT().
		ResolveProjectFile(ctx, owner, "index.ts").
		Return(ResolvedProjectFile{}, review.ErrUnknownSession).
		Times(2)
	_, readErr := svc.InspectFile(ctx, external.Token)
	_, saveErr := svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        view.Token,
		Content:      "next",
		ExpectedHash: "hash",
	})
	// Assert the derived grant cannot fall back to review admission and the save reports the lost selector.
	require.True(t, external.ReadOnly)
	require.ErrorIs(t, readErr, web.ErrFileGrantInvalid)
	require.ErrorIs(t, saveErr, review.ErrUnknownSession)
}
