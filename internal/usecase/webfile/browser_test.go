//go:build !integration

package webfile

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// TestOpenBrowserFile checks authorization before granting and normal task attribution after admission.
func TestOpenBrowserFile(t *testing.T) {
	t.Parallel()
	// Arrange one denied project path and one readable host file.
	ctrl := gomock.NewController(t)
	reader := NewMockHostFileReader(ctrl)
	resolver := NewMockBrowserPathResolver(ctrl)
	svc := New(reader, time.Now, "", resolver)
	ctx := t.Context()
	owner := BrowserOpenOwner{
		OriginKind: web.FileOriginTask,
		OwnerID:    "task",
		WorktreeID: mo.None[string](),
	}
	target := web.FileBrowserTarget{
		Kind:       web.TargetKindTask,
		TaskID:     "task",
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	}
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "blocked.txt").Return("", ErrDenied)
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
	view, err := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: target,
		Scope:  web.OpenFileHost,
		Path:   "/notes.txt",
	})
	// Assert the denied path never reaches the reader and the admitted file uses the usual revocable task grant.
	require.ErrorIs(t, denied, web.ErrFileGrantInvalid)
	require.NoError(t, err)
	require.NotEmpty(t, view.Token)
	require.Equal(t, origin, view.Origin)
	require.Equal(t, "notes", view.Text.OrEmpty())

	// Act by revoking the task, then attempting a token read.
	svc.RevokeOrigins([]string{"task"}, nil)
	_, err = svc.InspectFile(ctx, view.Token)
	// Assert browser grants share normal deletion revocation.
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
}
