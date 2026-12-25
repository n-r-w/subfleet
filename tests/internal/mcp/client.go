//go:build integration

// Package mcp observes the daemon through the MCP SDK.
package mcp

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/tests/internal/harness"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/n-r-w/itestkit/v2"
)

// Clients owns one case's SDK sessions, progress queues, and asynchronous calls.
type Clients struct {
	// t provides context cancellation and test cleanup hooks for launched probes.
	t *testing.T
	// clients maps logical client names to connected MCP SDK sessions.
	clients map[string]*mcp.ClientSession
	// progress buffers incoming progress notifications keyed by client name.
	progress map[string]chan mcp.ProgressNotificationParams
	// pending tracks in-flight asynchronous tool calls keyed by client name.
	pending map[string]pendingCall
	// stdioProbe stores HTTP forwarding probes for clients observing disconnect behavior.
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

// SessionHeader identifies a negotiated streamable HTTP session.
const SessionHeader = "Mcp-Session-Id"

// mcpRequestTimeout bounds individual operations without timing out the SDK's live SSE stream.
const mcpRequestTimeout = 2 * harness.Timeout

// List returns the input constraints for each advertised tool without its help text.
func (h *Clients) List(ctx context.Context, in struct {
	Client string `json:"client"`
},
) (any, error) {
	tools, err := h.listTools(ctx, in.Client)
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

// ListToolAnnotations returns the advertised behavior hints keyed by tool name.
func (h *Clients) ListToolAnnotations(ctx context.Context, in struct {
	// Client names the connected MCP session to inspect.
	Client string `json:"client"`
},
) (any, error) {
	tools, err := h.listTools(ctx, in.Client)
	if err != nil {
		return nil, err
	}
	annotations := make(map[string]*mcp.ToolAnnotations, len(tools.Tools))
	for _, tool := range tools.Tools {
		if _, duplicate := annotations[tool.Name]; duplicate {
			return nil, fmt.Errorf("duplicate MCP tool %q", tool.Name)
		}
		annotations[tool.Name] = tool.Annotations
	}
	return annotations, nil
}

// listTools requests the tool catalog on a connected session.
func (h *Clients) listTools(ctx context.Context, client string) (*mcp.ListToolsResult, error) {
	session := h.clients[client]
	if session == nil {
		return nil, fmt.Errorf("unknown MCP client %q", client)
	}
	limit, cancel := context.WithTimeout(ctx, mcpRequestTimeout)
	defer cancel()
	return session.ListTools(limit, nil)
}

// toolRequest is a public MCP tool call on a named connection.
type toolRequest struct {
	// Client names the connected MCP session to invoke.
	Client string `json:"client"`
	// Tool is the MCP tool name to call.
	Tool string `json:"tool"`
	// Arguments supplies the JSON object passed as tool parameters.
	Arguments map[string]any `json:"arguments"`
	// ProgressToken enables progress notifications when non-empty.
	ProgressToken string `json:"progress_token"`
	// ProtocolError returns JSON-RPC protocol errors as structured results instead of failing.
	ProtocolError bool `json:"protocol_error"`
	// Private lists fixture values that a tool error must not disclose.
	Private []string `json:"private"`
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

// checkDisclosure rejects fixture data in public errors independently of advice wording.
func checkDisclosure(message string, private []string) error {
	for _, value := range private {
		if strings.Contains(message, value) {
			return errors.New("MCP error disclosed private data")
		}
	}
	return nil
}

// invokeTool checks that text-only clients observe the same payload as structured clients.
func invokeTool(ctx context.Context, session *mcp.ClientSession, in toolRequest) (any, error) {
	//nolint:exhaustruct_v5 // Leave unrelated optional SDK request metadata at its defaults.
	params := &mcp.CallToolParams{Name: in.Tool, Arguments: in.Arguments}
	if in.ProgressToken != "" {
		params.SetProgressToken(in.ProgressToken)
	}
	result, err := session.CallTool(ctx, params)
	if rpc, ok := errors.AsType[*jsonrpc.Error](err); ok && in.ProtocolError {
		if len(rpc.Data) != 0 {
			return nil, errors.New("unexpected protocol error details")
		}
		return map[string]any{"code": rpc.Code, "message": rpc.Message}, checkDisclosure(rpc.Message, in.Private)
	}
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
		if err := checkDisclosure(detail, in.Private); err != nil {
			return nil, err
		}
	}
	return map[string]any{"is_error": result.IsError, "structured": payload}, nil
}

// callResult holds the two ways an asynchronous MCP call can finish.
type callResult struct {
	// reply is the normalized tool response when err is nil.
	reply any
	// err is the transport or validation error if the call failed.
	err error
	// finishedAt records completion time for shutdown-window assertions.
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
	// Client identifies the logical MCP connection owning the pending call.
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
