//go:build integration

package operatorclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestIndependentRefresh verifies a blocked session list cannot delay scoped workflow discovery.
func TestIndependentRefresh(t *testing.T) {
	t.Parallel()
	// Arrange a local Operator peer that withholds the session reply while serving runs and recovering errors.
	blocked := make(chan struct{})
	retry := make(chan struct{})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/sessions" {
			close(blocked)
			<-r.Context().Done()
			return
		}
		query := r.URL.Query()
		if query.Get("agent") != "main" ||
			query.Get("project") != "/project" || query.Has("git_common_dir") {
			http.NotFound(w, r)
			return
		}
		select {
		case <-blocked:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/workflow-runs":
			_, _ = io.WriteString(w, `{"runs":[{"workflow_id":"outsideGit","run_id":"standalone","status":"active"}]}`)
		case "/api/v1/workflow-errors":
			select {
			case <-retry:
				_, _ = io.WriteString(w, `{"errors":[{"operation":"save","message":"no delegation"}]}`)
			default:
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"error":"window unavailable"}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	client, err := NewOpener(peer.URL, "main").Open("/project", mo.None[string]())
	require.NoError(t, err)

	// Act by starting a blocked ListSessions call while querying runs and errors concurrently.
	listDone := make(chan error, 1)
	go func() {
		_, listErr := client.ListSessions(ctx)
		listDone <- listErr
	}()
	<-blocked

	runs, err := client.ListRuns(ctx)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, "outsideGit", runs[0].WorkflowID)

	_, err = client.ListErrors(ctx)
	require.ErrorContains(t, err, "window unavailable")

	// Act by allowing the error endpoint to recover while sessions remain blocked.
	close(retry)
	failures, err := client.ListErrors(ctx)

	// Assert both summaries succeeded independently of the blocked session request.
	require.NoError(t, err)
	require.Len(t, failures, 1)
	require.Equal(t, "save", failures[0].Operation)
	require.Equal(t, "no delegation", failures[0].Message)
	cancel()
	require.Error(t, <-listDone)
}
