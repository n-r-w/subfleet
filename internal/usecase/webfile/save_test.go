//go:build !integration

package webfile

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/filerevision"
)

// TestGrantProvenanceSeparatesProjectAndHostOpens verifies that opening the same physical file through
// Project vs Host produces distinct tokens and routes saves to their respective scoped writers.
func TestGrantProvenanceSeparatesProjectAndHostOpens(t *testing.T) {
	t.Parallel()
	// Arrange one physical Markdown file opened through both Project and Host scopes for the same project owner.
	ctrl := gomock.NewController(t)
	reader := NewMockHostFileReader(ctrl)
	hostWriter := NewMockHostFileWriter(ctrl)
	projectWriter := NewMockProjectFileWriter(ctrl)
	resolver := NewMockBrowserPathResolver(ctrl)
	svc := New(reader, hostWriter, projectWriter, time.Now, "", mo.None[string](), resolver, nil, nil, nil, nil)
	ctx := t.Context()

	target := web.FileBrowserTarget{
		WorktreePath: mo.None[string](),
		SessionID:    mo.None[string](),
		Kind:         web.TargetKindProject,
		TaskID:       "",
		ProjectKey:   "proj-1",
		WorktreeID:   mo.None[string](),
	}
	owner := BrowserOpenOwner{
		WorktreePath: mo.None[string](),
		SessionID:    mo.None[string](),
		Kind:         BrowserOwnerProject,
		OwnerID:      "proj-1",
		WorktreeID:   mo.None[string](),
	}
	const root, rel, abs = "/repo", "docs/readme.md", "/repo/docs/readme.md"
	const initial, savedProject, savedHost = "initial\n", "[Ref](other.txt)\n", "host edit\n"

	resolver.EXPECT().ResolveProjectFile(ctx, owner, rel).Return(ResolvedProjectFile{
		Root: root,
		Path: abs,
	}, nil).Times(5)
	resolver.EXPECT().ResolveHostFile(ctx, owner, abs).Return(abs, nil).Times(2)
	reader.EXPECT().IsDenied(abs).Return(false).AnyTimes()
	reader.EXPECT().IsDenied("/repo/docs/other.txt").Return(false)

	reader.EXPECT().Open(ctx, abs).Return(HostFile{
		Path:    abs,
		Size:    int64(len(initial)),
		Content: seekable(initial),
	}, nil).Times(4)
	projectWriter.EXPECT().
		WriteProjectFile(ctx, root, rel, []byte(savedProject), filerevision.Hash([]byte(initial)), gomock.Any()).
		DoAndReturn(func(
			_ any,
			_, _ string,
			_ []byte,
			_ string,
			policy WriteTargetPolicy,
		) (WriteOutcome, error) {
			require.Equal(t, int64(maxTextPreviewBytes), policy.MaxTargetBytes)
			require.NotNil(t, policy.AllowTarget)
			require.True(t, policy.AllowTarget(abs))
			return WriteOutcome{
				ContentHash:  filerevision.Hash([]byte(savedProject)),
				Size:         int64(len(savedProject)),
				ResolvedPath: abs,
			}, nil
		})

	hostWriter.EXPECT().
		WriteHostFile(ctx, abs, []byte(savedHost), filerevision.Hash([]byte(savedProject)), gomock.Any()).
		DoAndReturn(func(
			_ any,
			_ string,
			_ []byte,
			_ string,
			policy WriteTargetPolicy,
		) (WriteOutcome, error) {
			require.Equal(t, int64(maxTextPreviewBytes), policy.MaxTargetBytes)
			require.NotNil(t, policy.AllowTarget)
			require.True(t, policy.AllowTarget(abs))
			return WriteOutcome{
				ContentHash:  filerevision.Hash([]byte(savedHost)),
				Size:         int64(len(savedHost)),
				ResolvedPath: abs,
			}, nil
		})

	// Act by opening the file twice in each admission, then saving once through each token.
	projView1, err := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: target,
		Scope:  web.OpenFileProject,
		Path:   rel,
	})
	require.NoError(t, err)
	projView2, err := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: target,
		Scope:  web.OpenFileProject,
		Path:   rel,
	})
	require.NoError(t, err)
	hostView1, err := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: target,
		Scope:  web.OpenFileHost,
		Path:   abs,
	})
	require.NoError(t, err)
	hostView2, err := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: target,
		Scope:  web.OpenFileHost,
		Path:   abs,
	})
	require.NoError(t, err)

	// Assert identical scopes deduplicate while Project and Host grants remain distinct tokens.
	require.Equal(t, projView1.Token, projView2.Token)
	require.Equal(t, hostView1.Token, hostView2.Token)
	require.NotEqual(t, projView1.Token, hostView1.Token)

	// Act by saving through the Project grant and verifying refreshed hash, text, and Markdown file_links.
	projSaved, err := svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        projView1.Token,
		Content:      savedProject,
		ExpectedHash: filerevision.Hash([]byte(initial)),
	})
	require.NoError(t, err)
	require.Equal(t, projView1.Token, projSaved.Token)
	require.Equal(t, mo.Some(savedProject), projSaved.Text)
	require.Equal(t, mo.Some(filerevision.Hash([]byte(savedProject))), projSaved.ContentHash)
	require.Len(t, projSaved.FileLinks, 1)
	require.Equal(t, "other.txt", projSaved.FileLinks[0].RawTarget)

	// Act by saving through the Host grant and verifying refreshed hash and text.
	hostSaved, err := svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        hostView1.Token,
		Content:      savedHost,
		ExpectedHash: filerevision.Hash([]byte(savedProject)),
	})
	require.NoError(t, err)
	require.Equal(t, hostView1.Token, hostSaved.Token)
	require.Equal(t, mo.Some(savedHost), hostSaved.Text)
	require.Equal(t, mo.Some(filerevision.Hash([]byte(savedHost))), hostSaved.ContentHash)
}

