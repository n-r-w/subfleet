//go:build integration

package operatorclient

import (
	"encoding/json/jsontext"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	watchctrl "github.com/n-r-w/subfleet/internal/controller/watch"
	watchdir "github.com/n-r-w/subfleet/internal/infra/projectdir/watch"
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
				`data: {"seq":7,"session_id":"sf-9","kind":"output","payload":{"kind":"tool_call",`+
					`"args":{"id":9007199254740993},"is_error":false,"response":"",`+
					`"failure":{"may_have_effects":false},"backend_session_id":"native","pane_screen":"screen",`+
					`"handler_id":"handler","installed_version":"1","workflow":{"successor_workflow_id":"next",`+
					`"successor_stage":{"id":"review","summary":"inspect"}}}}`+"\n\n",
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
		for i := range batch.Events {
			ev := &batch.Events[i]
			// Assert the projector receives exact arguments and options, but no launch or pane metadata.
			facts := &ev.Facts
			require.Equal(t, jsontext.Value("9007199254740993"), facts.ToolArgs["id"])
			require.Equal(t, mo.Some(false), facts.Failed)
			require.Equal(t, mo.Some(""), facts.Response)
			require.Equal(t, mo.Some(false), facts.Failure.MustGet().MayHaveEffects)
			require.True(t, facts.BackendID.IsNone())
			require.True(t, facts.PaneScreen.IsNone())
			require.True(t, facts.HandlerID.IsNone())
			require.True(t, facts.InstalledVersion.IsNone())
			wf := facts.Workflow.MustGet()
			require.Equal(t, mo.Some("next"), wf.SuccessorWorkflow)
			require.Equal(t, "inspect", wf.SuccessorStage.MustGet().Summary)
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

// TestScopedDenials verifies the public Watch session reports collection and journal denials unchanged.
func TestScopedDenials(t *testing.T) {
	t.Parallel()
	// Arrange an Operator peer rejecting session discovery and the selected journal separately.
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/sessions":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":"outside scope"}`)
		case "/api/v1/sessions/sf-9/events":
			http.Error(w, "gone", http.StatusNotFound)
		default:
			http.Error(w, "temporary", http.StatusInternalServerError)
		}
	}))
	defer peer.Close()
	service := watchuc.New(watchdir.New(), NewOpener(peer.URL, "owner"))
	scoped, err := service.Open(t.Context(), t.TempDir())
	require.NoError(t, err)

	// Act and assert collection denial retains the daemon diagnostic.
	_, err = scoped.ListSessions(t.Context())
	require.ErrorIs(t, err, watchctrl.ErrDenied)
	require.EqualError(t, err, "HTTP 403: outside scope")

	// Act and assert journal rejection survives stream error joining and the controller boundary.
	sub := scoped.OpenJournal("sf-9").Subscribe(t.Context())
	defer sub.Close()
	batch := sub.Receive()
	require.ErrorIs(t, batch.Err, watchctrl.ErrDenied)
	require.EqualError(t, batch.Err, "HTTP 404: gone")

	// Act and assert a transient workflow failure is not a scope denial.
	_, err = scoped.ListRuns(t.Context())
	require.NotErrorIs(t, err, watchctrl.ErrDenied)
	require.EqualError(t, err, "HTTP 500: temporary")
}
