package app

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

const (
	// loopbackHostName is the local hostname accepted on loopback web listeners.
	loopbackHostName = "localhost"

	// originHeader identifies the browser origin of a request.
	originHeader = "Origin"

	// httpOriginScheme is the HTTP scheme prefix expected on local browser origins.
	httpOriginScheme = "http://"

	// defaultWebHTTPPort is the implicit port of an HTTP authority without an explicit port.
	defaultWebHTTPPort = "80"
)

// protectWebHandler wraps a dedicated web listener with LAN CSRF protection or loopback Host/Origin checks.
func protectWebHandler(webMode, webPort string, web http.Handler) http.Handler {
	if webMode == config.WebModeLAN {
		return http.NewCrossOriginProtection().Handler(web)
	}
	return wrapLoopbackWebHandler(webPort, web)
}

// wrapLoopbackWebHandler enforces loopback Host and Origin authority checks matching internal/controller/http.
func wrapLoopbackWebHandler(port string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackAuthority(r.Host, port) {
			http.Error(w, "request Host does not address the local listener", http.StatusForbidden)
			return
		}
		if origins := r.Header.Values(originHeader); len(origins) != 0 {
			origin, ok := strings.CutPrefix(origins[0], httpOriginScheme)
			if len(origins) != 1 || !ok || !isLoopbackAuthority(origin, port) {
				http.Error(w, "request Origin does not match the local listener", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isLoopbackAuthority accepts localhost or any loopback IP (including bracketed IPv6) on expectedPort.
func isLoopbackAuthority(authority, expectedPort string) bool {
	host, port, bracketed, ok := splitAuthorityHostPort(authority)
	if !ok || port != expectedPort {
		return false
	}
	if bracketed {
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.Is6() && addr.Zone() == "" && addr.Unmap().IsLoopback()
	}
	if strings.EqualFold(host, loopbackHostName) {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Zone() == "" && addr.Unmap().IsLoopback()
}

// splitAuthorityHostPort splits an HTTP Host/Origin authority into host, port, and bracketed IPv6 flag.
func splitAuthorityHostPort(authority string) (host, port string, bracketed, ok bool) {
	bracketed = strings.HasPrefix(authority, "[")
	if h, p, err := net.SplitHostPort(authority); err == nil {
		return h, p, bracketed, true
	}
	if bracketed && strings.HasSuffix(authority, "]") {
		return authority[1 : len(authority)-1], defaultWebHTTPPort, true, true
	}
	if strings.Contains(authority, ":") {
		return "", "", false, false
	}
	return authority, defaultWebHTTPPort, false, true
}
