//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const fileURL = "/api/v1/web/files/"

func fileHandler(t *testing.T) (*Service, *MockFileUsecase) {
	t.Helper()
	ctrl := gomock.NewController(t)
	files := NewMockFileUsecase(ctrl)
	return New(
		NewMockMonitorUsecase(ctrl),
		files,
		NewMockReloadUsecase(ctrl),
		nil,
		nil,
		nil,
		nil,
		nil,
		nil, nil, nil, nil, nil, nil, nil, nil,
		nil,
		nil, nil,
	), files
}

func fileRequest(t *testing.T, svc *Service, method, target, byteRange string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, fileURL+target, http.NoBody)
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	return rec
}

// TestFileInspection preserves a present but empty text preview in the strict response.
func TestFileInspection(t *testing.T) {
	t.Parallel()
	// Arrange an empty source file.
	svc, files := fileHandler(t)
	files.EXPECT().InspectFile(gomock.Any(), "tok").Return(FileInspectView{
		HomePath: mo.None[string](),
		HostUser: mo.None[string](),
		ReadOnly: true,
		Token:    "tok",
		Origin: FileOrigin{
			Kind: FileOriginSession,
			ID:   "s",
		},
		Name:              "a.go",
		Path:              "/a.go",
		Size:              0,
		MediaType:         "text/plain",
		PreviewKind:       PreviewText,
		Language:          mo.Some("go"),
		Text:              mo.Some(""),
		ContentHash:       mo.Some("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"),
		FileLinks:         nil,
		PreviewLimitBytes: mo.None[int64](),
	}, nil)
	// Act through the generated route.
	rec := fileRequest(t, svc, "GET", "tok", "")
	// Assert optional fields follow the schema.
	require.Equal(t, 200, rec.Code)
	require.JSONEq(
		t,
		`{"token":"tok","read_only":true,"origin":{"kind":"session","id":"s"},"name":"a.go","path":"/a.go","size":0,
 "media_type":"text/plain","preview_kind":"text","language":"go","text":"",
 "content_hash":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}`,
		rec.Body.String(),
	)

	// Arrange a Markdown preview with a line reference.
	files.EXPECT().InspectFile(gomock.Any(), "doc").Return(FileInspectView{
		ReadOnly: false,
		HomePath: mo.None[string](),
		HostUser: mo.Some("daemon-user"),
		Token:    "doc",
		Origin: FileOrigin{
			Kind: FileOriginTask,
			ID:   "s",
		},
		Name:              "a.md",
		Path:              "/a.md",
		Size:              6,
		MediaType:         "text/markdown",
		PreviewKind:       PreviewMarkdown,
		Language:          mo.None[string](),
		Text:              mo.Some("a.go:2"),
		ContentHash:       mo.None[string](),
		PreviewLimitBytes: mo.None[int64](),
		FileLinks: []TranscriptFileLink{
			{RawTarget: "a.go:2", Token: "child", LineStart: mo.Some(2), LineEnd: mo.None[int]()},
		},
	}, nil)
	// Act through the same generated route.
	rec = fileRequest(t, svc, "GET", "doc", "")
	// Assert the response pairs the raw text with the granted target.
	require.Equal(t, 200, rec.Code)
	require.JSONEq(
		t,
		`{"host_user":"daemon-user","token":"doc","origin":{"kind":"task","id":"s"},"name":"a.md","path":"/a.md","size":6,
 "media_type":"text/markdown","preview_kind":"markdown","text":"a.go:2",
 "file_links":[{"raw_target":"a.go:2","token":"child","line_start":2}]}`,
		rec.Body.String(),
	)
}

