//go:build !integration

package webfile

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	web "github.com/n-r-w/subfleet/internal/controller/web"
)

func sessionOrigin(id string) web.FileOrigin {
	return web.FileOrigin{
		Kind: web.FileOriginSession,
		ID:   id,
	}
}

// TestAvailableFiles checks each authorized path once even across distinct session grants.
func TestAvailableFiles(t *testing.T) {
	t.Parallel()
	// Arrange two sessions referencing the same existing and missing targets.
	reader := NewMockHostFileReader(gomock.NewController(t))
	reader.EXPECT().IsDenied(gomock.Any()).Return(false).Times(4)
	reader.EXPECT().IsRegular("/file").Return(true)
	reader.EXPECT().IsRegular("/missing").Return(false)
	svc := New(reader, time.Now, "")
	first := svc.IssueGrant(sessionOrigin("first"), "/file")
	second := svc.IssueGrant(sessionOrigin("second"), "/file")
	missing := svc.IssueGrant(sessionOrigin("first"), "/missing")
	absent := svc.IssueGrant(sessionOrigin("second"), "/missing")

	// Act with both valid and unknown grants.
	got := svc.AvailableFiles(t.Context(), []string{first, missing, "unknown", second, absent})

	// Assert each usable grant survives without probing unknown paths.
	require.NotEqual(t, first, second)
	require.ElementsMatch(t, []string{first, second}, got)
}

// TestGrantLifetime checks deduplication, MRU eviction, origin isolation and expiration without sleeps.
func TestGrantLifetime(t *testing.T) {
	t.Parallel()
	// Arrange two slots and a manually advanced clock.
	reader := NewMockHostFileReader(gomock.NewController(t))
	reader.EXPECT().IsDenied("/deny").Return(true)
	reader.EXPECT().IsDenied("/a").Return(false).AnyTimes()
	reader.EXPECT().IsDenied("/b").Return(false)
	now := time.Unix(1, 0)
	svc := New(reader, func() time.Time { return now }, "")
	svc.grants.maxGrants = 2
	// Act by issuing grants for a task and session with the same ID.
	a := svc.IssueGrant(sessionOrigin("s"), "/a")
	other := svc.IssueGrant(web.FileOrigin{
		Kind: web.FileOriginTask,
		ID:   "s",
	}, "/a")
	// Assert token format, isolated origins and skipped denials.
	raw, err := base64.RawURLEncoding.DecodeString(a)
	require.NoError(t, err)
	require.Len(t, raw, 16)
	require.NotEqual(t, a, other)
	require.Empty(t, svc.IssueGrant(sessionOrigin("s"), ""))
	require.Empty(t, svc.IssueGrant(sessionOrigin("s"), "/deny"))
	// Act by refreshing one key, then overflowing the store.
	now = now.Add(12 * time.Hour)
	again := svc.IssueGrant(sessionOrigin("s"), "/a")
	b := svc.IssueGrant(sessionOrigin("s"), "/b")
	// Assert the task grant was evicted and never reaches the host.
	require.Equal(t, a, again)
	for _, tok := range []string{other, "", a + "x", "/a"} {
		_, openErr := svc.OpenFile(t.Context(), tok)
		require.ErrorIs(t, openErr, web.ErrFileGrantInvalid)
	}
	// Act at the original deadline, then at the refreshed deadline.
	now = now.Add(12 * time.Hour)
	reader.EXPECT().Open(gomock.Any(), "/a").Return(HostFile{}, ErrNotFound)
	_, err = svc.InspectFile(t.Context(), a)
	// Assert the refreshed link was still valid at the original deadline.
	require.ErrorIs(t, err, web.ErrFileNotFound)
	// Act on an expired key before looking up its token.
	now = now.Add(12 * time.Hour)
	rotated := svc.IssueGrant(sessionOrigin("s"), "/a")
	// Assert neither the rotated nor lazily expired token can return.
	require.NotEqual(t, a, rotated)
	for _, tok := range []string{a, b} {
		_, err = svc.InspectFile(t.Context(), tok)
		require.ErrorIs(t, err, web.ErrFileGrantInvalid)
	}
}

