package http

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// admitLocal validates Host and any browser Origin independently against the listener's authority rules.
func admitLocal(w http.ResponseWriter, r *http.Request, accepts func(string) bool) bool {
	if !accepts(r.Host) {
		http.Error(w, "request Host does not address the local listener", http.StatusForbidden)
		return false
	}
	if origins := r.Header.Values(originHeader); len(origins) != 0 {
		origin, ok := strings.CutPrefix(origins[0], httpScheme)
		if len(origins) != 1 || !ok || !accepts(origin) {
			http.Error(w, "request Origin does not match the local listener", http.StatusForbidden)
			return false
		}
	}
	return true
}

// ProtectWebHandler wraps a dedicated web listener with LAN CSRF protection or loopback Host/Origin checks.
func ProtectWebHandler(webMode, webPort string, web http.Handler) http.Handler {
	if webMode == config.WebModeLAN {
		return http.NewCrossOriginProtection().Handler(web)
	}
	accepts := func(authority string) bool {
		return isLoopbackAuthority(authority, webPort)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if admitLocal(w, r, accepts) {
			web.ServeHTTP(w, r)
		}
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
	if strings.EqualFold(host, loopbackName) {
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
		return authority[1 : len(authority)-1], defaultHTTPPort, true, true
	}
	if strings.Contains(authority, ":") {
		return "", "", false, false
	}
	return authority, defaultHTTPPort, false, true
}
