//go:build integration

package tests

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
	"github.com/n-r-w/subfleet/tests/internal/harness"
	wire "github.com/n-r-w/subfleet/tests/internal/operator"
)

// TestScriptedPiCommands checks the original command rows and native continuation in both load orders.
func TestScriptedPiCommands(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"managed-first", "command-first"} {
		t.Run(order, func(t *testing.T) {
			t.Parallel()
			// Arrange a real managed Pi, a controlled model, and a gated shell source.
			h, peer, path, _ := startScriptedPi(t, true, order == "command-first")
			const stream = scriptedTaskStream

			// Act by launching two identical commands without waiting for either to finish.
			scriptedHTTP[jsontext.Value](t, h, http.MethodPost, path+"/messages", 202,
				map[string]any{"operation_id": "send", "text": "Run both commands"})
			model := nextScriptCall(t, peer, pi.ModelPath)
			model.Reply(
				scriptedReply(
					scriptedTool("first-call", "bash", map[string]any{"command": peer.Command, "background": true}),
				),
			)
			first := nextScriptCall(t, peer, pi.ShellPath)
			model = nextScriptCall(t, peer, pi.ModelPath)
			model.Reply(
				scriptedReply(
					scriptedTool("second-call", "bash", map[string]any{"command": peer.Command, "background": true}),
				),
			)
			second := nextScriptCall(t, peer, pi.ShellPath)
			nextScriptCall(t, peer, pi.ModelPath).Reply(scriptedReply(scriptedText("Working independently")))

			// Assert the launch receipts did not settle either row, and progress agrees in list and detail.
			waiting := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
				return view.Task.Waiting && view.Task.Background != nil && view.Task.Background.Commands == 2
			})
			rows := scriptedBashRows(waiting, "tool_call", true)
			require.Len(t, rows, 2)
			for _, row := range rows {
				require.Nil(t, row.CompletedAt)
			}
			require.Empty(t, scriptedBashRows(waiting, "tool_result", false))
			list := scriptedHTTP[operator.WebTasksResponse](t, h, http.MethodGet, "/api/v1/web/tasks", 200, nil)
			require.Len(t, list.Tasks, 1)
			require.Equal(t, waiting.Task.Background, list.Tasks[0].Task.Background)
			require.True(t, list.Tasks[0].Task.Waiting)

			// Act by releasing the second command first, with empty output, then the first with failure.
			second.Reply(map[string]any{"output": "", "code": 0})
			resumed := nextScriptCall(t, peer, pi.ModelPath)
			awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
				// Pending counts can change before the native history entry commits.
				return !view.Task.Waiting && view.Task.Background != nil && view.Task.Background.Commands == 1 &&
					len(scriptedBashRows(view, "tool_result", false)) == 1
			})
			resumed.Reply(scriptedReply(scriptedText("Continuing independently")))
			awaitScriptedPiTask(
				t,
				h,
				stream,
				path,
				func(view operator.WebTaskResponse) bool { return view.Task.Waiting },
			)
			first.Reply(map[string]any{"output": "command-failure-marker", "code": 23})
			resumed = nextScriptCall(t, peer, pi.ModelPath)
			require.Contains(t, string(resumed.Input), "command-failure-marker")
			resumed.Reply(scriptedReply(scriptedText("Finished without repeating command output")))

			// Assert persistence paired both results with their original calls and retained one managed attempt.
			settled := awaitScriptedPiTask(t, h, stream, path, func(view operator.WebTaskResponse) bool {
				return view.Chat != nil && view.Chat.Outcome != nil && view.Task.Background == nil
			})
			require.False(t, settled.Task.Waiting)
			results := scriptedBashRows(settled, "tool_result", false)
			require.Len(t, results, 2)
			originals := rows
			for i, result := range results {
				original := originals[len(originals)-1-i]
				require.Equal(t, original.Chat.ToolId, result.Chat.ToolId)
				require.Equal(t, rows[0].Chat.AttemptId, result.Chat.AttemptId)
				require.Equal(t, original.CreatedAt, result.CreatedAt)
				require.NotNil(t, result.CompletedAt)
				require.False(t, result.CompletedAt.Before(result.CreatedAt))
			}
			// Assert the payload once, using the logical detail when the summary omits it.
			require.Contains(t, scriptedBashResult(t, h, path, &results[0]), "(no output)")
			require.True(t, *results[1].Chat.ToolFailed)
			require.Contains(t, scriptedBashResult(t, h, path, &results[1]), "command-failure-marker")

			// Act by reconnecting from the terminal cursor and requesting a page through the results.
			openScriptedPiStream(t, h, "reconnected", settled.Task.Id, strconv.FormatInt(settled.Cursor, 10))
			page := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet,
				path+"?limit=2&before="+strconv.FormatInt(results[1].Cursor+1, 10), 200, nil)
			// Assert the paginated history retains the attributed result after reconnecting.
			require.Contains(t, scriptedBashRows(page, "tool_result", false), results[1])
		})
	}
}

