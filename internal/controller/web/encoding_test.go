//go:build !integration

package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"
)

// TestStaticEncodingNegotiation ranks available representations from all Accept-Encoding field lines.
func TestStaticEncodingNegotiation(t *testing.T) {
	t.Parallel()
	const (
		header     = "Accept-Encoding"
		encoding   = "Content-Encoding"
		vary       = "Vary"
		target     = "/assets/app.js"
		gzipCoding = "gzip"
		brCoding   = "br"
	)
	// Arrange one complete representation set and an identity-only entry page.
	assets := fstest.MapFS{}
	for _, name := range []string{"index.html", "assets/app.js", "assets/app.js.gz", "assets/app.js.br"} {
		assets[name] = &fstest.MapFile{
			Data:    []byte(name),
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
	for _, tc := range []struct {
		name   string
		path   string
		lines  []string
		status int
		coding string
	}{
		{"absent", target, nil, 200, ""},
		{"empty", target, []string{"", " , "}, 200, ""},
		{"identity", target, []string{"identity"}, 200, ""},
		{"gzip", target, []string{"gzip"}, 200, gzipCoding},
		{"ties", target, []string{"gzip, identity, br"}, 200, brCoding},
		{"case and multiple lines", target, []string{"GZIP;Q=0.1", " Br; q=0.8"}, 200, brCoding},
		{"quality ordering", target, []string{"br;q=0.7,gzip;q=1.000"}, 200, gzipCoding},
		{"explicit zero beats wildcard", target, []string{"br;q=0,*;q=1"}, 200, gzipCoding},
		{"positive weight beats implicit identity", target, []string{"br;q=0,gzip;q=0.8"}, 200, gzipCoding},
		{"minimum positive weight", target, []string{"gzip;q=0.001"}, 200, gzipCoding},
		{"explicit identity can win", target, []string{"identity;q=0.9,gzip;q=0.8"}, 200, ""},
		{"wildcard excludes implied identity", target, []string{"*;q=0,br;q=0.1"}, 200, brCoding},
		{"wildcard allows explicit identity", target, []string{"*;q=0,identity;q=0.1"}, 200, ""},
		{"wildcard rejects all", target, []string{"*;q=0"}, 406, ""},
		{"all explicitly rejected", target, []string{"br;q=0,gzip;q=0,identity;q=0"}, 406, ""},
		{"unknown coding", target, []string{"zstd"}, 200, ""},
		{
			"malformed weights ignored", target,
			[]string{"br;q=1.001,br;q=0.1234,br;q=.9", "br;q=NaN,gzip;q=0.2"},
			200, gzipCoding,
		},
		{"missing sidecars", "/", []string{"br,gzip"}, 200, ""},
		{"identity only forbidden", "/", []string{"br,identity;q=0"}, 406, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the request with its original field lines.
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tc.path, http.NoBody)
			for _, line := range tc.lines {
				req.Header.Add(header, line)
			}
			rec := httptest.NewRecorder()

			// Act by fetching the logical asset.
			svc.ServeHTTP(rec, req)

			// Assert status, selected representation and cache variation.
			require.Equal(t, tc.status, rec.Code)
			require.Equal(t, tc.coding, rec.Header().Get(encoding))
			require.Equal(t, header, rec.Header().Get(vary))
			if tc.status == http.StatusNotAcceptable {
				require.Empty(t, rec.Header().Get("Cache-Control"))
			}
		})
	}
}
