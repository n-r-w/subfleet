//go:build integration

package http

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestHistoryReportsTruncation verifies snapshot failure after the first event is not a successful EOF.
func TestHistoryReportsTruncation(t *testing.T) {
	t.Parallel()
	// Arrange a real HTTP connection and a fault after the first committed record.
	inspection, stream := mockHistory(t, false)
	gomock.InOrder(
		stream.EXPECT().Next(gomock.Any()).Return(testEvent("first"), nil),
		stream.EXPECT().Next(gomock.Any()).Return(execution.HistoryEvent{}, errors.New("test reader failed")),
		stream.EXPECT().Close(),
	)
	server := startHistoryServer(t, t.Context(), inspection)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+testHistoryPath, nil)
	require.NoError(t, err)

	// Act by reading the committed prefix and then attempting to read to the end of the snapshot.
	resp, err := server.Client().Do(request)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	data, err := io.ReadAll(resp.Body)

	// Assert the committed prefix was delivered and this was not a complete snapshot.
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, string(data), `"text":"first"`)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// TestGeneratedHistorySnapshotsReadZeroOrManyRecords checks the raw client decodes each record and its optional facts.
func TestGeneratedHistorySnapshotsReadZeroOrManyRecords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		after int64
		want  []int64
	}{
		{name: "after latest event", after: 3, want: []int64{}},
		{name: "two remaining events", after: 1, want: []int64{2, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the real HTTP controller and the selected committed suffix.
			project := "/one & two"
			gitCommonDir := "/repo/.git"
			inspection, stream := mockHistoryRequest(t, HistoryRequest{
				Selection: SessionSelection{
					Initiator:    mo.Some("reader"),
					Project:      mo.Some(project),
					GitCommonDir: mo.Some(gitCommonDir),
				},
				ID:    "sf-1",
				After: tc.after,
				Live:  false,
			})
			calls := make([]any, 0, len(tc.want)+2)
			for _, seq := range tc.want {
				event := testEvent("line one\nline two")
				event.Seq = seq
				if seq == 2 {
					event.Facts.OutputKind = mo.Some(execution.ToolCall)
					event.Facts.ToolBackground = mo.Some(true)
				}
				calls = append(calls, stream.EXPECT().Next(gomock.Any()).Return(event, nil))
			}
			calls = append(
				calls,
				stream.EXPECT().Next(gomock.Any()).Return(execution.HistoryEvent{}, io.EOF),
				stream.EXPECT().Close(),
			)
			gomock.InOrder(calls...)
			client := generatedHistoryClient(t, startHistoryServer(t, t.Context(), inspection))
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()

			// Act through the generated raw method and decode physical lines with the generated record DTO.
			resp, err := client.GetSessionEvents(ctx, "sf-1", &operator.GetSessionEventsParams{
				Agent:        new("reader"),
				Project:      &project,
				GitCommonDir: &gitCommonDir,
				AfterSeq:     &tc.after,
				LastEventID:  nil,
			})
			require.NoError(t, err)
			defer func() { require.NoError(t, resp.Body.Close()) }()
			lines := bufio.NewScanner(resp.Body)
			seen := make([]int64, 0, len(tc.want))
			for lines.Scan() {
				var event operator.HistoryEvent
				require.NoError(t, json.Unmarshal(lines.Bytes(), &event))
				require.Equal(t, "sf-1", event.SessionId)
				require.Equal(t, new("line one\nline two"), event.Payload.Text)
				marker := ""
				if event.Seq == 2 {
					require.Equal(t, new(true), event.Payload.ToolBackground)
					marker = `,"kind":"tool_call","tool_background":true`
				} else {
					require.Nil(t, event.Payload.ToolBackground)
				}
				const expected = `{"session_id":"sf-1","seq":%d,"prompt_number":1,"kind":"output",` +
					`"created_at":"1970-01-01T00:00:00.001Z","payload":{"text":"line one\nline two"%s}}`
				require.JSONEq(t, fmt.Sprintf(expected, event.Seq, marker), lines.Text())
				seen = append(seen, event.Seq)
			}

			// Assert the generated query bound correctly and the snapshot ended with exactly the selected records.
			require.NoError(t, lines.Err())
			require.Equal(t, http.StatusOK, resp.StatusCode)
			require.Equal(t, "application/x-ndjson", resp.Header.Get(contentTypeHeader))
			require.Equal(t, []string{"chunked"}, resp.TransferEncoding)
			require.Equal(t, tc.want, seen)
		})
	}
}