// TestSaveFileValidationAndErrors covers validation caps, conflict hashes, stale checkouts, and policy denials.
func TestSaveFileValidationAndErrors(t *testing.T) {
	t.Parallel()
	// Arrange a service with active host and project grants.
	ctrl := gomock.NewController(t)
	reader := NewMockHostFileReader(ctrl)
	hostWriter := NewMockHostFileWriter(ctrl)
	projectWriter := NewMockProjectFileWriter(ctrl)
	resolver := NewMockBrowserPathResolver(ctrl)
	svc := New(reader, hostWriter, projectWriter, time.Now, "", mo.None[string](), resolver, nil, nil, nil, nil)
	ctx := t.Context()

	reader.EXPECT().IsDenied("/host.txt").Return(false).Times(2)
	hostToken := svc.IssueGrant(sessionOrigin("s1"), "/host.txt")

	owner := BrowserOpenOwner{
		WorktreePath: mo.None[string](),
		SessionID:    mo.None[string](),
		Kind:         BrowserOwnerProject,
		OwnerID:      "p1",
		WorktreeID:   mo.Some("wt1"),
	}
	target := web.FileBrowserTarget{
		WorktreePath: mo.None[string](),
		SessionID:    mo.None[string](),
		Kind:         web.TargetKindProject,
		TaskID:       "",
		ProjectKey:   "p1",
		WorktreeID:   mo.Some("wt1"),
	}
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "a.go").Return(ResolvedProjectFile{
		Root: "/wt1",
		Path: "/wt1/a.go",
	}, nil)
	reader.EXPECT().IsDenied("/wt1/a.go").Return(false)
	reader.EXPECT().Open(ctx, "/wt1/a.go").Return(HostFile{
		Path:    "/wt1/a.go",
		Size:    2,
		Content: seekable("ok"),
	}, nil)
	// ResolveProjectFile is also called by grantCheckout during InspectFile.
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "a.go").Return(ResolvedProjectFile{
		Root: "/wt1",
		Path: "/wt1/a.go",
	}, nil)
	projView, err := svc.OpenBrowserFile(ctx, web.OpenBrowserFileRequest{
		Target: target,
		Scope:  web.OpenFileProject,
		Path:   "a.go",
	})
	require.NoError(t, err)

	// Act and assert input validation rejects empty expected_hash, NUL bytes, invalid UTF-8, and > 2 MiB payloads.
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        hostToken,
		Content:      "x",
		ExpectedHash: "  ",
	})
	require.ErrorIs(t, err, web.ErrBrowserInvalidInput)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        hostToken,
		Content:      "a\x00b",
		ExpectedHash: "abc",
	})
	require.ErrorIs(t, err, web.ErrFileInvalidContent)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        hostToken,
		Content:      string([]byte{0xff, 0xfe}),
		ExpectedHash: "abc",
	})
	require.ErrorIs(t, err, web.ErrFileInvalidContent)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        hostToken,
		Content:      strings.Repeat("a", maxTextPreviewBytes+1),
		ExpectedHash: "abc",
	})
	require.ErrorIs(t, err, web.ErrFilePayloadTooLarge)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        "unknown",
		Content:      "ok",
		ExpectedHash: "abc",
	})
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)

	// Act and assert host writer conflict surfaces FileConflictError with current_hash.
	hostWriter.EXPECT().
		WriteHostFile(ctx, "/host.txt", []byte("next"), "old", gomock.Any()).
		Return(WriteOutcome{}, &ConflictError{CurrentHash: "cur123"})
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        hostToken,
		Content:      "next",
		ExpectedHash: "old",
	})
	var conflict *web.FileConflictError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, "cur123", conflict.CurrentHash)

	// Act and assert host writer target eligibility errors map to typed non-conflict controller sentinels.
	reader.EXPECT().IsDenied("/host.txt").Return(false).Times(2)
	hostWriter.EXPECT().
		WriteHostFile(ctx, "/host.txt", []byte("next"), "old", gomock.Any()).
		Return(WriteOutcome{}, ErrFileTooLarge)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        hostToken,
		Content:      "next",
		ExpectedHash: "old",
	})
	require.ErrorIs(t, err, web.ErrFileTooLarge)

	hostWriter.EXPECT().
		WriteHostFile(ctx, "/host.txt", []byte("next"), "old", gomock.Any()).
		Return(WriteOutcome{}, ErrBinaryFile)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        hostToken,
		Content:      "next",
		ExpectedHash: "old",
	})
	require.ErrorIs(t, err, web.ErrBinaryFile)

	// Act and assert unknown grant scopes fail explicitly with ErrFileGrantInvalid instead of calling hostWriter.
	unknownScopeToken := svc.grants.issue(grantKey{
		origin:       sessionOrigin("s1"),
		sessionID:    mo.None[string](),
		admission:    grantAdmission("unknown"),
		path:         "/host.txt",
		root:         "",
		checkoutID:   "",
		isReadOnly:   false,
		worktreePath: mo.None[string](),
		relativePath: "",
	})
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        unknownScopeToken,
		Content:      "next",
		ExpectedHash: "old",
	})
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)

	// Act and assert host policy denial after grant issuance returns ErrFileProtectedPath without invoking writer.
	reader.EXPECT().IsDenied("/host.txt").Return(true)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        hostToken,
		Content:      "next",
		ExpectedHash: "old",
	})
	require.ErrorIs(t, err, web.ErrFileProtectedPath)

	// Act and assert moved checkout root returns ErrStaleCheckout, missing file returns ErrFileNotFound,
	// and removed project/worktree returns ErrFileGrantInvalid.
	resolver.EXPECT().ResolveProjectFile(ctx, owner, "a.go").Return(ResolvedProjectFile{
		Root: "/moved",
		Path: "/moved/a.go",
	}, nil)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        projView.Token,
		Content:      "next",
		ExpectedHash: "old",
	})
	require.ErrorIs(t, err, workspace.ErrStaleCheckout)

	resolver.EXPECT().ResolveProjectFile(ctx, owner, "a.go").Return(ResolvedProjectFile{}, fs.ErrNotExist)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        projView.Token,
		Content:      "next",
		ExpectedHash: "old",
	})
	require.ErrorIs(t, err, web.ErrFileNotFound)

	resolver.EXPECT().
		ResolveProjectFile(ctx, owner, "a.go").
		Return(ResolvedProjectFile{}, workspace.ErrWorktreeNotFound)
	_, err = svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        projView.Token,
		Content:      "next",
		ExpectedHash: "old",
	})
	require.ErrorIs(t, err, web.ErrFileGrantInvalid)
}

