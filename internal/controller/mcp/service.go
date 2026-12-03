// Package mcp serves the daemon's stateful Streamable HTTP MCP endpoint.
package mcp

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// Path is the daemon's Streamable HTTP endpoint.
	Path = "/mcp"

	// callerHeader selects the initial caller policy for an MCP connection.
	callerHeader = "X-Subfleet-Caller"

	// depthHeader carries the initial nesting depth of an MCP connection.
	depthHeader = "X-Subfleet-Depth"

	// sessionHeader addresses a previously established MCP connection.
	sessionHeader = "Mcp-Session-Id"

	// protocolHeader carries the explicit MCP protocol version for a request.
	protocolHeader = "Mcp-Protocol-Version"

	// unsupportedProtocol is the rejection reason for explicit versions outside the stateful set.
	unsupportedProtocol = "unsupported stateful MCP protocol version"

	// toolInit registers orchestrator initialization.
	toolInit = "init"

	// serverName identifies the MCP implementation to clients.
	serverName = "subfleet"

	// serverVersion identifies the MCP implementation release to clients.
	serverVersion = "0.1.0"

	// initDescription explains how to use the returned credential.
	initDescription = "Call once per conversation to delegate coding tasks to subagents. " +
		"Pass the returned orchestrator_token only to the other tools in this group. Reuse it after reconnecting. " +
		"Use list_subagents to choose a subagent, start to assign a task, and wait to get its answer."

	// shuttingDown is the admission rejection reason once closing starts.
	shuttingDown = "daemon is shutting down"

	// maxRequestBody limits the size of an MCP request.
	maxRequestBody = 1 << 20
)

// Service admits MCP connections, serves tools, and cancels in-flight calls during shutdown.
type Service struct {
	catalog    CatalogUsecase
	delegation DelegationUsecase
	server     *mcp.Server
	transport  *mcp.StreamableHTTPHandler

	mu      sync.Mutex
	closing bool
	calls   map[*context.CancelFunc]struct{}
	drain   sync.WaitGroup
}

// Service is mounted as the daemon's MCP HTTP handler.
var _ http.Handler = (*Service)(nil)

// connection identifies the caller and depth resolved at MCP connection creation.
type connection struct {
	caller string
	depth  int
}

// connectionKey addresses the immutable connection settings in the SDK session context.
type connectionKey struct{}

// initOutput is the public structured result of init.
type initOutput struct {
	Token string `json:"orchestrator_token"`
}

// New registers the initialization tool on a shared stateful server.
func New(catalog CatalogUsecase, delegation DelegationUsecase) *Service {
	//nolint:exhaustruct_v5 // The SDK supplies defaults for optional implementation and server settings.
	server := mcp.NewServer(
		&mcp.Implementation{Name: serverName, Title: serverName, Version: serverVersion},
		&mcp.ServerOptions{
			SupportedProtocolVersions: listStatefulVersions(),
		},
	)
	//nolint:exhaustruct_v5 // Only JSON responses and the body limit differ from the SDK defaults.
	transport := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			JSONResponse: true, MaxRequestBodyBytes: maxRequestBody,
		},
	)
	s := &Service{
		catalog: catalog, delegation: delegation, server: server, transport: transport,
		mu: sync.Mutex{}, closing: false, calls: make(map[*context.CancelFunc]struct{}), drain: sync.WaitGroup{},
	}
	//nolint:exhaustruct_v5 // The SDK derives input and output schemas and defaults optional tool metadata.
	mcp.AddTool(server, &mcp.Tool{Name: toolInit, Description: initDescription}, s.initialize)
	s.registerDiscovery()
	s.registerTurns()
	return s
}

// listStatefulVersions returns the protocol versions the daemon accepts for stateful Streamable HTTP.
func listStatefulVersions() []string {
	return []string{"2025-11-25", "2025-06-18"}
}

// ServeHTTP checks startup caller policy before the request creates an SDK session.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	closing := s.closing
	s.mu.Unlock()
	if closing {
		http.Error(w, shuttingDown, http.StatusServiceUnavailable)
		return
	}
	// The SDK does not reject newer versions uniformly across stateful HTTP methods.
	if version := r.Header.Get(protocolHeader); version != "" && !slices.Contains(listStatefulVersions(), version) {
		http.Error(w, unsupportedProtocol, http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodPost && r.Header.Get(sessionHeader) == "" {
		depth, err := parseDepth(r.Header.Values(depthHeader))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		caller, err := s.catalog.ResolveInitialCaller(strings.TrimSpace(r.Header.Get(callerHeader)))
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), connectionKey{}, connection{caller: caller, depth: depth}))
	}
	s.transport.ServeHTTP(w, r)
}

// parseDepth defaults an omitted depth to zero and accepts only decimal nonnegative integers.
func parseDepth(values []string) (int, error) {
	if len(values) == 0 || (len(values) == 1 && strings.TrimSpace(values[0]) == "") {
		return 0, nil
	}
	if len(values) != 1 || strings.IndexFunc(values[0], func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0, errors.New("X-Subfleet-Depth must be a nonnegative integer")
	}
	depth, err := strconv.Atoi(values[0])
	if err != nil {
		return 0, err
	}
	return depth, nil
}

// initialize runs the durable use case on an admitted session.
func (s *Service) initialize(
	ctx context.Context,
	req *mcp.CallToolRequest,
	_ struct{},
) (*mcp.CallToolResult, initOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return nil, initOutput{}, err
	}
	defer release()
	result, err := s.delegation.Initialize(ctx)
	if err != nil {
		return nil, initOutput{}, err
	}
	return nil, initOutput(result), nil
}

// admitTool tracks one initialized tool call until its handler releases it.
func (s *Service) admitTool(ctx context.Context, req *mcp.CallToolRequest) (context.Context, func(), error) {
	if _, ok := ctx.Value(connectionKey{}).(connection); !ok || req.Session.InitializeParams() == nil {
		return nil, nil, errors.New("MCP connection is not initialized")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, nil, errors.New(shuttingDown)
	}
	ctx, cancel := context.WithCancel(ctx)
	s.calls[&cancel] = struct{}{}
	s.drain.Add(1)
	return ctx, func() {
		cancel()
		s.mu.Lock()
		delete(s.calls, &cancel)
		s.drain.Done()
		s.mu.Unlock()
	}, nil
}

// BeginShutdown stops admitting requests and cancels all active tool calls.
func (s *Service) BeginShutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closing = true
	for cancel := range s.calls {
		(*cancel)()
	}
}

// CloseSessions closes the SDK sessions visible when the sweep starts.
func (s *Service) CloseSessions() error {
	var result error
	for session := range s.server.Sessions() {
		result = errors.Join(result, session.Close())
	}
	return result
}

// Drain waits for all admitted tool calls to leave the controller.
func (s *Service) Drain() {
	s.drain.Wait()
}
