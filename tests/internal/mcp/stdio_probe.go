//go:build integration

package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os/exec"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// stdioProbe observes a real bridge process and the daemon's HTTP session through a private forwarding listener.
type stdioProbe struct {
	// command is the underlying subprocess transport being wrapped.
	command *mcp.CommandTransport
	// conn retains the live transport connection so tests can close stdin directly.
	conn mcp.Connection
	// endpoint is the real daemon base URL targeted after disconnect.
	endpoint string
	// session captures the first Mcp-Session-Id header returned by the daemon.
	session chan string
}

var _ mcp.Transport = (*stdioProbe)(nil)

// startStdioProbe attaches an HTTP observer without changing daemon requests or responses.
func startStdioProbe(t *testing.T, endpoint string) (*stdioProbe, string, error) {
	t.Helper()
	target, err := url.Parse(endpoint)
	if err != nil {
		return nil, "", err
	}
	probe := &stdioProbe{
		command:  nil,
		conn:     nil,
		endpoint: endpoint,
		session:  make(chan string, 1),
	}
	//nolint:exhaustruct_v5 // The standard reverse proxy defaults apply to all other behavior.
	proxy := &httputil.ReverseProxy{
		Rewrite: func(req *httputil.ProxyRequest) { req.SetURL(target) },
		ModifyResponse: func(resp *http.Response) error {
			if id := resp.Header.Get(SessionHeader); id != "" {
				select {
				case probe.session <- id:
				default:
				}
			}
			return nil
		},
	}
	server := httptest.NewServer(proxy)
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})
	return probe, server.URL, nil
}

// Connect retains the SDK's raw process transport so the fixture can close stdin directly.
func (p *stdioProbe) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := p.command.Connect(ctx)
	p.conn = conn
	return conn, err
}

// DisconnectStdio closes the process input without asking the SDK to cancel a tool call first.
func (h *Clients) DisconnectStdio(ctx context.Context, in JoinRequest) (any, error) {
	probe := h.stdioProbe[in.Client]
	client := h.clients[in.Client]
	if probe == nil || client == nil || h.pending[in.Client].done == nil {
		return nil, fmt.Errorf("client %q has no observed process with an outstanding call", in.Client)
	}
	version := client.InitializeResult().ProtocolVersion
	start := time.Now()
	closeErr := probe.conn.Close()
	if time.Since(start) >= probe.command.TerminateDuration {
		return nil, fmt.Errorf("bridge did not exit before the SDK signal deadline: %w", closeErr)
	}
	if _, ok := errors.AsType[*exec.ExitError](closeErr); closeErr != nil && !ok {
		return nil, closeErr
	}
	state := probe.command.Command.ProcessState
	if state == nil {
		return nil, errors.New("stdio bridge was not reaped")
	}
	delete(h.pending, in.Client)
	delete(h.stdioProbe, in.Client)
	defer func() { _ = client.Close() }()
	delete(h.clients, in.Client)
	status, err := probe.sessionStatus(ctx, version)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"exit_code":      state.ExitCode(),
		"session_status": status,
	}, nil
}

// sessionStatus probes the original ID at the actual daemon rather than the forwarding listener.
func (p *stdioProbe) sessionStatus(ctx context.Context, version string) (int, error) {
	limit, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	var sessionID string
	select {
	case sessionID = <-p.session:
	case <-limit.Done():
		return 0, fmt.Errorf("no observed daemon session: %w", limit.Err())
	}
	request, err := http.NewRequestWithContext(limit, http.MethodGet, p.endpoint+"/mcp", nil)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Authorization", "Bearer subfleet-bridge")
	request.Header.Set(SessionHeader, sessionID)
	request.Header.Set("Mcp-Protocol-Version", version)
	request.Header.Set("Accept", "text/event-stream")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, err
	}
	return response.StatusCode, response.Body.Close()
}
