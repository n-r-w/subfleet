// Package http owns the daemon's loopback HTTP admission boundary.
package http

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/config"
)

const (
	// loopbackName is the local name accepted for the same listener.
	loopbackName = "localhost"

	// originHeader identifies the origin of a browser request.
	originHeader = "Origin"

	// httpScheme is the origin scheme of the daemon's listener.
	httpScheme = "http://"

	// defaultHTTPPort is the implicit port of an HTTP authority.
	defaultHTTPPort = "80"

	// agentKey selects the exact session initiator.
	agentKey = "agent"
	// Operator paths share the loopback admission check.
	agentsPattern         = "GET /api/v1/agents"
	sessionsPattern       = "GET /api/v1/sessions"
	workflowRunsPattern   = "GET /api/v1/workflow-runs"
	workflowErrorsPattern = "GET /api/v1/workflow-errors"
	historyPattern        = "GET /api/v1/sessions/{id}/events"
)

// Service serves only requests addressed to the local listener.
type Service struct {
	port       string
	mux        *http.ServeMux
	web        http.Handler
	catalog    CatalogUsecase
	inspection OperatorUsecase
	reloader   ReloadUsecase
	hooks      HookUsecase
}

// Service provides the daemon's HTTP handler.
var (
	_ http.Handler                   = (*Service)(nil)
	_ operator.StrictServerInterface = (*Service)(nil)
)

// New mounts Operator and MCP routes behind the loopback authority checks and delegates unmatched routes to web.
func New(
	port, mcpPath string,
	mcp http.Handler,
	catalog CatalogUsecase,
	inspection OperatorUsecase,
	reloader ReloadUsecase,
	hooks HookUsecase,
	web http.Handler,
) *Service {
	if web == nil {
		web = http.NotFoundHandler()
	}
	mux := http.NewServeMux()
	mux.Handle(mcpPath, mcp)
	s := &Service{
		port:       port,
		mux:        mux,
		web:        web,
		catalog:    catalog,
		inspection: inspection,
		reloader:   reloader,
		hooks:      hooks,
	}
	mux.HandleFunc(historyPattern, s.serveHistory)
	operator.HandlerWithOptions(operator.NewStrictHandler(s, nil), operator.StdHTTPServerOptions{
		BaseURL:          "",
		BaseRouter:       mux,
		Middlewares:      nil,
		ErrorHandlerFunc: writeBindingError,
	})
	return s
}

// writeBindingError returns the original query diagnostic in the Operator error contract.
func writeBindingError(w http.ResponseWriter, r *http.Request, err error) {
	writeOperatorError(r.Context(), w, http.StatusBadRequest, err)
}

// ServeHTTP admits local requests and rejects malformed queries before generated binding.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.isLocalAuthority(r.Host) {
		http.Error(w, "request Host does not address the local listener", http.StatusForbidden)
		return
	}
	if origins := r.Header.Values(originHeader); len(origins) != 0 {
		origin, ok := strings.CutPrefix(origins[0], httpScheme)
		if len(origins) != 1 || !ok || !s.isLocalAuthority(origin) {
			http.Error(w, "request Origin does not match the local listener", http.StatusForbidden)
			return
		}
	}
	_, pattern := s.mux.Handler(r)
	if pattern == "" {
		if !s.matchesLegacyRoute(r) {
			s.web.ServeHTTP(w, r)
			return
		}
		s.mux.ServeHTTP(w, r)
		return
	}
	switch pattern {
	case agentsPattern, sessionsPattern, historyPattern, workflowRunsPattern, workflowErrorsPattern:
		if err := validateQuery(pattern, r.URL.RawQuery); err != nil {
			writeBindingError(w, r, err)
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// matchesLegacyRoute reports whether any method-specific route on the legacy mux matches r's path.
func (s *Service) matchesLegacyRoute(r *http.Request) bool {
	probe := *r
	for _, method := range [...]string{http.MethodGet, http.MethodPost} {
		probe.Method = method
		if _, pattern := s.mux.Handler(&probe); pattern != "" {
			return true
		}
	}
	return false
}

// validateQuery catches syntax errors and obsolete selectors before generated binding can discard them.
func validateQuery(pattern, raw string) error {
	const obsolete = "caller"
	q, err := url.ParseQuery(raw)
	if err != nil {
		return err
	}
	if q.Has(obsolete) {
		return errors.New("caller is not supported")
	}
	if q.Has(agentKey) &&
		(pattern == agentsPattern || len(q[agentKey]) != 1 || !config.ValidAgentName(q.Get(agentKey))) {
		return errors.New("expected a single valid initiating agent on an Operator query")
	}
	return nil
}

// isLocalAuthority accepts the listener's port on its loopback IP or local name.
func (s *Service) isLocalAuthority(authority string) bool {
	host, port, err := net.SplitHostPort(authority)
	if err != nil {
		host, port = authority, defaultHTTPPort
	}
	return port == s.port && (host == config.Loopback || strings.EqualFold(host, loopbackName))
}
