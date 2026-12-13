//go:build integration

// Package mcp observes the daemon through the MCP SDK.
package mcp

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/tests/internal/harness"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/n-r-w/itestkit"
)

// Clients owns one case's SDK sessions, progress queues, and asynchronous calls.
type Clients struct {
	t          *testing.T
	clients    map[string]*mcp.ClientSession
	progress   map[string]chan mcp.ProgressNotificationParams
	pending    map[string]pendingCall
	stdioProbe map[string]*stdioProbe
}

// New creates the client state for a case.
func New(t *testing.T) *Clients {
	return &Clients{
		t:          t,
		clients:    nil,
		progress:   nil,
		pending:    nil,
		stdioProbe: nil,
	}
}

// HasPending reports whether a client call still needs to be observed.
func (h *Clients) HasPending() bool { return len(h.pending) != 0 }

// Close releases SDK sessions after observation or before restarting the daemon.
func (h *Clients) Close() {
	for _, client := range h.clients {
		_ = client.Close()
	}
	h.clients = nil
	h.stdioProbe = nil
}

// Reset closes the previous sessions and prepares clients for a new daemon run.
func (h *Clients) Reset() {
	h.Close()
	h.clients = make(map[string]*mcp.ClientSession)
	h.progress = make(map[string]chan mcp.ProgressNotificationParams)
}

// ConnectRequest describes the headers sent before and after the SDK handshake.
type ConnectRequest struct {
	Query           string            `json:"query"`
	Client          string            `json:"client"`
	Headers         map[string]string `json:"headers"`
	SessionHeaders  map[string]string `json:"session_headers"`
	ObserveProgress bool              `json:"observe_progress"`
}

// mcpTransport supplies per-connection fixture headers at the appropriate protocol boundary.
type mcpTransport struct{ ConnectRequest }

