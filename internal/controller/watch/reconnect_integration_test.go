//go:build integration

package watch

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/transport"
)

// TestResumeQuietJournal checks actual scoped SSE reconnection when the server has no newer events.
func TestResumeQuietJournal(t *testing.T) {
	t.Parallel()
	// Arrange a peer that ends its first stream and holds the resumed one open without sending another event.
	queries := make(chan *url.URL, 2)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/sessions" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"sessions":[{"id":"sf-9"}]}`)
			return
		}
		queries <- r.URL
		w.Header().Set("Content-Type", "text/event-stream")
		if r.URL.Query().Get("after_seq") == "" {
			_, _ = io.WriteString(
				w,
				`data: {"seq":7,"session_id":"sf-9","kind":"output","payload":{"kind":"text","text":"evidence"}}`+"\n\n",
			)
			return
		}
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer peer.Close()
	c, err := transport.New(peer.URL, "owner", "/project", mo.None[string]())
	require.NoError(t, err)
	colors, err := theme.Select(theme.Default)
	require.NoError(t, err)
	m := newModel(t.Context(), c, "/project", colors)
	read := m.useCollection(m.refresh().(collection))
	require.NotNil(t, read)
	defer m.selectSession(operator.Session{})
	// Act through the last applied event and the connection loss.
	for read != nil {
		read = m.useEvents(read().(received))
	}
	// Assert the applied cursor and scope survive the disconnect.
	require.Equal(t, int64(7), m.selection.cursor)
	require.Error(t, m.selection.err)
	first := <-queries
	require.Equal(t, "/api/v1/sessions/sf-9/events", first.Path)
	scope := url.Values{"agent": {"owner"}, "project": {"/project"}}
	require.Equal(t, scope, first.Query())
	// Act on successful list refresh without the selected session.
	read = m.useCollection(collection{})
	ready := make(chan tea.Msg, 1)
	go func() { ready <- read() }()
	// Assert admission clears the error without a new event or losing the cursor.
	select {
	case msg := <-ready:
		m.Update(msg)
	case <-time.After(3 * time.Second):
		t.Fatal("no admission notification for quiet journal")
	}
	require.NoError(t, m.selection.err)
	require.Equal(t, int64(7), m.selection.cursor)
	resumed := <-queries
	require.Equal(t, first.Path, resumed.Path)
	scope.Set("after_seq", "7")
	require.Equal(t, scope, resumed.Query())
}
