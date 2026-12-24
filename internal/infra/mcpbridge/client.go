// Package mcpbridge implements the Streamable HTTP MCP upstream client for the stdio bridge.
package mcpbridge

import (
	"bytes"
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/infra/loopbackhttp"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	bridgeuc "github.com/n-r-w/subfleet/internal/usecase/bridge"
)

const (
	// initializeMethod negotiates a session and protocol version with the daemon.
	initializeMethod = "initialize"

	// cancelMethod notifies the daemon that a host has abandoned an RPC.
	cancelMethod = "notifications/cancelled" //nolint:misspell // MCP defines this spelling.

	// sessionHeader addresses a negotiated upstream session.
	sessionHeader = "Mcp-Session-Id"

	// versionHeader carries the protocol selected in the initialize reply.
	versionHeader = "Mcp-Protocol-Version"

	// jsonMediaType, sseMediaType, and plainTextMediaType are the Streamable HTTP response framings.
	jsonMediaType      = "application/json"
	sseMediaType       = "text/event-stream"
	plainTextMediaType = "text/plain"

	// unknownSessionMessage is the daemon's plain-text rejection when a stateful Mcp-Session-Id is unknown.
	unknownSessionMessage = "session not found"

	// postAccept advertises support for both response framings.
	postAccept = jsonMediaType + ", " + sseMediaType

	// maxErrorBody bounds diagnostics from a failed HTTP request.
	maxErrorBody = 64 << 10
)

// Options configures the daemon MCP endpoint and bridge identity headers.
type Options struct {
	Endpoint       string            // Endpoint is the daemon loopback origin URL.
	SessionID      mo.Option[string] // SessionID is the optional delegated global session identifier.
	ManagedProof   mo.Option[string] // ManagedProof authenticates a managed bridge handle.
	ManagedByHooks bool              // ManagedByHooks reports whether lifecycle hooks manage discovery.
}

// Client sends JSON-RPC frames over the daemon's Streamable HTTP MCP transport.
type Client struct {
	client         *http.Client
	endpoint       *url.URL          // endpoint is the validated daemon MCP URL.
	setupErr       error             // setupErr stores any lazy endpoint validation failure.
	sessionID      mo.Option[string] // sessionID is the optional delegated global session identifier.
	managedProof   mo.Option[string] // managedProof authenticates a managed bridge handle.
	managedByHooks bool              // managedByHooks marks hook-managed discovery headers.
}

var _ bridgeuc.Upstream = (*Client)(nil)

// New constructs a direct, redirect-rejecting Streamable HTTP MCP client with bounded idle pooling
// and no response header timeout.
func New(options Options) *Client {
	client := loopbackhttp.NewClient(loopbackhttp.ClientOptions{
		Timeout:               0,
		ResponseHeaderTimeout: 0,
		IdleConnTimeout:       loopbackhttp.DaemonIdleConnTimeout,
	})
	endpoint, err := parseEndpoint(options.Endpoint)
	return &Client{
		client:         client,
		endpoint:       endpoint,
		setupErr:       err,
		sessionID:      options.SessionID,
		managedProof:   options.ManagedProof,
		managedByHooks: options.ManagedByHooks,
	}
}

// parseEndpoint validates a loopback daemon origin and appends the private MCP route.
func parseEndpoint(value string) (*url.URL, error) {
	target, err := loopbackhttp.ParseEndpoint(value)
	if err != nil {
		return nil, err
	}
	target.Path = mcpwire.Path
	return target, nil
}