// TestSaveCheckoutFileValidationAndErrorMapping checks the 1 MiB diff cap, UTF-8 checks, and writer error mapping.
func TestSaveCheckoutFileValidationAndErrorMapping(t *testing.T) {
	t.Parallel()
	// Arrange a service backed by a mocked ProjectFileWriter.
	ctrl := gomock.NewController(t)
	projectWriter := NewMockProjectFileWriter(ctrl)
	svc := New(
		NewMockHostFileReader(ctrl),
		nil,
		projectWriter,
		time.Now,
		"",
		mo.None[string](),
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	ctx := t.Context()

	// Act and assert 1 MiB cap and UTF-8/NUL validation precede writer invocation.
	_, err := svc.SaveCheckoutFile(ctx, "/repo", "a.go", []byte("a\x00b"), "abc")
	require.ErrorIs(t, err, web.ErrFileInvalidContent)
	_, err = svc.SaveCheckoutFile(
		ctx,
		"/repo",
		"a.go",
		[]byte(strings.Repeat("a", review.MaxPreviewBlobBytes+1)),
		"abc",
	)
	require.ErrorIs(t, err, web.ErrFilePayloadTooLarge)

	// Act and assert valid write passes the 1 MiB diff limit and returns hash and size.
	projectWriter.EXPECT().
		WriteProjectFile(ctx, "/repo", "a.go", []byte("ok\n"), "h0", gomock.Any()).
		DoAndReturn(func(
			_ any,
			_, _ string,
			_ []byte,
			_ string,
			policy WriteTargetPolicy,
		) (WriteOutcome, error) {
			require.Equal(t, int64(review.MaxPreviewBlobBytes), policy.MaxTargetBytes)
			require.Nil(t, policy.AllowTarget)
			return WriteOutcome{
				ContentHash:  "h1",
				Size:         3,
				ResolvedPath: "/repo/a.go",
			}, nil
		})
	saved, err := svc.SaveCheckoutFile(ctx, "/repo", "a.go", []byte("ok\n"), "h0")
	require.NoError(t, err)
	require.Equal(t, "h1", saved.ContentHash)
	require.Equal(t, int64(3), saved.Size)

	// Act and assert typed error mappings preserve conflict hash, protection, target eligibility, and OS classifications.
	cases := []struct {
		writerErr error
		wantErr   error
	}{
		{ErrDenied, review.ErrProtected},
		{ErrInvalidPath, web.ErrBrowserInvalidInput},
		{ErrNotFound, web.ErrFileNotFound},
		{ErrPermission, web.ErrFilePermissionDenied},
		{ErrNonRegular, web.ErrFileNonRegular},
		{ErrFileTooLarge, web.ErrFileTooLarge},
		{ErrBinaryFile, web.ErrBinaryFile},
		{errors.New("disk full"), nil},
	}
	for _, tc := range cases {
		projectWriter.EXPECT().
			WriteProjectFile(ctx, "/repo", "a.go", []byte("x"), "h1", gomock.Any()).
			Return(WriteOutcome{}, tc.writerErr)
		_, saveErr := svc.SaveCheckoutFile(ctx, "/repo", "a.go", []byte("x"), "h1")
		if tc.wantErr != nil {
			require.ErrorIs(t, saveErr, tc.wantErr)
		} else {
			require.ErrorIs(t, saveErr, tc.writerErr)
		}
	}

	projectWriter.EXPECT().
		WriteProjectFile(ctx, "/repo", "a.go", []byte("x"), "h1", gomock.Any()).
		Return(WriteOutcome{}, &ConflictError{CurrentHash: "h2"})
	_, err = svc.SaveCheckoutFile(ctx, "/repo", "a.go", []byte("x"), "h1")
	var conflict *web.FileConflictError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, "h2", conflict.CurrentHash)
}

