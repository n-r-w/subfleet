// Package mcp serves the daemon's stateful Streamable HTTP MCP endpoint.
package mcp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
)

const (
	// Path is the daemon's Streamable HTTP endpoint.
	Path = "/mcp"

	// sessionHeader addresses a previously established MCP connection.
	sessionHeader = "Mcp-Session-Id"

	// protocolHeader carries the explicit MCP protocol version for a request.
	protocolHeader = "Mcp-Protocol-Version"

	// unsupportedProtocol is the rejection reason for explicit versions outside the stateful set.
	unsupportedProtocol = "unsupported stateful MCP protocol version"

	// toolInit registers orchestrator initialization.
	toolInit = "subagent_init"

	// serverName identifies the MCP implementation to clients.
	serverName = "subfleet"

	// initDescription explains how to use the returned credential.
	initDescription = "Call once per conversation to delegate coding tasks to subagents. " +
		"Pass the returned orchestrator_token only to the other tools in this group. " +
		"Use subagent_list to choose a subagent, subagent_start to assign a task, and subagent_wait to get its answer."

	// shuttingDown is the admission rejection reason once closing starts.
	shuttingDown = "daemon is shutting down"

	// admissionFailed reports an unavailable registration check without exposing storage diagnostics.
	admissionFailed = "could not check MCP registration"

	// maxRequestBody limits the size of an MCP request.
	maxRequestBody = 1 << 20
)

// Service admits MCP connections, serves tools, and cancels in-flight calls during shutdown.
type Service struct {
	catalog    CatalogUsecase
	delegation DelegationUsecase
	workflows  WorkflowUsecase
	server     *mcp.Server
	transport  *mcp.StreamableHTTPHandler

	mu      sync.Mutex
	closing bool
	calls   map[*context.CancelFunc]struct{}
	drain   sync.WaitGroup
}

// Service is mounted as the daemon's MCP HTTP handler.
var _ http.Handler = (*Service)(nil)

// sessionToken rejects empty credentials while keeping omission valid for main clients.
type sessionToken string

// UnmarshalJSON requires a supplied proof to be a nonempty string.
func (t *sessionToken) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil || value == "" {
		return errors.New("expected nonempty session_token")
	}
	*t = sessionToken(value)
	return nil
}

// initInput carries a proof only for delegated calls.
type initInput struct {
	SessionToken sessionToken `json:"session_token,omitempty" jsonschema:"Task proof. Required only for delegated calls."`
}

// access pairs a per-call proof with the registration bound during negotiation.
func (in initInput) access(ctx context.Context) session.Access {
	return session.Access{
		Registration: ctx.Value(connectionKey{}).(session.Registration),
		SessionToken: mo.EmptyableToOption(string(in.SessionToken)),
	}
}

// connectionKey addresses the immutable connection settings in the SDK session context.
type connectionKey struct{}

// initOutput is the public structured result of subagent_init.
type initOutput struct {
	Token string `json:"orchestrator_token"`
}

// New registers delegation and workflow tools on a shared stateful server.
func New(
	catalog CatalogUsecase,
	delegation DelegationUsecase,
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
		catalog:    catalog,
		delegation: delegation,
		workflows:  workflows,
		server:     server,
		transport:  transport,
		mu:         sync.Mutex{},
		closing:    false,
		calls:      make(map[*context.CancelFunc]struct{}),
		drain:      sync.WaitGroup{},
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

// ServeHTTP checks the requested registration before the request creates an SDK session.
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
		reg, ok := parseRegistration(r.URL.RawQuery)
		if !ok {
			http.Error(w, "specify exactly one agent or delegated registration", http.StatusBadRequest)
			return
		}
		admitted, err := s.delegation.AdmitRegistration(r.Context(), reg)
		if err != nil {
			slog.ErrorContext(r.Context(), admissionFailed, logKeyRegistration, reg.Name, logKeyError, err)
			http.Error(w, admissionFailed, http.StatusInternalServerError)
			return
		}
		if !admitted {
			http.Error(w, "unknown or ineligible agent", http.StatusForbidden)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), connectionKey{}, reg))
	}
	s.transport.ServeHTTP(w, r)
}

// parseRegistration accepts a single exact name or the delegated wildcard.
func parseRegistration(raw string) (session.Registration, bool) {
	const mainKey, delegatedKey = "agent", "delegated"
	q, err := url.ParseQuery(raw)
	if err != nil || len(q) != 1 {
		return session.Registration{}, false
	}
	names, delegated := q[delegatedKey]
	if !delegated {
		names = q[mainKey]
	}
	if len(names) != 1 {
		return session.Registration{}, false
	}
	name := names[0]
	return session.Registration{
		Name:      name,
		Delegated: delegated,
	}, config.ValidAgentName(name) || (delegated && name == config.Wildcard)
}

// initialize runs the durable use case on an admitted session.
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
	result, err := s.delegation.Initialize(ctx, in.access(ctx))
	return initOutput(result), err
}

// admitTool tracks an initialized tool or prompt request until its handler releases it.
func (s *Service) admitTool(ctx context.Context, req mcp.Request) (context.Context, func(), error) {
	if _, ok := ctx.Value(connectionKey{}).(session.Registration); !ok ||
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
