//go:build integration

package tests

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/n-r-w/itestkit"
)

// connectRequest describes the headers sent before and after the SDK handshake.
type connectRequest struct {
	Client          string            `json:"client"`
	Headers         map[string]string `json:"headers"`
	SessionHeaders  map[string]string `json:"session_headers"`
	ObserveProgress bool              `json:"observe_progress"`
}

// mcpTransport supplies per-connection fixture headers at the appropriate protocol boundary.
type mcpTransport struct{ connectRequest }

// RoundTrip supplies the requested headers without mutating SDK-owned requests.
func (tr mcpTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	headers := tr.Headers
	if req.Header.Get(mcpSessionHeader) != "" && tr.SessionHeaders != nil {
		headers = tr.SessionHeaders
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	return http.DefaultTransport.RoundTrip(req)
}

// mcpSessionHeader identifies a negotiated streamable HTTP session.
const mcpSessionHeader = "Mcp-Session-Id"

// mcpRequestTimeout bounds individual operations without timing out the SDK's live SSE stream.
const mcpRequestTimeout = 2 * fixtureTimeout

// connectMCP negotiates a named SDK client against the current daemon run.
func connectMCP(ctx context.Context, h *harness, in connectRequest) (any, error) {
	if h.served == nil || in.Client == "" || h.clients[in.Client] != nil {
		return nil, fmt.Errorf("cannot connect MCP client %q", in.Client)
	}
	//nolint:exhaustruct_v5 // The SDK defaults the remaining client identity metadata and transport settings.
	client := mcp.NewClient(&mcp.Implementation{Name: "runtime-tests", Version: "1"}, h.progressOptions(in))
	//nolint:exhaustruct_v5 // Use the SDK defaults for stream negotiation and retries.
	transport := &mcp.StreamableClientTransport{Endpoint: h.baseURL + "/mcp", HTTPClient: &http.Client{
		Transport: mcpTransport{connectRequest: in}, CheckRedirect: nil, Jar: nil, Timeout: 0,
	}}
	limit, cancel := context.WithTimeout(ctx, mcpRequestTimeout)
	defer cancel()
	session, err := client.Connect(limit, transport, nil)
	if err != nil {
		return nil, err
	}
	h.clients[in.Client] = session
	return struct{}{}, nil
}

// listTools returns each advertised tool's description and input schema.
func listTools(ctx context.Context, h *harness, in struct {
	Client string `json:"client"`
},
) (any, error) {
	session := h.clients[in.Client]
	if session == nil {
		return nil, fmt.Errorf("unknown MCP client %q", in.Client)
	}
	limit, cancel := context.WithTimeout(ctx, mcpRequestTimeout)
	defer cancel()
	tools, err := session.ListTools(limit, nil)
	if err != nil {
		return nil, err
	}
	advertised := make(map[string]any, len(tools.Tools))
	for _, tool := range tools.Tools {
		advertised[tool.Name] = map[string]any{"description": tool.Description, "input_schema": tool.InputSchema}
	}
	return advertised, nil
}

// toolRequest is a public MCP tool call on a named connection.
type toolRequest struct {
	Client        string         `json:"client"`
	Tool          string         `json:"tool"`
	Arguments     map[string]any `json:"arguments"`
	ProgressToken string         `json:"progress_token"`
}

// callMCP observes one tool reply without interpreting its application status.
func callMCP(ctx context.Context, h *harness, in toolRequest) (any, error) {
	session := h.clients[in.Client]
	if session == nil {
		return nil, fmt.Errorf("unknown MCP client %q", in.Client)
	}
	limit, cancel := context.WithTimeout(ctx, mcpRequestTimeout)
	defer cancel()
	return invokeTool(limit, session, in)
}

// checkMCP retries observable tool state using the case's exact expectation.
func checkMCP(ctx context.Context, h *harness, in struct {
	toolRequest
	Expected json.RawMessage `json:"expected"`
},
) (any, error) {
	actual, err := callMCP(ctx, h, in.toolRequest)
	if err != nil {
		return nil, err
	}
	expected, err := itestkit.DecodeExpectedJSON(in.Expected)
	if err != nil {
		return nil, err
	}
	return actual, itestkit.MatchExpectedJSON(expected, actual, itestkit.MatchModeExact)
}

// invokeTool checks that text-only clients observe the same payload as structured clients.
func invokeTool(ctx context.Context, session *mcp.ClientSession, in toolRequest) (any, error) {
	//nolint:exhaustruct_v5 // Leave unrelated optional SDK request metadata at its defaults.
	params := &mcp.CallToolParams{Name: in.Tool, Arguments: in.Arguments}
	if in.ProgressToken != "" {
		params.SetProgressToken(in.ProgressToken)
	}
	result, err := session.CallTool(ctx, params)
	if err != nil {
		return nil, err
	}
	if len(result.Content) != 1 {
		return nil, fmt.Errorf("%s: expected one text content block, got %d blocks", in.Tool, len(result.Content))
	}
	message, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		return nil, fmt.Errorf("%s: unexpected MCP content type %T", in.Tool, result.Content[0])
	}
	var payload map[string]any
	if err := jsonv2.Unmarshal([]byte(message.Text), &payload); err != nil {
		return nil, fmt.Errorf("%s: text content was not a JSON object: %w", in.Tool, err)
	}
	if err := itestkit.MatchExpectedJSON(result.StructuredContent, payload, itestkit.MatchModeExact); err != nil {
		return nil, fmt.Errorf("%s: MCP text and structured payload differ: %w", in.Tool, err)
	}
	return map[string]any{"is_error": result.IsError, "structured": result.StructuredContent}, nil
}

