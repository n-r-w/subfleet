//go:build integration

package watch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/transport"
)

// TestIndependentRefresh verifies a blocked session list cannot delay scoped workflow discovery.
func TestIndependentRefresh(t *testing.T) {
	t.Parallel()
	// Arrange a local Operator peer that withholds the session reply.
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
	c, err := transport.New(peer.URL, "main", "/project", mo.None[string]())
	require.NoError(t, err)
	colors, err := theme.Select(theme.Default)
	require.NoError(t, err)
	m := newModel(ctx, c, "/project", colors)
	// Act by allowing recovery only after the terminal reports the failed query.
	failed := false
	program := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutSignalHandler(), tea.WithoutRenderer(), tea.WithWindowSize(100, 25),
		tea.WithFilter(func(view tea.Model, msg tea.Msg) tea.Msg {
			frame := ansi.Strip(view.View().Content)
			if !failed && strings.Contains(frame, "window unavailable") && strings.Contains(frame, "errors: !") {
				failed = true
				close(retry)
			}
			if strings.Contains(frame, "outsideGit") && strings.Contains(frame, "errors: 1") {
				return tea.Quit()
			}
			return msg
		}))
	_, err = program.Run()
	// Assert both summaries recovered while the session reply was still blocked.
	require.NoError(t, err)
	require.True(t, failed)
	require.NotContains(t, ansi.Strip(m.View().Content), "window unavailable")
	require.Contains(t, ansi.Strip(m.View().Content), "outsideGit")
	require.Contains(t, ansi.Strip(m.View().Content), "errors: 1")
}