// TestHostFailures checks path/session disclosure and preservation of original causes.
func TestHostFailures(t *testing.T) {
	t.Parallel()
	// Arrange one initially permitted grant.
	reader := NewMockHostFileReader(gomock.NewController(t))
	reader.EXPECT().IsDenied("/p").Return(false)
	svc := New(reader, time.Now, "")
	token := svc.IssueGrant(sessionOrigin("s"), "/p")
	fault := errors.New("host error")
	for cause, want := range map[error]error{
		ErrDenied: web.ErrFileGrantInvalid, ErrNotFound: web.ErrFileNotFound, ErrPermission: web.ErrFilePermissionDenied,
		ErrNonRegular: web.ErrFileNonRegular, fault: fault,
	} {
		reader.EXPECT().Open(gomock.Any(), "/p").Return(HostFile{}, cause).Times(2)
		// Act through both file operations.
		_, inspectErr := svc.InspectFile(t.Context(), token)
		_, openErr := svc.OpenFile(t.Context(), token)
		// Assert late denials cannot expose grant context.
		for _, err := range []error{inspectErr, openErr} {
			require.ErrorIs(t, err, want)
			granted, ok := errors.AsType[*web.FileGrantError](err)
			if errors.Is(cause, ErrDenied) {
				require.False(t, ok)
				continue
			}
			require.True(t, ok)
			require.Equal(t, "/p", granted.Path)
			require.Equal(t, sessionOrigin("s"), granted.Origin)
			require.ErrorIs(t, err, cause)
		}
	}
}

// TestMarkdownGrants resolves direct links beside the real document, not its symlink.
func TestMarkdownGrants(t *testing.T) {
	t.Parallel()
	// Arrange a document with repeated, remote, protected and image references.
	reader := NewMockHostFileReader(gomock.NewController(t))
	svc := New(reader, time.Now, "/injected")
	reader.EXPECT().IsDenied("/alias.md").Return(false)
	token := svc.IssueGrant(sessionOrigin("s"), "/alias.md")
	source := "[up](../README.md#section) `src.go:2-4` bare.txt bare.txt ![pic](assets/a.png) " +
		"![blob](blob:foo.png) <img src='blob:bad.png'> <img src='assets/b.svg'> " +
		"![remote](https://example.com/x.png) [private](private.txt) [home](~/notes.md)\n\n" +
		`<div><img alt="foo" src="assets/c.webp" width="900" /><img src="data:image/png;base64,abc"><img src="not.txt"></div>`
	reader.EXPECT().Open(gomock.Any(), "/alias.md").Return(HostFile{
		Path:    "/real/docs/doc.md",
		Size:    int64(len(source)),
		Content: seekable(source),
	}, nil)
	reader.EXPECT().IsDenied("/real/docs/private.txt").Return(true)
	paths := []string{
		"/real/README.md", "/real/docs/src.go", "/real/docs/bare.txt",
		"/real/docs/assets/a.png", "/real/docs/assets/b.svg", "/injected/notes.md", "/real/docs/assets/c.webp",
	}
	for _, path := range paths {
		reader.EXPECT().IsDenied(path).Return(false).Times(2)
	}
	// Act by inspecting the symlink without opening any of its targets.
	view, err := svc.InspectFile(t.Context(), token)
	// Assert each distinct target reuses its session grant and preserves its spelling.
	require.NoError(t, err)
	require.Len(t, view.FileLinks, len(paths))
	targets := []string{
		"../README.md#section",
		"src.go:2-4",
		"bare.txt",
		"assets/a.png",
		"assets/b.svg",
		"~/notes.md",
		"assets/c.webp",
	}
	for i, raw := range targets {
		require.Equal(t, raw, view.FileLinks[i].RawTarget)
		require.Equal(t, svc.IssueGrant(sessionOrigin("s"), paths[i]), view.FileLinks[i].Token)
	}
	require.Equal(t, mo.Some(2), view.FileLinks[1].LineStart)
	require.Equal(t, mo.Some(4), view.FileLinks[1].LineEnd)
}

// TestMarkdownGrantLimit bounds issuance, not just the number returned.
func TestMarkdownGrantLimit(t *testing.T) {
	t.Parallel()
	// Arrange more distinct references than one preview can grant.
	reader := NewMockHostFileReader(gomock.NewController(t))
	svc := New(reader, time.Now, "")
	reader.EXPECT().IsDenied("/doc.md").Return(false)
	token := svc.IssueGrant(sessionOrigin("s"), "/doc.md")
	var source strings.Builder
	for i := range 510 {
		source.WriteString(strconv.Itoa(i) + ".go ")
	}
	reader.EXPECT().Open(gomock.Any(), "/doc.md").Return(HostFile{
		Path:    "/doc.md",
		Size:    int64(source.Len()),
		Content: seekable(source.String()),
	}, nil)
	reader.EXPECT().IsDenied(gomock.Any()).Return(false).Times(500)
	// Act on the complete Markdown preview.
	view, err := svc.InspectFile(t.Context(), token)
	// Assert processing stops after the first 500 links.
	require.NoError(t, err)
	require.Len(t, view.FileLinks, 500)
	require.Equal(t, "499.go", view.FileLinks[499].RawTarget)
}