// TestFileErrors verifies identical status and disclosure rules across all file endpoints.
func TestFileErrors(t *testing.T) {
	t.Parallel()
	// Arrange failures with and without a valid grant.
	svc, files := fileHandler(t)
	for _, tc := range []struct {
		cause  error
		code   string
		status int
	}{
		{ErrFileGrantInvalid, "grant_invalid", 404},
		{ErrFileNotFound, "file_not_found", 404},
		{ErrFilePermissionDenied, "permission_denied", 403},
		{ErrFileNonRegular, "non_regular_file", 422},
		{errors.New("disk fault"), "internal_error", 500},
	} {
		var err error = &FileGrantError{
			Path: "/test",
			Origin: FileOrigin{
				Kind: FileOriginTask,
				ID:   "s",
			},
			Err: tc.cause,
		}
		if errors.Is(tc.cause, ErrFileGrantInvalid) {
			err = tc.cause
		}
		for _, token := range []string{"unknown", "expired", "denied", "tampered", "%2Fetc%2Fhosts", "%2Fcontent"} {
			if !errors.Is(tc.cause, ErrFileGrantInvalid) && token != "unknown" {
				continue
			}
			raw := strings.ReplaceAll(token, "%2F", "/")
			files.EXPECT().InspectFile(gomock.Any(), raw).Return(FileInspectView{}, err).Times(2)
			files.EXPECT().OpenFile(gomock.Any(), raw).Return(OpenedFile{}, err).Times(2)
			files.EXPECT().OpenHTMLPreview(gomock.Any(), raw).Return(HTMLPreview{}, err).Times(2)
			for _, suffix := range []string{"", "/content", "/preview"} {
				// Act on GET and HEAD for each endpoint.
				rec := fileRequest(t, svc, "GET", token+suffix, "")
				head := fileRequest(t, svc, "HEAD", token+suffix, "")
				// Assert the host context is exclusive to valid grants and HEAD writes no body.
				require.Equal(t, tc.status, rec.Code)
				require.Equal(t, tc.status, head.Code)
				require.Empty(t, head.Body.String())
				require.Equal(t, cspValue, rec.Header().Get("Content-Security-Policy"))
				var body map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
				require.Equal(t, tc.code, body["code"])
				require.Contains(t, body["error"], tc.cause.Error())
				if errors.Is(tc.cause, ErrFileGrantInvalid) {
					require.NotContains(t, body, "path")
					require.NotContains(t, body, "origin")
				} else {
					require.Equal(t, "/test", body["path"])
					require.Equal(t, map[string]any{"kind": "task", "id": "s"}, body["origin"])
				}
			}
		}
	}
}

// TestFileDotSegments rejects dot tokens without redirecting the client outside the file API.
func TestFileDotSegments(t *testing.T) {
	t.Parallel()
	// Arrange literal dot segments that ServeMux normally redirects.
	svc, _ := fileHandler(t)
	for _, target := range []string{".", "..", "./content", "../content", "./preview", "../preview"} {
		// Act through the public controller.
		rec := fileRequest(t, svc, "GET", target, "")
		// Assert the same invalid-link response as a non-existent grant.
		require.Equal(t, 404, rec.Code)
		var body map[string]string
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, "grant_invalid", body["code"])
		require.NotContains(t, body, "path")
	}
}

// TestFileBadRequests rejects invalid tokens and download switches without host access.
func TestFileBadRequests(t *testing.T) {
	t.Parallel()
	// Arrange routes that should never reach the file use case.
	svc, _ := fileHandler(t)
	for _, target := range []string{
		"", "/content", "/preview", "tok/content?download=", "tok/content?download=True",
		"tok/content?download=1&download=1", "tok/content?download=%xx",
	} {
		// Act with a malformed request.
		rec := fileRequest(t, svc, "GET", target, "")
		// Assert a binding error rather than a redirect or file detail.
		require.Equal(t, 400, rec.Code, target)
		var body map[string]string
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.NotEmpty(t, body["error"])
		require.NotContains(t, body, "code")
	}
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

// TestFilePreview serves full sandboxed HTML on GET and headers only on HEAD, ignoring Range.
func TestFilePreview(t *testing.T) {
	t.Parallel()
	// Arrange an authorized HTML document with a non-ASCII filename and source.
	svc, files := fileHandler(t)
	const body = "<p>世界</p>"
	const name = "nä.html"
	for _, tc := range []struct {
		method, span, want string
	}{
		{http.MethodGet, "", body},
		{http.MethodGet, "bytes=1-3", body},
		{http.MethodGet, "bytes=99-100", body},
		{http.MethodHead, "bytes=1-3", ""},
	} {
		files.EXPECT().OpenHTMLPreview(gomock.Any(), "tok").Return(HTMLPreview{
			Name:    name,
			Content: []byte(body),
		}, nil)
		// Act through the public controller with optional range requests.
		rec := fileRequest(t, svc, tc.method, "tok/preview", tc.span)
		// Assert successful responses override only the CSP and omit range semantics.
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, tc.want, rec.Body.String())
		require.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
		require.Equal(t, "13", rec.Header().Get("Content-Length"))
		require.Equal(t, "sandbox allow-scripts; frame-ancestors 'self'", rec.Header().Get("Content-Security-Policy"))
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		require.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
		require.Empty(t, rec.Header().Get("Content-Range"))
		require.Empty(t, rec.Header().Get("Accept-Ranges"))
		disposition, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
		require.NoError(t, err)
		require.Equal(t, "inline", disposition)
		require.Equal(t, name, params["filename"])
	}
}

