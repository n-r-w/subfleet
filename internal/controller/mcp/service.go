// Package mcp serves the daemon's stateful Streamable HTTP MCP endpoint.
package mcp

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
)

const (
	// Path is the daemon's Streamable HTTP endpoint.
	Path = "/mcp"

	// AuthorizationHeader carries the public bridge marker on every request.
	AuthorizationHeader = "Authorization"
	// BridgeMarker prevents accidental use of the internal HTTP transport.
	BridgeMarker = "Bearer subfleet-bridge"
	// DelegatedSessionHeader carries the global session ID for delegated clients.
	DelegatedSessionHeader = "X-Subfleet-Session-Id"
	// ManagedByHooksHeader marks bridge connections whose client manages discovery via lifecycle hooks.
	ManagedByHooksHeader = "X-Subfleet-Managed-By-Hooks"
	// ManagedByHooksValue is the sole accepted value for ManagedByHooksHeader.
	ManagedByHooksValue = "true"

	// protocolHeader carries the explicit MCP protocol version for a request.
	protocolHeader = "Mcp-Protocol-Version"

	// unsupportedProtocol is the rejection reason for explicit versions outside the stateful set.
	unsupportedProtocol = "unsupported stateful MCP protocol version"

	// subagentPrefix identifies delegation tools filtered when subagents are unavailable.
	subagentPrefix = "subagent_"

	// toolInit registers orchestrator initialization.
	toolInit = "init"

	// serverName identifies the MCP implementation to clients.
	serverName = "subfleet"

	// initDescription explains how to use the returned credential and embedded catalogs.
	initDescription = "Call once per conversation to initialize your Subfleet session " +
		"for subagents and standalone workflows. " +
		"Returns orchestrator_token together with the subagents and workflows currently available to you " +
		"(empty arrays when none are available or permitted), so you do not need to call " +
		"subagent_list or workflow_list right after init. " +
		"Pass orchestrator_token to subagent_* tools and standalone workflow_* tools; " +
		"use subagent_start to assign a task, subagent_wait to get its answer, and workflow_activate to run a workflow."

	// shuttingDown is the admission rejection reason once closing starts.
	shuttingDown = "daemon is shutting down"

	// maxRequestBody limits the size of an MCP request.
	maxRequestBody = 1 << 20
)

// Service admits MCP connections, serves tools, and cancels in-flight calls during shutdown.
type Service struct {
	catalog       CatalogUsecase
	orchestrators OrchestratorUsecase
	status        StatusUsecase
	sessions      SessionUsecase
	workflows     WorkflowUsecase
	server        *mcp.Server
	transport     http.Handler

	mu      sync.Mutex
	closing bool
	calls   map[*context.CancelFunc]struct{}
	drain   sync.WaitGroup
}

// Service is mounted as the daemon's MCP HTTP handler.
var _ http.Handler = (*Service)(nil)

// connectionKey addresses the immutable connection settings in the SDK session context.
type connectionKey struct{}

// managedByHooksKey carries whether the bridge requested hiding discovery tools from tools/list.
type managedByHooksKey struct{}

// initInput carries optional workspace context for standalone orchestrator initialization.
type initInput struct {
	//nolint:lll // Struct tag carries the exact MCP parameter description.
	CWD string `json:"cwd,omitempty" jsonschema:"Optional absolute working directory of the caller workspace for standalone sessions."`
}

// initOutput is the public structured result of init.
type initOutput struct {
	Token     string             `json:"orchestrator_token"`
	Subagents []subagentOutput   `json:"subagents"`
	Workflows []definitionOutput `json:"workflows"`
}