// TestHistoryRejectsRepeatedScopeParameters checks parseHistoryRequest rejects repeated git_common_dir and project.
func TestHistoryRejectsRepeatedScopeParameters(t *testing.T) {
	t.Parallel()
	// Arrange a real HTTP server backed by a mock use case that must not be called for invalid queries.
	ctrl := gomock.NewController(t)
	inspection := NewMockOperatorUsecase(ctrl)
	server := startHistoryServer(t, t.Context(), inspection)

	for _, tc := range []struct {
		name  string
		query string
		want  string
	}{
		{
			name:  "repeated git_common_dir",
			query: "git_common_dir=/repo-a/.git&git_common_dir=/repo-b/.git",
			want:  "expected one value for git_common_dir",
		},
		{
			name:  "repeated project",
			query: "project=/dir-a&project=/dir-b",
			want:  "expected one value for project",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by sending a request with repeated scope query parameters.
			req, err := http.NewRequestWithContext(
				t.Context(), http.MethodGet, server.URL+testHistoryPath+"?"+tc.query, http.NoBody,
			)
			require.NoError(t, err)
			resp, err := server.Client().Do(req)
			require.NoError(t, err)
			defer func() { require.NoError(t, resp.Body.Close()) }()

			// Assert the handler rejects the ambiguous parameter with HTTP 400.
			require.Equal(t, http.StatusBadRequest, resp.StatusCode)
			var detail operator.ErrorDetail
			require.NoError(t, json.UnmarshalRead(resp.Body, &detail))
			require.Contains(t, detail.Error, tc.want)
		})
	}
}

// TestHistoryClosesWhenPeerDisconnects checks frame delivery and stream cleanup on cancellation.
func TestHistoryClosesWhenPeerDisconnects(t *testing.T) {
	t.Parallel()
	// Arrange a live reconnect whose first event will become available only after the client opens it.
	inspection, stream := mockHistory(t, true)
	publish, waiting, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	gomock.InOrder(
		stream.EXPECT().Next(gomock.Any()).DoAndReturn(func(ctx context.Context) (execution.HistoryEvent, error) {
			select {
			case <-publish:
				return testEvent("first"), nil
			case <-ctx.Done():
				return execution.HistoryEvent{}, ctx.Err()
			}
		}),
		stream.EXPECT().Next(gomock.Any()).DoAndReturn(func(ctx context.Context) (execution.HistoryEvent, error) {
			close(waiting)
			<-ctx.Done()
			return execution.HistoryEvent{}, ctx.Err()
		}),
		stream.EXPECT().Close().Do(func() { close(closed) }),
	)
	client := generatedHistoryClient(t, startHistoryServer(t, t.Context(), inspection))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	// Act with both cursors, publish after admission, and read one frame without waiting for EOF.
	resp, err := client.GetSessionEvents(ctx, "sf-1", &operator.GetSessionEventsParams{
		Agent:        nil,
		Project:      nil,
		GitCommonDir: nil,
		AfterSeq:     new(int64(9)),
		LastEventID:  new("0"),
	}, func(_ context.Context, req *http.Request) error {
		req.Header.Set(acceptHeader, sseMedia)
		return nil
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	close(publish)
	lines := bufio.NewScanner(resp.Body)
	require.True(t, lines.Scan())
	id := lines.Text()
	require.True(t, lines.Scan())
	data, found := strings.CutPrefix(lines.Text(), "data: ")
	require.True(t, found)
	require.True(t, lines.Scan())
	require.Empty(t, lines.Text())
	waitHistorySignal(t, waiting)

	// Assert the response uses SSE framing, honors the header cursor, and closes when the client disconnects.
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, sseMedia, resp.Header.Get(contentTypeHeader))
	require.Equal(t, "id: 1", id)
	var event operator.HistoryEvent
	require.NoError(t, json.Unmarshal([]byte(data), &event))
	require.EqualValues(t, 1, event.Seq)
	require.Equal(t, new("first"), event.Payload.Text)
	require.JSONEq(t, `{"session_id":"sf-1","seq":1,"prompt_number":1,"kind":"output",`+
		`"created_at":"1970-01-01T00:00:00.001Z","payload":{"text":"first"}}`, data)
	cancel()
	waitHistorySignal(t, closed)
}

// TestHistorySlowPeerReleasesWithoutReadingAhead verifies a stalled socket stops within its write deadline.
func TestHistorySlowPeerReleasesWithoutReadingAhead(t *testing.T) {
	t.Parallel()
	// Arrange one event larger than the private client's and server's configured socket buffers.
	inspection, stream := mockHistory(t, true)
	event := testEvent(strings.Repeat("a", 512*1024))
	fetched, closed := make(chan struct{}), make(chan struct{})
	gomock.InOrder(
		stream.EXPECT().Next(gomock.Any()).DoAndReturn(func(context.Context) (execution.HistoryEvent, error) {
			close(fetched)
			return event, nil
		}),
		stream.EXPECT().Close().Do(func() { close(closed) }),
	)
	server := startHistoryServer(t, t.Context(), inspection)
	conn, err := net.DialTCP("tcp4", nil, server.Listener.Addr().(*net.TCPAddr))
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()) }()
	require.NoError(t, conn.SetReadBuffer(4096))
	require.NoError(t, conn.SetDeadline(time.Now().Add(20*time.Second)))

	// Act by reading the initial headers but leaving the response body completely unread.
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+testHistoryPath, nil)
	require.NoError(t, err)
	request.Header.Set(acceptHeader, sseMedia)
	require.NoError(t, request.Write(conn))
	resp, err := http.ReadResponse(bufio.NewReader(conn), request)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() }) // The stalled peer closes the socket instead of draining the body.
	require.Equal(t, http.StatusOK, resp.StatusCode)
	waitHistorySignal(t, fetched)

	// Assert the server releases the reader without requesting the next event or an external cancellation.
	waitHistorySignal(t, closed)
}