// TestFilePreviewRejections keeps content validation errors in the ordinary JSON/CSP boundary.
func TestFilePreviewRejections(t *testing.T) {
	t.Parallel()
	// Arrange both kinds of preview rejection for a valid grant.
	svc, files := fileHandler(t)
	for cause, status := range map[error]int{
		ErrFilePreviewTooLarge:    http.StatusRequestEntityTooLarge,
		ErrFilePreviewUnsupported: http.StatusUnsupportedMediaType,
	} {
		files.EXPECT().OpenHTMLPreview(gomock.Any(), "tok").Return(HTMLPreview{}, cause).Times(2)
		// Act through the GET and HEAD routes.
		rec := fileRequest(t, svc, http.MethodGet, "tok/preview", "")
		head := fileRequest(t, svc, http.MethodHead, "tok/preview", "")
		// Assert validation errors use ErrorDetail and never get the HTML policy.
		require.Equal(t, status, rec.Code)
		require.Equal(t, status, head.Code)
		require.Empty(t, head.Body.String())
		require.Equal(t, cspValue, rec.Header().Get("Content-Security-Policy"))
		require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		var body map[string]string
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.NotEmpty(t, body["error"])
		require.NotContains(t, body, "code")
	}
}

// TestFileContent checks active-content isolation, download overrides, HEAD and byte ranges.
func TestFileContent(t *testing.T) {
	t.Parallel()
	// Arrange the approved inline categories and an active HTML document.
	const svg = "default-src 'none'; img-src 'none'; style-src 'unsafe-inline'; sandbox"
	const pdf = "default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; " +
		"object-src 'self'; frame-ancestors 'none'"
	const sandbox = "default-src 'none'; sandbox"
	svc, files := fileHandler(t)
	for _, tc := range []struct {
		kind                           FileInlineKind
		media, query, disposition, csp string
	}{
		{FileInlineRasterImage, "image/png", "", "inline", sandbox},
		{FileInlineSVG, "image/svg+xml", "?download=0", "inline", svg},
		{FileInlinePDF, "application/pdf", "?download=false", "inline", pdf},
		{FileInlineNone, "text/html; charset=utf-8", "?download=false", "attachment", sandbox},
		{FileInlinePDF, "application/pdf", "?download=1", "attachment", sandbox},
		{FileInlineSVG, "image/svg+xml", "?download=true", "attachment", sandbox},
	} {
		for _, request := range []struct {
			method, span, want string
			status             int
		}{
			{"GET", "", "abcdef", 200}, {"HEAD", "", "", 200}, {"GET", "bytes=1-3", "bcd", 206}, {"GET", "bytes=20-30", "", 416},
		} {
			files.EXPECT().OpenFile(gomock.Any(), "tok").Return(OpenedFile{
				Name:       "nä/me\r\n\\.pdf",
				Path:       "/test",
				Size:       6,
				MediaType:  tc.media,
				InlineKind: tc.kind,
				Content:    seekable("abcdef"),
			}, nil)
			// Act through the streaming route.
			rec := fileRequest(t, svc, request.method, "tok/content"+tc.query, request.span)
			// Assert even range failures are not cacheable.
			require.Equal(t, request.status, rec.Code)
			require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			if request.status == 416 {
				continue
			}
			require.Equal(t, request.want, rec.Body.String())
			require.Equal(t, tc.csp, rec.Header().Get("Content-Security-Policy"))
			require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			require.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
			media := tc.media
			if tc.disposition == "attachment" {
				media = "application/octet-stream"
			}
			require.Equal(t, media, rec.Header().Get("Content-Type"))
			typ, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
			require.NoError(t, err)
			require.Equal(t, tc.disposition, typ)
			require.Contains(t, params["filename"], "nä")
			require.False(t, strings.ContainsAny(params["filename"], "/\\\r\n"))
		}
	}
}