// New registers delegation and workflow tools on a shared stateful server.
func New(
	catalog CatalogUsecase,
	orchestrators OrchestratorUsecase,
	status StatusUsecase,
	sessions SessionUsecase,
	workflows WorkflowUsecase,
	serverVersion string,
) *Service {
	//nolint:exhaustruct_v5 // The SDK supplies defaults for optional implementation and server settings.
	server := mcp.NewServer(
		&mcp.Implementation{Name: serverName, Title: serverName, Version: serverVersion},
		&mcp.ServerOptions{
			SupportedProtocolVersions: listStatefulVersions(),
			Capabilities: &mcp.ServerCapabilities{
				Tools:   &mcp.ToolCapabilities{},
				Prompts: &mcp.PromptCapabilities{},
				Logging: &mcp.LoggingCapabilities{}, //nolint:staticcheck // Default for 2025 sessions.
			},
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
		catalog:       catalog,
		orchestrators: orchestrators,
		status:        status,
		sessions:      sessions,
		workflows:     workflows,
		server:        server,
		transport: auth.RequireBearerToken(bridgeIdentity, &auth.RequireBearerTokenOptions{
			ResourceMetadataURL: "", Scopes: nil, AllowMissingExpiration: true, ClockSkew: 0,
		})(transport),
		mu:      sync.Mutex{},
		closing: false,
		calls:   make(map[*context.CancelFunc]struct{}),
		drain:   sync.WaitGroup{},
	}
	server.AddReceivingMiddleware(s.workflowRequests, presentSDKToolErrors)
	s.registerWorkflows()
	//nolint:exhaustruct_v5 // The SDK derives input and output schemas and defaults optional tool metadata.
	addTool(s, &mcp.Tool{Name: toolInit, Description: initDescription}, s.initialize)
	s.registerDiscovery()
	s.registerTurns()
	return s
}

// listStatefulVersions returns the protocol versions the daemon accepts for stateful Streamable HTTP.
func listStatefulVersions() []string {
	return []string{"2025-11-25", "2025-06-18"}
}

// bridgeIdentity gives the SDK a nonempty key for transport consistency across every HTTP method.
func bridgeIdentity(ctx context.Context, _ string, _ *http.Request) (*auth.TokenInfo, error) {
	id, ok := ctx.Value(connectionKey{}).(mo.Option[string])
	if !ok {
		return nil, auth.ErrInvalidToken
	}
	return &auth.TokenInfo{
		UserID: id.OrElse(config.Orchestrator), Scopes: nil, Expiration: time.Time{}, Extra: nil,
	}, nil
}

// ServeHTTP validates the bridge marker and optional global session ID before SDK dispatch.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	closing := s.closing
	s.mu.Unlock()
	if closing {
		http.Error(w, shuttingDown, http.StatusServiceUnavailable)
		return
	}
	const (
		useBridge             = "Connect through subfleet mcp over stdio."
		invalidBinding        = "Invalid Subfleet session header."
		invalidManagedByHooks = "Invalid Subfleet managed-by-hooks header."
		noQuery               = "Use subfleet mcp without a query."
	)
	if values := r.Header.Values(AuthorizationHeader); len(values) != 1 || values[0] != BridgeMarker {
		http.Error(w, useBridge, http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, noQuery, http.StatusBadRequest)
		return
	}
	id := mo.None[string]()
	if values := r.Header.Values(DelegatedSessionHeader); len(values) > 0 {
		if len(values) != 1 || !session.ValidID(values[0]) {
			http.Error(w, invalidBinding, http.StatusBadRequest)
			return
		}
		id = mo.Some(values[0])
	}
	managedByHooks := false
	if values := r.Header.Values(ManagedByHooksHeader); len(values) > 0 {
		if len(values) != 1 || values[0] != ManagedByHooksValue {
			http.Error(w, invalidManagedByHooks, http.StatusBadRequest)
			return
		}
		managedByHooks = true
	}
	// The SDK does not reject newer versions uniformly across stateful HTTP methods.
	if version := r.Header.Get(protocolHeader); version != "" && !slices.Contains(listStatefulVersions(), version) {
		http.Error(w, unsupportedProtocol, http.StatusBadRequest)
		return
	}
	ctx := context.WithValue(r.Context(), connectionKey{}, id)
	ctx = context.WithValue(ctx, managedByHooksKey{}, managedByHooks)
	s.transport.ServeHTTP(w, r.WithContext(ctx))
}

// boundSession returns the bridge binding after admission verifies its presence.
func boundSession(ctx context.Context) mo.Option[string] {
	return ctx.Value(connectionKey{}).(mo.Option[string])
}

// managedByHooks reports whether the bridge requested hiding discovery tools from tools/list.
func managedByHooks(ctx context.Context) bool {
	enabled, _ := ctx.Value(managedByHooksKey{}).(bool)
	return enabled
}

// initialize runs the durable use case on an admitted session and embeds currently available catalogs.
func (s *Service) initialize(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in initInput,
) (initOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return initOutput{}, err
	}
	defer release()
	cwd := mo.EmptyableToOption(strings.TrimSpace(in.CWD))
	result, err := s.orchestrators.Initialize(ctx, boundSession(ctx), cwd)
	if err != nil {
		return initOutput{}, err
	}
	access := s.catalog.ToolAccess(result.Actor)
	subagents := make([]subagentOutput, 0)
	if access.Subagents {
		agents, listErr := s.catalog.ListSubagents(ctx, result.Actor)
		if listErr != nil {
			return initOutput{}, listErr
		}
		subagents = toSubagentOutputs(agents)
	}
	workflows := make([]definitionOutput, 0)
	if access.Workflows {
		workflows = listWorkflowOutputs(s.catalog.WorkflowCatalog(), result.Actor.Agent)
	}
	return initOutput{
		Token:     result.Token,
		Subagents: subagents,
		Workflows: workflows,
	}, nil
}

// admitTool tracks an initialized tool or prompt request until its handler releases it.
func (s *Service) admitTool(ctx context.Context, req mcp.Request) (context.Context, func(), error) {
	if _, ok := ctx.Value(connectionKey{}).(mo.Option[string]); !ok ||
		req.GetSession().(*mcp.ServerSession).InitializeParams() == nil {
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
