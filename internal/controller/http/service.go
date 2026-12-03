// Package http owns the daemon's loopback HTTP admission boundary.
package http

import (
	"net"
	"net/http"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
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
)

// Service serves only requests addressed to the local listener.
type Service struct {
	port string
	mux  *http.ServeMux
}

// Service provides the daemon's HTTP handler.
var _ http.Handler = (*Service)(nil)

// New mounts the MCP handler behind the loopback authority checks.
func New(port, mcpPath string, mcp http.Handler) *Service {
	mux := http.NewServeMux()
	mux.Handle(mcpPath, mcp)
	return &Service{port: port, mux: mux}
}

// ServeHTTP rejects nonlocal Host or Origin values before routing.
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
	s.mux.ServeHTTP(w, r)
}

// isLocalAuthority accepts the listener's port on its loopback IP or local name.
func (s *Service) isLocalAuthority(authority string) bool {
	host, port, err := net.SplitHostPort(authority)
	if err != nil {
		host, port = authority, defaultHTTPPort
	}
	return port == s.port && (host == config.Loopback || strings.EqualFold(host, loopbackName))
}