// Post forwards a host frame and consumes the HTTP reply in its advertised framing.
func (c *Client) Post(
	ctx context.Context,
	session bridgeuc.Session,
	frame bridgeuc.Frame,
	emit func(context.Context, bridgeuc.Frame) error,
) (bridgeuc.PostResult, error) {
	body, err := encodePostFrame(frame)
	if err != nil {
		return emptyPostResult(session.ID), err
	}
	resp, err := c.request(ctx, http.MethodPost, session, body)
	if err != nil {
		return emptyPostResult(session.ID), err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusMultipleChoices || resp.StatusCode < http.StatusOK {
		return emptyPostResult(session.ID), httpFailure(http.MethodPost, resp)
	}
	sessionID, err := resolveSessionID(session.ID, resp.Header.Get(sessionHeader))
	if err != nil {
		return emptyPostResult(session.ID), err
	}
	return readPostResult(ctx, resp, sessionID, frame, emit)
}

// encodePostFrame converts and serializes a bridge Frame into a JSON-RPC POST payload.
func encodePostFrame(frame bridgeuc.Frame) ([]byte, error) {
	msg, err := toJSONRPCMessage(frame)
	if err != nil {
		return nil, fmt.Errorf("encode MCP POST: %w", err)
	}
	body, err := jsonrpc.EncodeMessage(msg)
	if err != nil {
		return nil, fmt.Errorf("encode MCP POST: %w", err)
	}
	return body, nil
}

// resolveSessionID validates that a response Mcp-Session-Id header does not silently switch sessions.
func resolveSessionID(current, header string) (string, error) {
	if header == "" {
		return current, nil
	}
	if current != "" && current != header {
		return "", errors.New("MCP POST changed the negotiated session ID")
	}
	return header, nil
}

// readPostResult validates the HTTP status and decodes the call response or notification acknowledgement.
func readPostResult(
	ctx context.Context,
	resp *http.Response,
	sessionID string,
	frame bridgeuc.Frame,
	emit func(context.Context, bridgeuc.Frame) error,
) (bridgeuc.PostResult, error) {
	accepted := resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent
	if frame.Kind != bridgeuc.FrameCall {
		if accepted {
			return emptyPostResult(sessionID), nil
		}
		return emptyPostResult(sessionID), fmt.Errorf(
			"MCP POST expected notification or response acknowledgement: HTTP %s",
			resp.Status,
		)
	}
	if accepted {
		return emptyPostResult(sessionID), fmt.Errorf("MCP POST accepted a call without a reply: HTTP %s", resp.Status)
	}
	reqID, err := toJSONRPCID(frame.ID)
	if err != nil {
		return emptyPostResult(sessionID), err
	}
	response, err := readCallReply(ctx, resp, reqID, emit)
	if err != nil {
		return emptyPostResult(sessionID), err
	}
	result := toPostResult(sessionID, response)
	if frame.Method == initializeMethod && response.Error == nil {
		version, versionErr := extractProtocolVersion(response.Result)
		if versionErr != nil {
			return emptyPostResult(sessionID), versionErr
		}
		result.ProtocolVersion = version
	}
	return result, nil
}

// OpenStream validates GET headers and returns the admitted SSE stream, or nil when GET is unsupported.
func (c *Client) OpenStream(ctx context.Context, session bridgeuc.Session) (bridgeuc.Stream, error) {
	resp, err := c.request(ctx, http.MethodGet, session, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		if media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); media == sseMediaType {
			return newSSEStream(resp.Body), nil
		}
		err = fmt.Errorf("MCP GET returned unsupported content type %q", resp.Header.Get("Content-Type"))
	} else if resp.StatusCode != http.StatusMethodNotAllowed {
		err = httpFailure(http.MethodGet, resp)
	}
	return nil, errors.Join(err, resp.Body.Close())
}

// CancelCall posts a protocol cancellation notification without rewriting the abandoned request ID.
func (c *Client) CancelCall(ctx context.Context, session bridgeuc.Session, id bridgeuc.CallID) error {
	var rawID any
	if id.IsSet {
		if id.IsString {
			rawID = id.Str
		} else {
			rawID = id.Num
		}
	}
	params, err := jsonv2.Marshal(mcp.CancelledParams{Meta: nil, Reason: "", RequestID: rawID})
	if err != nil {
		return fmt.Errorf("encode abandoned MCP request ID: %w", err)
	}
	frame := bridgeuc.Frame{
		Kind:   bridgeuc.FrameNotification,
		ID:     bridgeuc.CallID{},
		Method: cancelMethod,
		Params: params,
		Result: nil,
		RPC:    mo.None[bridgeuc.RPCError](),
	}
	_, err = c.Post(ctx, session, frame, nil)
	return err
}

