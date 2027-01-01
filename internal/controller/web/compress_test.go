//go:build !integration

package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// TestAPIGzipCompression verifies large JSON API responses negotiate gzip and zstd while small JSON,
// binary images, and identity-only requests remain uncompressed.
func TestAPIGzipCompression(t *testing.T) {
	t.Parallel()
	// Arrange a controller serving a large JSON response, a small JSON response, and a PNG image.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	files := NewMockFileUsecase(ctrl)
	workbench := NewMockWorkbenchUsecase(ctrl)
	svc := New(
		monitor, files, NewMockReloadUsecase(ctrl), workbench,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil,
		nil, nil,
	)

	largeTokens := make([]string, 80)
	for i := range largeTokens {
		largeTokens[i] = strings.Repeat("tok", 8)
	}
	files.EXPECT().AvailableFiles(gomock.Any(), []string{"large"}).Return(FileAvailability{
		Available: largeTokens,
		Expired:   []string{},
	}).Times(3)
	files.EXPECT().AvailableFiles(gomock.Any(), []string{"small"}).Return(FileAvailability{
		Available: []string{"ok"},
		Expired:   []string{},
	})
	pngBytes := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("A"), 2048)...)
	workbench.EXPECT().MessageImage(gomock.Any(), "orch-1", "img-1").Return(chat.ImageBlob{
		Data:      pngBytes,
		MediaType: "image/png",
	}, nil)

	// Act on the large JSON payload with Accept-Encoding: br, gzip.
	reqGzip := httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/api/v1/web/file-availability?token=large", http.NoBody,
	)
	reqGzip.Header.Set("Accept-Encoding", "br, gzip")
	recGzip := httptest.NewRecorder()
	svc.ServeHTTP(recGzip, reqGzip)

	// Assert the large JSON response is gzip-encoded and decompresses cleanly.
	require.Equal(t, http.StatusOK, recGzip.Code)
	require.Equal(t, "gzip", recGzip.Header().Get("Content-Encoding"))
	require.Contains(t, recGzip.Header().Values("Vary"), "Accept-Encoding")
	gz, err := gzip.NewReader(bytes.NewReader(recGzip.Body.Bytes()))
	require.NoError(t, err)
	decoded, err := io.ReadAll(gz)
	require.NoError(t, err)
	require.NoError(t, gz.Close())

	// Act on the large JSON payload with Accept-Encoding: gzip, zstd.
	reqZstd := httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/api/v1/web/file-availability?token=large", http.NoBody,
	)
	reqZstd.Header.Set("Accept-Encoding", "gzip, zstd")
	recZstd := httptest.NewRecorder()
	svc.ServeHTTP(recZstd, reqZstd)

	// Assert zstd is negotiated and decodes identically to gzip.
	require.Equal(t, http.StatusOK, recZstd.Code)
	require.Equal(t, "zstd", recZstd.Header().Get("Content-Encoding"))
	require.Contains(t, recZstd.Header().Values("Vary"), "Accept-Encoding")
	zr, err := zstd.NewReader(bytes.NewReader(recZstd.Body.Bytes()))
	require.NoError(t, err)
	zstdDecoded, err := io.ReadAll(zr)
	require.NoError(t, err)
	zr.Close()
	require.Equal(t, decoded, zstdDecoded)

	// Act on the same large JSON payload requesting identity only.
	reqIdentity := httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/api/v1/web/file-availability?token=large", http.NoBody,
	)
	reqIdentity.Header.Set("Accept-Encoding", "identity")
	recIdentity := httptest.NewRecorder()
	svc.ServeHTTP(recIdentity, reqIdentity)

	// Assert identity matches the decompressed payload byte for byte.
	require.Equal(t, http.StatusOK, recIdentity.Code)
	require.Empty(t, recIdentity.Header().Get("Content-Encoding"))
	require.Equal(t, recIdentity.Body.Bytes(), decoded)

	// Act on a small JSON payload below the compression threshold.
	reqSmall := httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/api/v1/web/file-availability?token=small", http.NoBody,
	)
	reqSmall.Header.Set("Accept-Encoding", "gzip")
	recSmall := httptest.NewRecorder()
	svc.ServeHTTP(recSmall, reqSmall)

	// Assert small JSON stays uncompressed while preserving Vary.
	require.Equal(t, http.StatusOK, recSmall.Code)
	require.Empty(t, recSmall.Header().Get("Content-Encoding"))
	require.Contains(t, recSmall.Header().Values("Vary"), "Accept-Encoding")

	// Act on a large binary image response through the same OpenAPI router.
	reqImg := httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/api/v1/web/tasks/orch-1/images/img-1", http.NoBody,
	)
	reqImg.Header.Set("Accept-Encoding", "gzip")
	recImg := httptest.NewRecorder()
	svc.ServeHTTP(recImg, reqImg)

	// Assert binary images are never compressed.
	require.Equal(t, http.StatusOK, recImg.Code)
	require.Empty(t, recImg.Header().Get("Content-Encoding"))
	require.Equal(t, pngBytes, recImg.Body.Bytes())
}
