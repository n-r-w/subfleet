//go:build !integration

package web

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"
)

// TestStaticRepresentationMetadata checks range, conditional and encoded responses through the HTTP handler.
func TestStaticRepresentationMetadata(t *testing.T) {
	t.Parallel()
	const (
		app         = "/assets/app.js"
		immutable   = "public, max-age=31536000, immutable"
		accept      = "Accept-Encoding"
		encoding    = "Content-Encoding"
		length      = "Content-Length"
		cache       = "Cache-Control"
		rangeHeader = "Range"
		gzipCoding  = "gzip"
		brCoding    = "br"
	)
	// Arrange real compressed bytes, shared by a named asset and all SPA entry paths.
	identity := strings.Repeat("console.log(42);", 20)
	var gz bytes.Buffer
	zipper := gzip.NewWriter(&gz)
	_, err := io.WriteString(zipper, identity)
	require.NoError(t, err)
	require.NoError(t, zipper.Close())
	// The Brotli fixture encodes the same text; Go's standard library has no Brotli decoder.
	br, err := hex.DecodeString("1b3f01f8c529675a12b42c84e4dbab90dd6a005ebcd5ba1f6216")
	require.NoError(t, err)
	assets := fstest.MapFS{}
	for name, data := range map[string][]byte{
		"index.html": []byte(identity), "index.html.gz": gz.Bytes(),
		app[1:]: []byte(identity), app[1:] + ".gz": gz.Bytes(), app[1:] + ".br": br,
		"signature": []byte("%PDF-1.6"), "signature.gz": gz.Bytes(),
		"assets/orphan.js.gz": gz.Bytes(),
	} {
		assets[name] = &fstest.MapFile{
			Data:    data,
			Mode:    0o644,
			ModTime: time.Time{},
			Sys:     nil,
		}
	}
	svc := newWithAssets(
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		assets,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil, nil,
	)
	fetch := func(method, target, coding string, more http.Header) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, target, http.NoBody)
		req.Header.Set(accept, coding)
		maps.Copy(req.Header, more)
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		return rec
	}

	// Act by fetching JavaScript via each wire encoding, including HEAD with Range.
	for _, tc := range []struct {
		method, coding, byteRange string
		data                      []byte
	}{
		{http.MethodGet, gzipCoding, "", gz.Bytes()},
		{http.MethodGet, brCoding, "", br},
		{http.MethodHead, gzipCoding, "", gz.Bytes()},
		{http.MethodHead, gzipCoding, "bytes=0-9", gz.Bytes()},
	} {
		rec := fetch(tc.method, app, tc.coding, http.Header{rangeHeader: {tc.byteRange}})
		// Assert successful full responses expose logical MIME and exact encoded size.
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Header().Get("Content-Type"), "javascript")
		require.Equal(t, tc.coding, rec.Header().Get(encoding))
		require.Equal(t, strconv.Itoa(len(tc.data)), rec.Header().Get(length))
		require.Equal(t, immutable, rec.Header().Get(cache))
		if tc.method == http.MethodHead {
			require.Empty(t, rec.Body)
			continue
		}
		require.Equal(t, tc.data, rec.Body.Bytes())
		if tc.coding == gzipCoding {
			decoded, err := gzip.NewReader(rec.Body)
			require.NoError(t, err)
			data, err := io.ReadAll(decoded)
			require.NoError(t, err)
			require.NoError(t, decoded.Close())
			require.Equal(t, identity, string(data))
		}
	}

	// Act by requesting a range on a compressible asset.
	partial := fetch(http.MethodGet, app, "gzip, br", http.Header{rangeHeader: {"bytes=0-9"}})
	full := fetch(http.MethodGet, app, "br, identity;q=0", http.Header{rangeHeader: {"bytes=0-9"}})
	// Assert only identity permits partial responses; both variants cache as assets.
	require.Equal(t, http.StatusPartialContent, partial.Code)
	require.Equal(t, identity[:10], partial.Body.String())
	require.Empty(t, partial.Header().Get(encoding))
	require.Equal(t, immutable, partial.Header().Get(cache))
	require.Equal(t, http.StatusOK, full.Code)
	require.Equal(t, brCoding, full.Header().Get(encoding))
	require.Equal(t, br, full.Body.Bytes())

	// Act with not-modified, failed precondition and unsatisfiable range requests.
	for _, tc := range []struct {
		header  http.Header
		status  int
		caching string
	}{
		{http.Header{"If-None-Match": {"*"}}, http.StatusNotModified, immutable},
		{http.Header{"If-Match": {`"other"`}}, http.StatusPreconditionFailed, ""},
		{http.Header{rangeHeader: {"bytes=32000-"}}, http.StatusRequestedRangeNotSatisfiable, ""},
	} {
		rec := fetch(http.MethodGet, app, gzipCoding, tc.header)
		// Assert none leaks representation metadata; only 304 retains the asset cache policy.
		require.Equal(t, tc.status, rec.Code)
		require.Equal(t, accept, rec.Header().Get("Vary"))
		require.Empty(t, rec.Header().Get(encoding))
		require.Empty(t, rec.Header().Get(length))
		require.Equal(t, tc.caching, rec.Header().Get(cache))
		if tc.status == http.StatusNotModified {
			require.Empty(t, rec.Body)
		}
	}

	// Act by negotiating each SPA entry path, an extensionless file and a missing identity asset.
	for _, target := range []string{"/", "/index.html", "/files/grant"} {
		rec := fetch(http.MethodGet, target, gzipCoding, nil)
		// Assert all SPA entry routes select the same HTML representation with revalidation.
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Header().Get("Content-Type"), "text/html")
		require.Equal(t, gzipCoding, rec.Header().Get(encoding))
		require.Equal(t, "no-cache", rec.Header().Get(cache))
	}
	sniffed := fetch(http.MethodGet, "/signature", gzipCoding, nil)
	orphan := fetch(http.MethodGet, "/assets/orphan.js", gzipCoding, nil)
	// Assert sniffing uses identity bytes and orphan sidecars cannot masquerade as assets.
	require.Equal(t, "application/pdf", sniffed.Header().Get("Content-Type"))
	require.Equal(t, http.StatusNotFound, orphan.Code)
}