// callResult holds the two ways an asynchronous MCP call can finish.
type callResult struct {
	reply      any
	err        error
	finishedAt time.Time
}

// beginMCP starts a call that can overlap fixture synchronization and daemon shutdown.
func beginMCP(_ context.Context, h *harness, in toolRequest) (any, error) {
	session := h.clients[in.Client]
	if session == nil || h.pending[in.Client] != nil {
		return nil, fmt.Errorf("cannot start pending call on %q", in.Client)
	}
	if h.pending == nil {
		h.pending = make(map[string]<-chan callResult)
	}
	done := make(chan callResult, 1)
	h.pending[in.Client] = done
	go func() {
		// Only case cleanup cancels this client context; Join supplies the observation deadline.
		reply, err := invokeTool(h.t.Context(), session, in)
		done <- callResult{reply: reply, err: err, finishedAt: time.Now()}
	}()
	return struct{}{}, nil
}

// joinMCP observes a pending call, allowing cancellation to surface as a transport or tool error.
func joinMCP(ctx context.Context, h *harness, in struct {
	Client string `json:"client"`
},
) (any, error) {
	done := h.pending[in.Client]
	if done == nil {
		return nil, fmt.Errorf("no pending call on %q", in.Client)
	}
	if h.shutdownAt.IsZero() {
		return nil, errors.New("shutdown has not started")
	}
	deadline := h.shutdownAt.Add(fixtureTimeout)
	limit, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	select {
	case result := <-done:
		delete(h.pending, in.Client)
		if result.finishedAt.Before(h.shutdownAt) || !result.finishedAt.Before(deadline) {
			return nil, errors.New("pending MCP call completed outside the shutdown window")
		}
		if errors.Is(result.err, context.DeadlineExceeded) || h.t.Context().Err() != nil {
			return nil, fmt.Errorf("pending MCP call did not complete independently of the test deadline: %w",
				errors.Join(result.err, h.t.Context().Err()))
		}
		failed := result.err != nil || result.reply.(map[string]any)["is_error"] == true
		return map[string]any{"failed": failed}, nil
	case <-limit.Done():
		return nil, fmt.Errorf("pending MCP call did not return: %w", limit.Err())
	}
}
