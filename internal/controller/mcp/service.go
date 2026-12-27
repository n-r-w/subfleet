// Package mcp serves the daemon's stateful Streamable HTTP MCP endpoint.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

const (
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
	initDescription = "Initialize your Subfleet session and return orchestrator_token " +
		"along with your currently available subagents and workflows (no separate list call needed). " +
		"Reuse orchestrator_token for tools that accept it; " +
		"calling init again starts a separate session that cannot access earlier work."

	// shuttingDown is the admission rejection reason once closing starts.
	shuttingDown = "daemon is shutting down"

	// maxRequestBody limits the size of an MCP request.
	maxRequestBody = 1 << 20
)

// Service admits MCP connections, serves tools, and cancels in-flight calls during shutdown.
type Service struct {
	usecase   Usecase
	server    *mcp.Server
	transport http.Handler

	// inputs shares the registered schemas with error presentation, including catalog refreshes.
	inputs map[string]*argumentSchema

	// mu guards inputs, closing and calls.
	mu sync.Mutex
	// closing reports whether shutdown has started rejecting new requests.
	closing bool
	// calls tracks cancel functions for currently admitted tool and prompt requests.
	calls map[*context.CancelCauseFunc]struct{}
	// drain waits for all admitted requests to return.
	drain sync.WaitGroup
}

// Service is mounted as the daemon's MCP HTTP handler.
var _ http.Handler = (*Service)(nil)

// connectionKey addresses the immutable connection settings in the SDK session context.
type connectionKey struct{}

// managedKey addresses the verified ManagedPrincipal stored in request context.
type managedKey struct{}

// managedPrincipalKey names the Extra map entry carrying ManagedPrincipal in TokenInfo.
const managedPrincipalKey = "managed"

// caller extracts only the authenticated handle, never the raw bridge proof.
func caller(ctx context.Context, token string) Caller {
	principal, ok := ctx.Value(managedKey{}).(ManagedPrincipal)
	return Caller{
		Credentials: delegation.Credentials{
			SessionID: boundSession(ctx),
			Token:     token,
		},
		Binding:    mo.TupleToOption(principal.Binding, ok),
		WaitPolicy: principal.WaitPolicy,
	}
}

// managedByHooksKey carries whether the bridge requested hiding discovery tools from tools/list.
type managedByHooksKey struct{}

// initInput carries optional workspace context for standalone orchestrator initialization.
type initInput struct {
	// CWD is the optional absolute workspace directory for standalone sessions.
	CWD string `json:"cwd,omitempty" jsonschema:"Absolute workspace directory."`
}

// initOutput is the public structured result of init.
type initOutput struct {
	// Token is the orchestrator credential issued for subsequent tool calls.
	Token string `json:"orchestrator_token"`
	// Subagents lists the roles currently available to the caller.
	Subagents []subagentOutput `json:"subagents"`
	// Workflows lists the workflow definitions currently available to the caller.
	Workflows []definitionOutput `json:"workflows"`
}

// New registers delegation and workflow tools on a shared stateful server.
func New(usecase Usecase, serverVersion string) *Service {
	//nolint:exhaustruct_v5 // The SDK supplies defaults for optional implementation and server settings.
	server := mcp.NewServer(
		&mcp.Implementation{Name: serverName, Title: serverName, Version: serverVersion},
		&mcp.ServerOptions{
			SupportedProtocolVersions: listStatefulVersions(),
			Capabilities: &mcp.ServerCapabilities{
				Tools:   &mcp.ToolCapabilities{ListChanged: true},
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
		usecase: usecase,
		server:  server,
		transport: auth.RequireBearerToken(bridgeIdentity, &auth.RequireBearerTokenOptions{
			ResourceMetadataURL: "", Scopes: nil, AllowMissingExpiration: true, ClockSkew: 0,
		})(transport),
		inputs:  make(map[string]*argumentSchema),
		mu:      sync.Mutex{},
		closing: false,
		calls:   make(map[*context.CancelCauseFunc]struct{}),
		drain:   sync.WaitGroup{},
	}
	server.AddReceivingMiddleware(s.workflowRequests, s.presentSDKToolErrors)
	s.registerWorkflows()
	//nolint:exhaustruct_v5 // Registration supplies the input schema; the SDK defaults output and metadata.
	addTool(
		s,
		&mcp.Tool{
			Name:        toolInit,
			Description: initDescription,
			Annotations: writeAnnotations(false, false, false),
		},
		s.initialize,
	)
	s.RefreshTools()
	s.registerTurns()
	s.registerMemoryTools()
	return s
}

// readOnlyAnnotations returns MCP ToolAnnotations for tools that only read state.
func readOnlyAnnotations() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		DestructiveHint: nil,
		IdempotentHint:  false,
		OpenWorldHint:   new(false),
		ReadOnlyHint:    true,
		Title:           "",
	}
}