// scriptedTaskStream is the stream opened before startup settles.
const scriptedTaskStream = "task"

// startScriptedPi boots the daemon and awaits the isolated managed chat's ready view.
func startScriptedPi(t *testing.T, paired, reverse bool) (*runtimeCase, pi.Scripted, string, operator.WebTaskResponse) {
	t.Helper()
	binary, err := clientBinary(t.Context())
	require.NoError(t, err)
	h := newRuntimeCase(t, binary.Path)
	peer := pi.InstallScripted(t, h.dir, paired, reverse)
	h.daemon.SetEnvironment(peer.Environment)
	_, err = h.daemon.Start(t.Context())
	require.NoError(t, err)
	require.NoError(t, pi.WriteScriptedChildMCP(h.dir, binary.Path, h.daemon.Endpoint()))
	options := scriptedHTTP[operator.WebLaunchOptions](t, h, http.MethodGet, "/api/v1/web/launch-options", 200, nil)
	launch := scriptedHTTP[operator.WebReceipt](t, h, http.MethodPost, "/api/v1/web/tasks", 202,
		map[string]any{
			"operation_id": "launch", "configuration": "coding", "cwd": h.dir, "physical_cwd": h.dir,
			"revision": options.Revision,
		})
	task := launch.TaskId
	require.NotEmpty(t, task)
	openScriptedPiStream(t, h, scriptedTaskStream, task, "")
	path := "/api/v1/web/tasks/" + task
	ready := awaitScriptedPiTask(
		t,
		h,
		scriptedTaskStream,
		path,
		func(view operator.WebTaskResponse) bool {
			return view.Chat != nil && (view.Chat.CanSend || view.Chat.Error != nil)
		},
	)
	require.Nil(t, ready.Chat.Error)
	return h, peer, path, ready
}

// scriptedHTTP calls the public Operator API and decodes its response.
func scriptedHTTP[T any](t *testing.T, h *runtimeCase, method, path string, status int, body any) T {
	t.Helper()
	data, err := json.Marshal(body)
	require.NoError(t, err)
	contentType := "application/json"
	if method == http.MethodPost && (strings.HasSuffix(path, "/messages") || strings.HasSuffix(path, "/queue")) {
		var content bytes.Buffer
		writer := multipart.NewWriter(&content)
		require.NoError(t, writer.WriteField("metadata", string(data)))
		require.NoError(t, writer.Close())
		data, contentType = content.Bytes(), writer.FormDataContentType()
	}
	client := http.Client{
		Timeout:       harness.Timeout,
		Transport:     nil,
		CheckRedirect: nil,
		Jar:           nil,
	}
	req, err := http.NewRequestWithContext(t.Context(), method, h.daemon.Endpoint()+path, bytes.NewReader(data))
	require.NoError(t, err)
	req.Header.Set("Content-Type", contentType)
	res, err := client.Do(req)
	require.NoError(t, err)
	defer func() { require.NoError(t, res.Body.Close()) }()
	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Equal(t, status, res.StatusCode, "%s %s: %s", method, path, raw)
	var result T
	if len(raw) != 0 {
		require.NoError(t, json.Unmarshal(raw, &result))
	}
	return result
}

// openScriptedPiStream connects to one task's notifications.
func openScriptedPiStream(t *testing.T, h *runtimeCase, name, task, after string) {
	t.Helper()
	query := map[string][]string{"task": {task}}
	if after != "" {
		query["after_seq"] = []string{after}
	}
	_, err := h.streams.Open(t.Context(), h.daemon.Endpoint(), wire.OpenRequest{
		Name: name,
		Request: wire.Request{
			Method:  http.MethodGet,
			Path:    "/api/v1/web/stream",
			Task:    "",
			Part:    "",
			Query:   query,
			Headers: map[string]string{"Accept": "text/event-stream"},
		},
	})
	require.NoError(t, err)
}

