//go:build integration

package memoryhttp

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// TestProviderRoundTrip checks both wire contracts against one loopback provider.
func TestProviderRoundTrip(t *testing.T) {
	t.Parallel()

	// Arrange a server with reversed embedding indices and a valid sparse ranking.
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Equal(t, "api-version=test%2Fversion", r.URL.RawQuery)
		type request struct {
			Model     string   `json:"model"`
			Input     []string `json:"input"`
			Query     string   `json:"query"`
			Documents []string `json:"documents"`
			TopN      int      `json:"top_n"`
		}
		var got request
		if !assert.NoError(t, json.UnmarshalRead(r.Body, &got)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/v1/embeddings":
			assert.Equal(t, request{
				Model:     "embed",
				Input:     []string{"prefix one", "prefix two"},
				Query:     "",
				Documents: nil,
				TopN:      0,
			}, got)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"data":[{"index":1,"embedding":[3,4]},{"index":0,"embedding":[0,-2]}]}`)
		case "/v1/rerank":
			assert.Equal(t, request{
				Model:     "rank",
				Input:     nil,
				Query:     "question",
				Documents: []string{"one", "two"},
				TopN:      2,
			}, got)
			_, _ = io.WriteString(w, `{"results":[{"index":1,"relevance_score":0.875}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	svc := New()
	t.Cleanup(svc.CloseIdleConnections)
	base := srv.URL + "/v1///?api-version=test%2Fversion#ignored"

	// Act on both operations through the same adapter.
	vectors, embedErr := svc.Embed(t.Context(), embedRequest(base, mo.None[string](), time.Second))
	scores, rankErr := svc.Rerank(t.Context(), memory.RerankRequest{
		Provider: config.MemoryRerankerConfig{
			BaseURL:   base,
			Model:     "rank",
			APIKeyEnv: mo.None[string](),
			Timeout:   time.Second,
			MinScore:  mo.None[float64](),
		},
		Query:    "question",
		Passages: []string{"one", "two"},
	})

	// Assert one HTTP exchange per operation and results aligned to their input identities.
	require.NoError(t, embedErr)
	require.NoError(t, rankErr)
	require.Equal(t, [][]float32{{0, -1}, {0.6, 0.8}}, vectors)
	require.Equal(t, []memory.RerankScore{{Index: 1, Score: 0.875}}, scores)
	require.EqualValues(t, 2, requests.Load())
}

// TestProviderCredentialErrors preserves diagnostics while masking echoed credentials and failing locally if missing.
func TestProviderCredentialErrors(t *testing.T) {
	const (
		key    = "SUBFLEET_TEST_MEMORYHTTP_API_KEY"
		secret = "test-bearer-secret"
	)

	// Arrange a provider that echoes the supplied credential in authentication errors.
	t.Setenv(key, secret)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, "Bearer "+secret, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(
			w,
			"provider denied "+secret+"; "+strings.Repeat("x", 5000)+"; account suspended: "+secret,
		)
	}))
	t.Cleanup(srv.Close)
	svc := New()
	t.Cleanup(svc.CloseIdleConnections)
	req := embedRequest(srv.URL, mo.Some(key), time.Second)

	// Act with a valid local credential against the rejecting provider.
	_, err := svc.Embed(t.Context(), req)

	// Assert that both the status and non-secret diagnostic text are retained.
	require.ErrorContains(t, err, "401 Unauthorized")
	require.ErrorContains(t, err, "provider denied")
	require.ErrorContains(t, err, "; account suspended:")
	require.NotContains(t, err.Error(), secret)

	for _, value := range []string{"", " \t "} {
		// Arrange an empty or whitespace-only credential.
		t.Setenv(key, value)

		// Act again without a usable local credential.
		_, err = svc.Embed(t.Context(), req)

		// Assert the operator can fix the named variable without a provider call.
		require.ErrorContains(t, err, key)
		require.EqualValues(t, 1, requests.Load())
	}
}

