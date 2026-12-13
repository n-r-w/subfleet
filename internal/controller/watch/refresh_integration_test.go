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
)

// TestIndependentRefresh verifies a blocked session list cannot delay scoped workflow discovery.
func TestIndependentRefresh(t *testing.T) {
	t.Parallel()
	// Arrange a local Operator peer that withholds the session reply.
	blocked := make(chan struct{})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/sessions" {
			close(blocked)
			<-r.Context().Done()
			return
		}
		query := r.URL.Query()
		if r.URL.Path != "/api/v1/workflow-runs" || query.Get("agent") != "main" ||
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
		_, _ = io.WriteString(w, `{"runs":[{"workflow_id":"outsideGit","run_id":"standalone","status":"active"}]}`)
	}))
	defer peer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, err := newClient(peer.URL, "main", "/project", mo.None[string]())
	require.NoError(t, err)
	colors, err := SelectTheme(DefaultTheme)
	require.NoError(t, err)
	m := newModel(ctx, c, "/project", colors)
	// Act in a real event loop, quitting once a frame contains the standalone workflow.
	program := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutSignalHandler(), tea.WithoutRenderer(), tea.WithWindowSize(100, 25),
		tea.WithFilter(func(view tea.Model, msg tea.Msg) tea.Msg {
			if strings.Contains(ansi.Strip(view.View().Content), "outsideGit") {
				return tea.Quit()
			}
			return msg
		}))
	_, err = program.Run()
	// Assert the standalone summary appeared while the session reply was still blocked.
	require.NoError(t, err)
	require.Contains(t, ansi.Strip(m.View().Content), "outsideGit")
}