// awaitScriptedPiTask refetches only on a live event, not on a timer.
func awaitScriptedPiTask(
	t *testing.T,
	h *runtimeCase,
	stream, path string,
	want func(operator.WebTaskResponse) bool,
) operator.WebTaskResponse {
	t.Helper()
	deadline := time.After(harness.Timeout)
	for {
		view := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, path, 200, nil)
		if want(view) {
			return view
		}
		select {
		case <-deadline:
			t.Fatalf("no matching task snapshot: %+v %+v", view.Task, view.Chat)
		default:
		}
		_, err := h.streams.Read(t.Context(), wire.StreamRead{
			Name:            stream,
			Count:           1,
			Event:           "",
			Match:           nil,
			AllowEOF:        false,
			AllowTruncation: false,
		})
		require.NoError(t, err, "last task: %+v %+v", view.Task, view.Chat)
	}
}

// nextScriptCall waits for the next gated external effect.
func nextScriptCall(t *testing.T, peer pi.Scripted, path string) pi.ScriptCall {
	t.Helper()
	calls := peer.ModelCalls
	switch path {
	case pi.ChildPath:
		calls = peer.ChildCalls
	case pi.ShellPath:
		calls = peer.ShellCalls
	case pi.InputPath:
		calls = peer.InputCalls
	case pi.QueuedPath:
		calls = peer.QueuedCalls
	}
	select {
	case call := <-calls:
		require.Equal(t, path, call.Path)
		return call
	case <-time.After(harness.Timeout):
		t.Fatalf("no callback for %s", path)
		return pi.ScriptCall{}
	}
}

// scriptedResultMessages isolates model-facing result messages by their full session ID.
func scriptedResultMessages(t *testing.T, input jsontext.Value, session string) [][]string {
	t.Helper()
	var context struct {
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(input, &context))
	var results [][]string
	for _, message := range context.Messages {
		// Pi presents the result entry as a user message, not as the originating MCP tool reply.
		if message.Role != "user" {
			continue
		}
		var words []string
		for _, block := range message.Content {
			if block.Type == "text" {
				words = append(words, strings.FieldsFunc(block.Text, func(r rune) bool {
					return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '-' && r != '_'
				})...)
			}
		}
		if slices.Contains(words, session) {
			results = append(results, words)
		}
	}
	return results
}

// scriptedBashRows picks command rows without inspecting assistant prose.
func scriptedBashRows(view operator.WebTaskResponse, kind string, background bool) []operator.WebTaskActivity {
	var rows []operator.WebTaskActivity
	for _, row := range view.Timeline {
		if row.Kind == kind && row.Chat != nil && row.Chat.Tool != nil && *row.Chat.Tool == "bash" &&
			(kind != "tool_call" || (row.Chat.ToolAnchorCursor == nil &&
				(row.Chat.ToolBackground != nil && *row.Chat.ToolBackground) == background)) &&
			(row.Hidden == nil || !*row.Hidden) {
			rows = append(rows, row)
		}
	}
	return rows
}

// scriptedBashResult reads the canonical display output without assuming it fits inline.
func scriptedBashResult(t *testing.T, h *runtimeCase, path string, row *operator.WebTaskActivity) string {
	t.Helper()
	if row.Chat.Text != nil {
		return *row.Chat.Text
	}
	require.Equal(t, new(true), row.Chat.ToolPayloadDeferred)
	detail := scriptedHTTP[operator.WebTaskActivityDetail](t, h, http.MethodGet,
		path+"/activity/"+strconv.FormatInt(row.Cursor, 10), 200, nil)
	require.NotNil(t, detail.Text)
	return *detail.Text
}

// scriptedReply supplies the provider's assistant content.
func scriptedReply(content ...map[string]any) map[string]any {
	return map[string]any{"content": content}
}

// scriptedTool builds a native Pi tool call from the test script.
func scriptedTool(id, name string, args map[string]any) map[string]any {
	return map[string]any{"type": "toolCall", "id": id, "name": name, "arguments": args}
}

// scriptedText emits an assistant answer or interim message.
func scriptedText(text string) map[string]any { return map[string]any{"type": "text", "text": text} }
