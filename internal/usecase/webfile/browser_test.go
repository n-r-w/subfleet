//go:build !integration

package webfile

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestOpenBrowserFile checks authorization before granting and normal task attribution after admission.
func TestOpenBrowserFile(t *testing.T) {
	t.Parallel()
	// Arrange a denied path, a protected checkout, and a readable host file.
	ctrl := gomock.NewController(t)
	reader := NewMockHostFileReader(ctrl)
	resolver := NewMockBrowserPathResolver(ctrl)
	svc := New(reader, nil, nil, time.Now, "", mo.None[string](), resolver, nil, nil)
	ctx := t.Context()
	owner := BrowserOpenOwner{
		Kind:       BrowserOwnerTask,
		OwnerID:    "task",
		WorktreeID: mo.None[string](),
	}
	target := web.FileBrowserTarget{
		Kind:       web.TargetKindTask,
		TaskID:     "task",
		ProjectKey: "",
		WorktreeID: mo.None[string](),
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
	// Assert neither denial reaches the reader or exposes the cause, and the admitted file uses a revocable task grant.
	require.ErrorIs(t, denied, web.ErrFileGrantInvalid)
	require.ErrorIs(t, protected, web.ErrFileGrantInvalid)
	require.NotErrorIs(t, protected, workspace.ErrWorkingDirectoryProtected)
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