func seekable(data string) io.ReadSeekCloser {
	return struct {
		io.ReadSeeker
		io.Closer
	}{
		ReadSeeker: strings.NewReader(data),
		Closer:     http.NoBody,
	}
}

// TestPreviewAndDownload checks classification, referenced names and unconsumed streams.
func TestPreviewAndDownload(t *testing.T) {
	t.Parallel()
	// Arrange known formats, both symlink naming cases and binary data after the sniff boundary.
	reader := NewMockHostFileReader(gomock.NewController(t))
	svc := New(reader, time.Now, "")
	const limit = 2 * 1024 * 1024
	sample := strings.Repeat("x", 8191)
	for _, tc := range []struct {
		path, target, data string
		kind               web.FilePreviewKind
		inline             web.FileInlineKind
		language           string
	}{
		{"/a.md", "/hash", "", web.PreviewMarkdown, web.FileInlineNone, ""},
		{"/a.markdown", "", "a", web.PreviewMarkdown, web.FileInlineNone, ""},
		{"/a.go", "/hash", "", web.PreviewText, web.FileInlineNone, "go"},
		{"/a", "/code.go", "go", web.PreviewText, web.FileInlineNone, "go"},
		{"/Dockerfile", "", "FROM base", web.PreviewText, web.FileInlineNone, "dockerfile"},
		{"/Makefile", "/other.pdf", "", web.PreviewText, web.FileInlineNone, "makefile"},
		{"/go.mod", "", "", web.PreviewText, web.FileInlineNone, "go"},
		{"/go.sum", "", "", web.PreviewText, web.FileInlineNone, "go"},
		{"/Taskfile.yml", "", "", web.PreviewText, web.FileInlineNone, "yaml"},
		{"/a.html", "", "<script>", web.PreviewText, web.FileInlineNone, "xml"},
		{"/a.png", "", "x", web.PreviewImage, web.FileInlineRasterImage, ""},
		{"/a.gif", "/hash", "x", web.PreviewImage, web.FileInlineRasterImage, ""},
		{"/a.webp", "/hash", "x", web.PreviewImage, web.FileInlineRasterImage, ""},
		{"/a.avif", "/hash", "x", web.PreviewImage, web.FileInlineRasterImage, ""},
		{"/a.JPG", "", "x", web.PreviewImage, web.FileInlineRasterImage, ""},
		{"/a.svg", "", "x", web.PreviewImage, web.FileInlineSVG, ""},
		{"/a.pdf", "", "x", web.PreviewPDF, web.FileInlinePDF, ""},
		{"/a.docx", "", "x", web.PreviewBinary, web.FileInlineNone, ""},
		{"/a.log", "", "a\x00", web.PreviewBinary, web.FileInlineNone, ""},
		{"/a.markdown", "", "a\xff", web.PreviewBinary, web.FileInlineNone, ""},
		{"/a.strange", "", "\x00", web.PreviewBinary, web.FileInlineNone, ""},
		{"/a.strange", "", "", web.PreviewText, web.FileInlineNone, ""},
		{"/a.strange", "", sample + "世", web.PreviewText, web.FileInlineNone, ""},
		{"/a.strange", "", sample + "a\x00", web.PreviewBinary, web.FileInlineNone, ""},
		{"/a.strange", "", sample + "a\xff", web.PreviewBinary, web.FileInlineNone, ""},
		{"/a.strange", "", sample + "\xe2", web.PreviewBinary, web.FileInlineNone, ""},
		{"/a.txt", "", strings.Repeat("x", limit), web.PreviewText, web.FileInlineNone, ""},
		{"/a.log", "", strings.Repeat("x", limit+1), web.PreviewOversized, web.FileInlineNone, ""},
		{"/a.unknown", "", strings.Repeat("x", limit+1), web.PreviewOversized, web.FileInlineNone, ""},
	} {
		reader.EXPECT().IsDenied(tc.path).Return(false)
		token := svc.IssueGrant(sessionOrigin("s"), tc.path)
		for range 2 {
			reader.EXPECT().Open(gomock.Any(), tc.path).Return(HostFile{
				Path:    tc.target,
				Size:    int64(len(tc.data)),
				Content: seekable(tc.data),
			}, nil)
		}
		// Act by inspecting the grant.
		view, err := svc.InspectFile(t.Context(), token)
		// Assert only valid, bounded text previews expose the text field.
		require.NoError(t, err)
		require.Equal(t, tc.path, view.Path)
		require.Equal(t, tc.kind, view.PreviewKind, tc.path)
		require.Equal(t, tc.language, view.Language.OrEmpty())
		require.NotEmpty(t, view.MediaType)
		if tc.kind == web.PreviewMarkdown {
			require.Equal(t, "text/markdown; charset=utf-8", view.MediaType)
		}
		if tc.inline != web.FileInlineNone {
			require.Equal(t, map[string]string{
				"/a.JPG": "image/jpeg", "/a.gif": "image/gif", "/a.png": "image/png",
				"/a.avif": "image/avif", "/a.webp": "image/webp", "/a.svg": "image/svg+xml", "/a.pdf": "application/pdf",
			}[tc.path], view.MediaType)
		}
		if tc.kind == web.PreviewText || tc.kind == web.PreviewMarkdown {
			require.Equal(t, mo.Some(tc.data), view.Text)
		} else {
			require.True(t, view.Text.IsNone())
		}
		if tc.kind == web.PreviewOversized {
			require.Equal(t, mo.Some(int64(limit)), view.PreviewLimitBytes)
		}
		// Act by opening for streaming independently.
		opened, err := svc.OpenFile(t.Context(), token)
		// Assert the file remains at offset zero with its original name.
		require.NoError(t, err)
		require.Equal(t, tc.path[1:], opened.Name)
		require.Equal(t, tc.inline, opened.InlineKind)
		data, readErr := io.ReadAll(opened.Content)
		require.NoError(t, readErr)
		require.NoError(t, opened.Content.Close())
		require.Equal(t, tc.data, string(data))
	}
}