// TestSaveFileBuildsViewFromCommittedOutcomeWithoutReopening verifies that SaveFile acknowledges the exact
// committed bytes and outcome hash (including Markdown links relative to ResolvedPath) without re-reading disk.
func TestSaveFileBuildsViewFromCommittedOutcomeWithoutReopening(t *testing.T) {
	t.Parallel()
	// Arrange a host Markdown grant opened through a symlink whose committed outcome carries ResolvedPath.
	ctrl := gomock.NewController(t)
	reader := NewMockHostFileReader(ctrl)
	hostWriter := NewMockHostFileWriter(ctrl)
	svc := New(reader, hostWriter, nil, time.Now, "", mo.None[string](), nil, nil, nil, nil, nil)
	ctx := t.Context()

	const linkPath, resolvedPath = "/links/doc.md", "/real/dir/doc.md"
	const submitted = "See [Spec](spec.txt)\n"
	submittedHash := filerevision.Hash([]byte(submitted))

	reader.EXPECT().IsDenied(linkPath).Return(false).Times(2)
	reader.EXPECT().IsDenied("/real/dir/spec.txt").Return(false)
	token := svc.IssueGrant(sessionOrigin("s1"), linkPath)

	// Note: reader.Open is intentionally NOT expected; any post-rename reread fails the mock immediately.
	hostWriter.EXPECT().
		WriteHostFile(ctx, linkPath, []byte(submitted), "old-hash", gomock.Any()).
		DoAndReturn(func(
			_ any,
			_ string,
			_ []byte,
			_ string,
			policy WriteTargetPolicy,
		) (WriteOutcome, error) {
			require.True(t, policy.AllowTarget(resolvedPath))
			require.False(t, policy.AllowTarget("/real/dir/image.png"))
			require.False(t, policy.AllowTarget("/real/dir/icon.svg"))
			return WriteOutcome{
				ContentHash:  submittedHash,
				Size:         int64(len(submitted)),
				ResolvedPath: resolvedPath,
			}, nil
		})

	// Act by saving the Markdown content.
	view, err := svc.SaveFile(ctx, web.SaveFileCommand{
		Token:        token,
		Content:      submitted,
		ExpectedHash: "old-hash",
	})

	// Assert the returned inspection reflects the exact submitted bytes, outcome hash, and resolved Markdown link.
	require.NoError(t, err)
	require.Equal(t, token, view.Token)
	require.Equal(t, linkPath, view.Path)
	require.Equal(t, mo.Some(submitted), view.Text)
	require.Equal(t, mo.Some(submittedHash), view.ContentHash)
	require.Equal(t, int64(len(submitted)), view.Size)
	require.Equal(t, web.PreviewMarkdown, view.PreviewKind)
	require.Len(t, view.FileLinks, 1)
	require.Equal(t, "spec.txt", view.FileLinks[0].RawTarget)
}