// TestProviderBadResponses rejects redirects, bounds diagnostics, and fails on invalid JSON and provider data.
func TestProviderBadResponses(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "redirect", status: http.StatusFound, body: "provider moved", want: "302 Found"},
		{
			name: "server error", status: http.StatusBadGateway,
			body: "temporarily unavailable\nsecond detail", want: "502 Bad Gateway",
		},
		{
			name: "bounded server error", status: http.StatusBadGateway,
			body: strings.Repeat("x", 70<<10), want: "502 Bad Gateway",
		},
		{name: "broken JSON", status: http.StatusOK, body: `{"data":`, want: ""},
		{name: "missing embedding", status: http.StatusOK, body: `{"data":[{"index":0,"embedding":[1]}]}`, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange one bad provider response and a reachable redirect target.
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path == "/elsewhere" {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			svc := New()
			t.Cleanup(svc.CloseIdleConnections)

			// Act on the provider's response.
			got, err := svc.Embed(t.Context(), embedRequest(srv.URL, mo.None[string](), 0))

			// Assert no retry/follow-up and that diagnostics preserve status and bounded body text.
			require.Error(t, err)
			require.Nil(t, got)
			require.EqualValues(t, 1, requests.Load())
			if tc.want != "" {
				require.ErrorContains(t, err, tc.want)
				require.ErrorContains(t, err, tc.body[:min(len(tc.body), 4096)])
				if len(tc.body) > 64<<10 {
					require.ErrorContains(t, err, "[response truncated]")
					require.Less(t, len(err.Error()), 65<<10)
				} else {
					require.NotContains(t, err.Error(), "[response truncated]")
				}
			}
		})
	}
}

// TestProviderEmbeddingCoordinates distinguishes a malformed null from a genuine zero.
func TestProviderEmbeddingCoordinates(t *testing.T) {
	t.Parallel()
	for _, coordinate := range []string{"null", "0"} {
		t.Run(coordinate, func(t *testing.T) {
			t.Parallel()
			// Arrange two vectors for the two requested texts.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(
					w,
					`{"data":[{"index":0,"embedding":[`+coordinate+`,1]},{"index":1,"embedding":[1,0]}]}`,
				)
			}))
			t.Cleanup(srv.Close)
			svc := New()
			t.Cleanup(svc.CloseIdleConnections)
			// Act by decoding the provider response.
			got, err := svc.Embed(t.Context(), embedRequest(srv.URL, mo.None[string](), 0))
			// Assert only numeric coordinates are accepted.
			if coordinate == "null" {
				require.Error(t, err)
				require.Nil(t, got)
			} else {
				require.NoError(t, err)
				require.Equal(t, [][]float32{{0, 1}, {1, 0}}, got)
			}
		})
	}
}

// TestProviderDeadline respects both the configured timeout and a shorter caller deadline.
func TestProviderDeadline(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name        string
		parent      time.Duration
		provider    time.Duration
		parentFires bool
	}{
		{name: "provider", parent: 3 * time.Second, provider: 200 * time.Millisecond, parentFires: false},
		{name: "parent", parent: 200 * time.Millisecond, provider: 3 * time.Second, parentFires: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a loopback provider that cannot finish before cancellation.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				if assert.NoError(t, http.NewResponseController(w).Flush()) {
					<-r.Context().Done()
				}
			}))
			t.Cleanup(srv.Close)
			svc := New()
			t.Cleanup(svc.CloseIdleConnections)
			ctx, cancel := context.WithTimeout(t.Context(), tc.parent)
			defer cancel()

			// Act on an incomplete provider response.
			_, err := svc.Embed(ctx, embedRequest(srv.URL, mo.None[string](), tc.provider))

			// Assert the earliest deadline wins, including during response decoding.
			require.ErrorIs(t, err, context.DeadlineExceeded)
			if tc.parentFires {
				require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
			} else {
				require.NoError(t, ctx.Err())
			}
		})
	}
}

// TestProviderInterruptedError preserves both the partial diagnostic body and the transport cause.
func TestProviderInterruptedError(t *testing.T) {
	t.Parallel()

	// Arrange a loopback provider that closes its response before the promised body length.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "provider offline")
	}))
	t.Cleanup(srv.Close)
	svc := New()
	t.Cleanup(svc.CloseIdleConnections)

	// Act on an incomplete provider error response.
	_, err := svc.Embed(t.Context(), embedRequest(srv.URL, mo.None[string](), time.Second))

	// Assert the operator can diagnose the status, partial body, and interrupted read.
	require.ErrorContains(t, err, "503 Service Unavailable")
	require.ErrorContains(t, err, "provider offline")
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// embedRequest supplies two ready-to-send texts and the requested endpoint settings.
func embedRequest(base string, key mo.Option[string], timeout time.Duration) memory.EmbedRequest {
	return memory.EmbedRequest{
		Provider: config.MemoryEmbeddingsConfig{
			BaseURL:        base,
			Model:          "embed",
			APIKeyEnv:      key,
			QueryPrefix:    "",
			DocumentPrefix: "",
			Timeout:        timeout,
			MinScore:       0,
		},
		Texts: []string{"prefix one", "prefix two"},
	}
}