// TestGrowingPreview enforces the cap even if the file grows after stat.
func TestGrowingPreview(t *testing.T) {
	t.Parallel()
	// Arrange a stream larger than its reported size.
	reader := NewMockHostFileReader(gomock.NewController(t))
	reader.EXPECT().IsDenied("/report.md").Return(false)
	svc := New(reader, time.Now, "")
	token := svc.IssueGrant(sessionOrigin("s"), "/report.md")
	reader.EXPECT().Open(gomock.Any(), "/report.md").Return(HostFile{
		Path:    "/report.md",
		Size:    1,
		Content: seekable(strings.Repeat("x", 2*1024*1024+1)),
	}, nil)
	// Act with stale metadata.
	view, err := svc.InspectFile(t.Context(), token)
	// Assert no unbounded text is returned.
	require.NoError(t, err)
	require.Equal(t, web.PreviewOversized, view.PreviewKind)
	require.True(t, view.Text.IsNone())
}

// TestMarkdownQueryStringTargets strips URL query strings while keeping lookup keys and fragments.
func TestMarkdownQueryStringTargets(t *testing.T) {
	t.Parallel()
	// Arrange a Markdown file with query-bearing Markdown image, HTML image, and link with line fragment.
	reader := NewMockHostFileReader(gomock.NewController(t))
	for _, p := range []string{"/docs/index.md", "/docs/assets/a.png", "/docs/assets/b.png", "/docs/next.md"} {
		reader.EXPECT().IsDenied(p).Return(false).AnyTimes()
	}
	svc := New(reader, time.Now, "")
	token := svc.IssueGrant(sessionOrigin("s"), "/docs/index.md")
	md := "![a](assets/a.png?raw=true)\n<img src=\"assets/b.png?raw=true\" />\n[next](next.md?plain=1#L5) " +
		"[unavailable](~/skip.md)\n"
	reader.EXPECT().Open(gomock.Any(), "/docs/index.md").Return(HostFile{
		Path:    "/docs/index.md",
		Size:    int64(len(md)),
		Content: seekable(md),
	}, nil)
	// Act by inspecting the Markdown document.
	view, err := svc.InspectFile(t.Context(), token)
	// Assert each target resolves to its query-free path while preserving raw_target and line start.
	require.NoError(t, err)
	require.Len(t, view.FileLinks, 3)
	require.Equal(t, "assets/a.png?raw=true", view.FileLinks[0].RawTarget)
	require.Equal(t, "assets/b.png?raw=true", view.FileLinks[1].RawTarget)
	require.Equal(t, "next.md?plain=1#L5", view.FileLinks[2].RawTarget)
	require.Equal(t, mo.Some(5), view.FileLinks[2].LineStart)
	for i, wantPath := range []string{"/docs/assets/a.png", "/docs/assets/b.png", "/docs/next.md"} {
		grant, ok := svc.grants.lookup(view.FileLinks[i].Token)
		require.True(t, ok)
		require.Equal(t, wantPath, grant.path)
	}
}