// testHistoryPath is the global session history route used by the socket tests.
const testHistoryPath = "/api/v1/sessions/sf-1/events"

// mockHistory configures inspection at the transport boundary of the socket tests.
func mockHistory(t *testing.T, live bool) (*MockOperatorUsecase, *MockHistoryStream) {
	t.Helper()
	return mockHistoryRequest(
		t,
		HistoryRequest{
			Selection: SessionSelection{},
			ID:        "sf-1",
			After:     0,
			Live:      live,
		},
	)
}

// mockHistoryRequest expects the exact selection decoded by the real controller.
func mockHistoryRequest(t *testing.T, request HistoryRequest) (*MockOperatorUsecase, *MockHistoryStream) {
	t.Helper()
	ctrl := gomock.NewController(t)
	inspection := NewMockOperatorUsecase(ctrl)
	stream := NewMockHistoryStream(ctrl)
	inspection.EXPECT().OpenHistory(gomock.Any(), request).Return(stream, nil)
	return inspection, stream
}

// generatedHistoryClient uses the raw generated method with the test server's HTTP client.
func generatedHistoryClient(t *testing.T, server *httptest.Server) *operator.Client {
	t.Helper()
	client, err := operator.NewClient(server.URL, operator.WithHTTPClient(server.Client()))
	require.NoError(t, err)
	return client
}

// startHistoryServer serves the actual HTTP controller on its own ephemeral loopback socket.
func startHistoryServer(t *testing.T, ctx context.Context, inspection *MockOperatorUsecase) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	server.Config.Handler = New(strconv.Itoa(port), "/mcp", http.NotFoundHandler(), nil, inspection, nil, nil, nil)
	server.Config.BaseContext = func(net.Listener) context.Context { return ctx }
	server.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
		if err := conn.(*net.TCPConn).SetWriteBuffer(4096); err != nil {
			t.Error(err)
		}
		return ctx
	}
	server.Start()
	t.Cleanup(server.Close)
	return server
}

// testEvent supplies a committed record to the transport.
func testEvent(text string) execution.HistoryEvent {
	return execution.HistoryEvent{
		SessionID:    "sf-1",
		Seq:          1,
		PromptNumber: 1,
		Kind:         execution.Output,
		CreatedAt:    time.UnixMilli(1).UTC(),
		Facts: execution.HistoryFacts{
			NestedTools:      nil,
			ToolBackground:   mo.None[bool](),
			ToolServer:       mo.None[string](),
			ToolOutput:       mo.None[string](),
			StoppedBy:        mo.None[string](),
			Text:             mo.Some(text),
			BackendID:        mo.None[string](),
			Prompt:           mo.None[string](),
			OutputKind:       mo.None[execution.OutputKind](),
			ToolName:         mo.None[string](),
			ToolCallID:       mo.None[string](),
			ToolSubject:      mo.None[string](),
			ToolArgs:         nil,
			Failed:           mo.None[bool](),
			Outcome:          mo.None[execution.Outcome](),
			Response:         mo.None[string](),
			Failure:          mo.None[execution.HistoryFailure](),
			Detail:           mo.None[string](),
			PaneScreen:       mo.None[string](),
			HandlerID:        mo.None[string](),
			InstalledVersion: mo.None[string](),
			Workflow:         mo.None[workflow.Event](),
		},
	}
}

// waitHistorySignal bounds a test wait without sleeping or polling.
func waitHistorySignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(20 * time.Second):
		t.Fatal("history did not reach expected state")
	}
}
