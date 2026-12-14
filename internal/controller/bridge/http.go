package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	daemonmcp "github.com/n-r-w/subfleet/internal/controller/mcp"
)

const (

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

// session is the HTTP routing metadata returned by the initialize exchange.
type session struct {
	id      string
	version string
}

// upstream sends JSON-RPC frames over the daemon's Streamable HTTP transport.
type upstream struct {
	client    *http.Client
	endpoint  *url.URL
	setupErr  error
	sessionID mo.Option[string]
}

// newUpstream prepares a direct HTTP client without following redirects or using an environment proxy.
func newUpstream(options Options) upstream {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: rejectRedirect,
		Jar:           nil,
		Timeout:       0,
	}
	endpoint, err := parseEndpoint(options.Endpoint)
	return upstream{
		client:    client,
		endpoint:  endpoint,
		setupErr:  err,
		sessionID: options.SessionID,
	}
}

// rejectRedirect keeps the MCP endpoint fixed for the lifetime of the bridge.
func rejectRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// parseEndpoint appends the internal route to a loopback daemon origin.
func parseEndpoint(value string) (*url.URL, error) {
	if strings.TrimSpace(value) == "" {
		return nil, errors.New("daemon MCP listener URL is empty")
	}
	target, err := url.Parse(value)
	if err != nil {
		// The parser's underlying cause describes what is invalid without quoting the whole URL.
		if invalid, ok := errors.AsType[*url.Error](err); ok {
			err = invalid.Err
		}
		return nil, fmt.Errorf("invalid daemon MCP listener URL: %w", err)
	}
	const localhost = "localhost"
	host := target.Hostname()
	if (target.Scheme != "http" && target.Scheme != "https") ||
		(!strings.EqualFold(host, localhost) && !net.ParseIP(host).IsLoopback()) ||
		target.User != nil || target.Fragment != "" {
		return nil, errors.New("daemon MCP listener URL must be a loopback HTTP(S) URL without user info or fragment")
	}
	if target.RawQuery != "" || target.ForceQuery || (target.Path != "" && target.Path != "/") || target.RawPath != "" {
		return nil, errors.New("use the daemon base URL without a path or query")
	}
	target.Path = daemonmcp.Path
	return target, nil
}

// request sends one HTTP operation with the bridge's bound identity and negotiated metadata.
func (u upstream) request(ctx context.Context, method string, state session, body []byte) (*http.Response, error) {
	if u.setupErr != nil {
		return nil, u.setupErr
	}
	req, err := http.NewRequestWithContext(ctx, method, u.endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create MCP %s request: %w", method, err)
	}
	req.Header.Set(daemonmcp.AuthorizationHeader, daemonmcp.BridgeMarker)
	if id, delegated := u.sessionID.Get(); delegated {
		req.Header.Set(daemonmcp.DelegatedSessionHeader, id)
	}
	for key, value := range map[string]string{
		sessionHeader: state.id, versionHeader: state.version,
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
	resp, err := u.client.Do(req)
	if err != nil {
		if failed, ok := errors.AsType[*url.Error](err); ok {
			err = failed.Err
		}
		return nil, fmt.Errorf("MCP %s to %s: %w", method, u.endpoint.Host, err)
	}
	return resp, nil
}

// post forwards a host frame and consumes the HTTP reply in its advertised framing.
func (u upstream) post(
	ctx context.Context, state session, msg jsonrpc.Message, write func(jsonrpc.Message) error,
) (*jsonrpc.Response, session, error) {
	body, err := jsonrpc.EncodeMessage(msg)
	if err != nil {
		return nil, state, fmt.Errorf("encode MCP POST: %w", err)
	}
	resp, err := u.request(ctx, http.MethodPost, state, body)
	if err != nil {
		return nil, state, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 || resp.StatusCode < 200 {
		return nil, state, httpFailure(http.MethodPost, resp)
	}
	if id := resp.Header.Get(sessionHeader); id != "" {
		if state.id != "" && state.id != id {
			return nil, state, errors.New("MCP POST changed the negotiated session ID")
		}
		state.id = id
	}
	request, _ := msg.(*jsonrpc.Request)
	if request == nil || !request.IsCall() {
		if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
			return nil, state, nil
		}
		return nil, state, fmt.Errorf(
			"MCP POST expected notification or response acknowledgement: HTTP %s",
			resp.Status,
		)
	}
	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil, state, fmt.Errorf("MCP POST accepted a call without a reply: HTTP %s", resp.Status)
	}
	response, err := readCallReply(resp, request.ID, write)
	return response, state, err
}

// readCallReply matches a JSON or SSE reply to the request ID that opened the POST.
func readCallReply(resp *http.Response, id jsonrpc.ID, write func(jsonrpc.Message) error) (*jsonrpc.Response, error) {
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
			if writeErr := write(msg); writeErr != nil {
				return nil, writeErr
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

// openStream validates GET headers and returns the admitted stream, or nil when GET is unsupported.
func (u upstream) openStream(ctx context.Context, state session) (io.ReadCloser, error) {
	resp, err := u.request(ctx, http.MethodGet, state, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		if media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); media == sseMediaType {
			return resp.Body, nil
		}
		err = fmt.Errorf("MCP GET returned unsupported content type %q", resp.Header.Get("Content-Type"))
	} else if resp.StatusCode != http.StatusMethodNotAllowed {
		err = httpFailure(http.MethodGet, resp)
	}
	return nil, errors.Join(err, resp.Body.Close())
}

// close ends a stateful upstream connection without taking down the daemon.
func (u upstream) close(ctx context.Context, state session) error {
	if state.id == "" {
		return nil
	}
	resp, err := u.request(ctx, http.MethodDelete, state, nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotFound ||
		(resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return httpFailure(http.MethodDelete, resp)
}

// errUnknownSession reports a daemon rejection confirming a stateful Mcp-Session-Id is unknown before dispatch.
var errUnknownSession = errors.New("unknown upstream MCP session")

// unknownSessionError preserves the HTTP failure text while marking a confirmed unknown transport session.
type unknownSessionError struct {
	cause error
}

// Error returns the underlying HTTP failure description.
func (e unknownSessionError) Error() string { return e.cause.Error() }

// Unwrap exposes both the underlying HTTP failure and the unknown-session sentinel.
func (e unknownSessionError) Unwrap() []error { return []error{e.cause, errUnknownSession} }

// httpFailure keeps the status and the daemon's explanation without printing the request body.
func httpFailure(method string, response *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
	cause := fmt.Errorf("MCP %s: HTTP %s", method, response.Status)
	text := strings.TrimSpace(string(body))
	if text != "" {
		cause = fmt.Errorf("%w: %s", cause, text)
	}
	if err == nil && response.StatusCode == http.StatusNotFound && text == unknownSessionMessage {
		if media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type")); media == plainTextMediaType {
			return unknownSessionError{cause: cause}
		}
	}
	return errors.Join(cause, err)
}