// DeleteSession ends a stateful upstream connection without taking down the daemon.
func (c *Client) DeleteSession(ctx context.Context, session bridgeuc.Session) error {
	if session.ID == "" {
		return nil
	}
	resp, err := c.request(ctx, http.MethodDelete, session, nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotFound ||
		(resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices) {
		return nil
	}
	return httpFailure(http.MethodDelete, resp)
}

// CloseIdleConnections releases idle HTTP connections owned by the client.
func (c *Client) CloseIdleConnections() {
	c.client.CloseIdleConnections()
}

// request sends one HTTP operation with the bridge's bound identity and negotiated metadata.
func (c *Client) request(
	ctx context.Context,
	method string,
	session bridgeuc.Session,
	body []byte,
) (*http.Response, error) {
	if c.setupErr != nil {
		return nil, c.setupErr
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create MCP %s request: %w", method, err)
	}
	req.Header.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
	if id, delegated := c.sessionID.Get(); delegated {
		req.Header.Set(mcpwire.DelegatedSessionHeader, id)
	}
	if proof, managed := c.managedProof.Get(); managed {
		req.Header.Set(mcpwire.ManagedProofHeader, proof)
	} else if c.managedByHooks {
		req.Header.Set(mcpwire.ManagedByHooksHeader, mcpwire.ManagedByHooksValue)
	}
	for key, value := range map[string]string{
		sessionHeader: session.ID, versionHeader: session.Version,
	} {
		if value != "" {
			req.Header.Set(key, value)
		}
	}
	switch method {
	case http.MethodPost:
		req.Header.Set("Content-Type", jsonMediaType)
		req.Header.Set("Accept", postAccept)
	case http.MethodGet:
		req.Header.Set("Accept", sseMediaType)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("MCP %s to %s: %w", method, c.endpoint.Host, err)
	}
	return resp, nil
}

// readCallReply matches a JSON or SSE reply to the request ID that opened the POST.
func readCallReply(
	ctx context.Context,
	resp *http.Response,
	id jsonrpc.ID,
	emit func(context.Context, bridgeuc.Frame) error,
) (*jsonrpc.Response, error) {
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch media {
	case jsonMediaType:
		msg, err := readJSON(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("read MCP POST JSON reply: %w", err)
		}
		return matchResponse(id, msg)
	case sseMediaType:
		for msg, err := range streamMessages(resp.Body) {
			if err != nil {
				return nil, fmt.Errorf("read MCP POST stream: %w", err)
			}
			if _, ok := msg.(*jsonrpc.Response); ok {
				return matchResponse(id, msg)
			}
			frame, convErr := toFrame(msg)
			if convErr != nil {
				return nil, convErr
			}
			if emit != nil {
				if writeErr := emit(ctx, frame); writeErr != nil {
					return nil, writeErr
				}
			}
		}
		return nil, fmt.Errorf("MCP POST stream ended before a reply: %w", io.EOF)
	default:
		return nil, fmt.Errorf("MCP POST returned unsupported content type %q", resp.Header.Get("Content-Type"))
	}
}

// matchResponse rejects a response that cannot satisfy the call on this HTTP request.
func matchResponse(id jsonrpc.ID, msg jsonrpc.Message) (*jsonrpc.Response, error) {
	response, ok := msg.(*jsonrpc.Response)
	if !ok || response.ID != id {
		return nil, errors.New("MCP POST returned a mismatched JSON-RPC response ID")
	}
	return response, nil
}

// readJSON decodes a bounded single JSON-RPC HTTP response.
func readJSON(body io.Reader) (jsonrpc.Message, error) {
	data, err := io.ReadAll(io.LimitReader(body, mcp.DefaultMaxLineLength+1))
	if err != nil {
		return nil, err
	}
	if len(data) > mcp.DefaultMaxLineLength {
		return nil, errors.New("MCP JSON reply exceeds the frame size limit")
	}
	return jsonrpc.DecodeMessage(data)
}

// extractProtocolVersion reads the negotiated protocolVersion from an initialize result payload.
func extractProtocolVersion(raw []byte) (string, error) {
	var result struct {
		Version string `json:"protocolVersion"`
	}
	if err := jsonv2.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	if result.Version == "" {
		return "", errors.New("initialize reply omitted the MCP protocol version")
	}
	return result.Version, nil
}

// emptyPostResult builds a PostResult carrying only the negotiated session ID.
func emptyPostResult(sessionID string) bridgeuc.PostResult {
	return bridgeuc.PostResult{
		SessionID:       sessionID,
		ProtocolVersion: "",
		HasResponse:     false,
		ResponseID:      bridgeuc.CallID{},
		Result:          nil,
		RPCError:        mo.None[bridgeuc.RPCError](),
	}
}

// unknownSessionError preserves the HTTP failure text while marking a confirmed unknown transport session.
type unknownSessionError struct {
	cause error // cause is the underlying HTTP failure description.
}

// Error returns the underlying HTTP failure description.
func (e unknownSessionError) Error() string { return e.cause.Error() }

// Unwrap exposes both the underlying HTTP failure and the unknown-session sentinel.
func (e unknownSessionError) Unwrap() []error { return []error{e.cause, bridgeuc.ErrUnknownSession} }

// httpFailure keeps the status and the daemon's explanation without printing the request body.
func httpFailure(method string, response *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
	cause := fmt.Errorf("MCP %s: HTTP %s", method, response.Status)
	text := string(body)
	if text != "" {
		cause = fmt.Errorf("%w: %s", cause, text)
	}
	if err == nil && response.StatusCode == http.StatusNotFound && strings.TrimSpace(text) == unknownSessionMessage {
		if media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type")); media == plainTextMediaType {
			return unknownSessionError{cause: cause}
		}
	}
	return errors.Join(cause, err)
}
