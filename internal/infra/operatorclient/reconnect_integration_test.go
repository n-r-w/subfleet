//go:build integration

package operatorclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	watchuc "github.com/n-r-w/subfleet/internal/usecase/watch"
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

	client, err := NewOpener(peer.URL, "owner").Open("/project", mo.None[string]())
	require.NoError(t, err)

	// Act by listing sessions, consuming the first SSE stream to EOF, and tracking the applied sequence.
	sessions, err := client.ListSessions(t.Context())
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	require.Equal(t, "sf-9", sessions[0].ID)

	sub := client.Subscribe(t.Context(), "sf-9", 0)
	defer sub.Close()

	var cursor int64
	var streamErr error
	for {
		batch := sub.Receive()
		for _, ev := range batch.Events {
			cursor = ev.Seq
		}
		if batch.Err != nil || batch.Closed {
			streamErr = batch.Err
			break
		}
	}

	// Assert the applied cursor and scope survive the disconnect.
	require.Equal(t, int64(7), cursor)
	require.Error(t, streamErr)
	first := <-queries
	require.Equal(t, "/api/v1/sessions/sf-9/events", first.Path)
	scope := url.Values{"agent": {"owner"}, "project": {"/project"}}
	require.Equal(t, scope, first.Query())

	// Act by resuming from the last applied sequence against a quiet journal.
	resumedSub := client.Subscribe(t.Context(), "sf-9", cursor)
	defer resumedSub.Close()
	ready := make(chan watchuc.Batch, 1)
	go func() { ready <- resumedSub.Receive() }()

	// Assert admission arrives without a new event and preserves the scoped query with after_seq=7.
	select {
	case batch := <-ready:
		require.True(t, batch.Admitted)
		require.NoError(t, batch.Err)
		require.Empty(t, batch.Events)
	case <-time.After(3 * time.Second):
		t.Fatal("no admission notification for quiet journal")
	}
	resumed := <-queries
	require.Equal(t, first.Path, resumed.Path)
	scope.Set("after_seq", "7")
	require.Equal(t, scope, resumed.Query())
}