// writeAnnotations returns MCP ToolAnnotations for tools that modify state.
func writeAnnotations(destructive, idempotent, openWorld bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		DestructiveHint: new(destructive),
		IdempotentHint:  idempotent,
		OpenWorldHint:   new(openWorld),
		ReadOnlyHint:    false,
		Title:           "",
	}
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
	principal := id.OrElse(config.Orchestrator)
	var extra map[string]any
	if managed, bound := ctx.Value(managedKey{}).(ManagedPrincipal); bound {
		extra = map[string]any{managedPrincipalKey: managed}
		binding := managed.Binding
		const key = "managed:%s:%d"
		principal = fmt.Sprintf(key, binding.Owner, binding.Epoch)
	}
	return &auth.TokenInfo{
		UserID: principal, Scopes: nil, Expiration: time.Time{}, Extra: extra,
	}, nil
}

// invalidBinding is the HTTP response text for rejected session or proof headers.
const invalidBinding = "Invalid Subfleet session header."

// ServeHTTP authenticates every request before SDK session lookup, including reconnects.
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
		invalidManagedByHooks = "Invalid Subfleet managed-by-hooks header."
		noQuery               = "Use subfleet mcp without a query."
	)
	if values := r.Header.Values(mcpwire.AuthorizationHeader); len(values) != 1 || values[0] != mcpwire.BridgeMarker {
		http.Error(w, useBridge, http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, noQuery, http.StatusBadRequest)
		return
	}
	id := mo.None[string]()
	if values := r.Header.Values(mcpwire.DelegatedSessionHeader); len(values) > 0 {
		if len(values) != 1 || !delegation.ValidID(values[0]) {
			http.Error(w, invalidBinding, http.StatusBadRequest)
			return
		}
		id = mo.Some(values[0])
	}
	managedByHooks := false
	if values := r.Header.Values(mcpwire.ManagedByHooksHeader); len(values) > 0 {
		if len(values) != 1 || values[0] != mcpwire.ManagedByHooksValue {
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
	s.serveBound(w, r.WithContext(ctx), managedByHooks)
}

// serveBound verifies an optional managed bridge proof before delegating to the SDK transport.
func (s *Service) serveBound(w http.ResponseWriter, r *http.Request, hideDiscovery bool) {
	ctx := r.Context()
	if values := r.Header.Values(mcpwire.ManagedProofHeader); len(values) > 0 {
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" || boundSession(ctx).IsSome() {
			http.Error(w, invalidBinding, http.StatusBadRequest)
			return
		}
		principal, err := s.usecase.VerifyBinding(ctx, values[0])
		if err != nil {
			if _, rejected := errors.AsType[delegation.RejectionError](err); !rejected {
				const failed = "verify managed bridge"
				slog.ErrorContext(ctx, failed, "error", err)
				http.Error(w, invalidBinding, http.StatusInternalServerError)
				return
			}
			http.Error(w, invalidBinding, http.StatusForbidden)
			return
		}
		ctx = context.WithValue(ctx, managedKey{}, principal)
		r.Header.Del(mcpwire.ManagedProofHeader)
		hideDiscovery = false
	}
	ctx = context.WithValue(ctx, managedByHooksKey{}, hideDiscovery)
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
	result, err := s.usecase.Initialize(ctx, caller(ctx, ""), cwd)
	if err != nil {
		return initOutput{}, err
	}
	return initOutput{
		Token:     result.Token,
		Subagents: toSubagentOutputs(result.Subagents),
		Workflows: toWorkflowOutputs(result.Workflows),
	}, nil
}

// managedPrincipal resolves the verified managed binding from request token info or context.
func managedPrincipal(ctx context.Context, req mcp.Request) (ManagedPrincipal, bool) {
	if req != nil {
		if extra := req.GetExtra(); extra != nil && extra.TokenInfo != nil {
			if principal, ok := extra.TokenInfo.Extra[managedPrincipalKey].(ManagedPrincipal); ok {
				return principal, true
			}
		}
	}
	principal, ok := ctx.Value(managedKey{}).(ManagedPrincipal)
	return principal, ok
}

// requestShape derives the caller's schema projection shape from connection context and request auth.
func requestShape(ctx context.Context, req mcp.Request) callerShape {
	id, _ := ctx.Value(connectionKey{}).(mo.Option[string])
	principal, managed := managedPrincipal(ctx, req)
	return callerShape{
		delegated:   id.IsSome(),
		managed:     managed && principal.Binding.Owner != "",
		memoryScope: 0,
		subagents:   false,
	}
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
	// The SDK session context is pinned at initialize. Only RequestExtra carries
	// the current request's ownership facts after delegation or workflow activation.
	if principal, ok := managedPrincipal(ctx, req); ok {
		ctx = context.WithValue(ctx, managedKey{}, principal)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	s.calls[&cancel] = struct{}{}
	s.drain.Add(1)
	return ctx, func() {
		cancel(nil)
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
	cause := errors.New(shuttingDown)
	for cancel := range s.calls {
		(*cancel)(cause)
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