// RoundTrip supplies the requested headers without mutating SDK-owned requests.
func (tr mcpTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	headers := tr.Headers
	if req.Header.Get(SessionHeader) != "" && tr.SessionHeaders != nil {
		headers = tr.SessionHeaders
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	return http.DefaultTransport.RoundTrip(req)
}

// SessionHeader identifies a negotiated streamable HTTP session.
const SessionHeader = "Mcp-Session-Id"

// mcpRequestTimeout bounds individual operations without timing out the SDK's live SSE stream.
const mcpRequestTimeout = 2 * harness.Timeout

// Connect negotiates a named SDK client against the current daemon run.
func (h *Clients) Connect(ctx context.Context, endpoint string, in ConnectRequest) (any, error) {
	if endpoint == "" || in.Client == "" || h.clients[in.Client] != nil {
		return nil, fmt.Errorf("cannot connect MCP client %q", in.Client)
	}
	//nolint:exhaustruct_v5 // The SDK defaults the remaining client identity metadata and transport settings.
	client := mcp.NewClient(&mcp.Implementation{Name: "runtime-tests", Version: "1"}, h.progressOptions(in))
	//nolint:exhaustruct_v5 // Use the SDK defaults for stream negotiation and retries.
	transport := &mcp.StreamableClientTransport{Endpoint: endpoint + "/mcp?" + in.Query, HTTPClient: &http.Client{
		Transport:     mcpTransport{ConnectRequest: in},
		CheckRedirect: nil,
		Jar:           nil,
		Timeout:       0,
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

// List returns the input constraints for each advertised tool without its help text.
func (h *Clients) List(ctx context.Context, in struct {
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
		if _, duplicate := advertised[tool.Name]; duplicate {
			return nil, fmt.Errorf("duplicate MCP tool %q", tool.Name)
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: unexpected input schema %T", tool.Name, tool.InputSchema)
		}
		delete(schema, "description")
		// Strip annotations on each argument, not the argument named description.
		properties, _ := schema["properties"].(map[string]any)
		for _, value := range properties {
			property, _ := value.(map[string]any)
			delete(property, "description")
		}
		advertised[tool.Name] = schema
	}
	return advertised, nil
}

// toolRequest is a public MCP tool call on a named connection.
type toolRequest struct {
	Client        string         `json:"client"`
	Tool          string         `json:"tool"`
	Arguments     map[string]any `json:"arguments"`
	ProgressToken string         `json:"progress_token"`
	Private       []string       `json:"private"` // Fixture data that a tool error must not disclose.
}

// Call observes one tool reply without interpreting its application status.
func (h *Clients) Call(ctx context.Context, in toolRequest) (any, error) {
	session := h.clients[in.Client]
	if session == nil {
		return nil, fmt.Errorf("unknown MCP client %q", in.Client)
	}
	limit, cancel := context.WithTimeout(ctx, mcpRequestTimeout)
	defer cancel()
	return invokeTool(limit, session, in)
}

// Check retries observable tool state using the case's exact expectation.
func (h *Clients) Check(ctx context.Context, in struct {
	toolRequest
	Expected jsontext.Value `json:"expected"`
},
) (any, error) {
	actual, err := h.Call(ctx, in.toolRequest)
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
	// SDK structured content preserves numbers; decode the text the same way for comparison.
	wire, err := itestkit.DecodeExpectedJSON([]byte(message.Text))
	if err != nil {
		return nil, fmt.Errorf("%s: invalid JSON text: %w", in.Tool, err)
	}
	var payload map[string]any
	if err := jsonv2.Unmarshal([]byte(message.Text), &payload); err != nil {
		return nil, fmt.Errorf("%s: text content was not a JSON object: %w", in.Tool, err)
	}
	if err := itestkit.MatchExpectedJSON(result.StructuredContent, wire, itestkit.MatchModeExact); err != nil {
		return nil, fmt.Errorf("%s: MCP text and structured payload differ: %w", in.Tool, err)
	}
	if result.IsError {
		detail, ok := payload["error"].(string)
		if !ok || len(payload) != 1 || strings.TrimSpace(detail) == "" {
			return nil, fmt.Errorf("%s: expected one nonblank error string", in.Tool)
		}
		for _, private := range in.Private {
			if strings.Contains(detail, private) {
				return nil, fmt.Errorf("%s: tool error disclosed private data", in.Tool)
			}
		}
	}
	return map[string]any{"is_error": result.IsError, "structured": payload}, nil
}

// callResult holds the two ways an asynchronous MCP call can finish.
type callResult struct {
	reply      any
	err        error
	finishedAt time.Time
}

// Begin starts a call that can overlap fixture synchronization and daemon shutdown.
func (h *Clients) Begin(_ context.Context, in toolRequest) (any, error) {
	session := h.clients[in.Client]
	if session == nil || h.pending[in.Client].done != nil {
		return nil, fmt.Errorf("cannot start pending call on %q", in.Client)
	}
	if h.pending == nil {
		h.pending = make(map[string]pendingCall)
	}
	callCtx, cancel := context.WithCancel(h.t.Context())
	done := make(chan callResult, 1)
	h.pending[in.Client] = pendingCall{
		done:   done,
		cancel: cancel,
	}
	go func() {
		defer cancel()
		reply, err := invokeTool(callCtx, session, in)
		done <- callResult{
			reply:      reply,
			err:        err,
			finishedAt: time.Now(),
		}
	}()
	return struct{}{}, nil
}

// JoinRequest names the client whose pending call should finish during shutdown.
type JoinRequest struct {
	Client string `json:"client"`
}

// Join observes a pending call, allowing cancellation to surface as a transport or tool error.
func (h *Clients) Join(ctx context.Context, shutdownAt time.Time, in JoinRequest) (any, error) {
	done := h.pending[in.Client].done
	if done == nil {
		return nil, fmt.Errorf("no pending call on %q", in.Client)
	}
	if shutdownAt.IsZero() {
		return nil, errors.New("shutdown has not started")
	}
	deadline := shutdownAt.Add(harness.Timeout)
	limit, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	select {
	case result := <-done:
		delete(h.pending, in.Client)
		if result.finishedAt.Before(shutdownAt) || !result.finishedAt.Before(deadline) {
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
