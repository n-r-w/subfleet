// Package loopbackhttp validates loopback daemon origins and constructs direct, redirect-rejecting HTTP clients.
package loopbackhttp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Accepted loopback origin URL schemes and hostname.
const (
	schemeHTTP    = "http"
	schemeHTTPS   = "https"
	localhostName = "localhost"

	// DaemonIdleConnTimeout retires pooled loopback client connections before the daemon idle timeout closes them.
	DaemonIdleConnTimeout = 60 * time.Second
)

// ClientOptions configures timeouts for a loopback HTTP client. Zero values disable the corresponding timeouts.
type ClientOptions struct {
	Timeout               time.Duration // Timeout bounds the full request lifecycle.
	ResponseHeaderTimeout time.Duration // ResponseHeaderTimeout bounds waiting for response headers.
	IdleConnTimeout       time.Duration // IdleConnTimeout bounds how long idle keep-alive connections remain open.
}

// ParseEndpoint validates that raw is a loopback HTTP(S) origin without userinfo, path, query, or fragment.
func ParseEndpoint(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("loopback endpoint URL is empty")
	}
	target, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid loopback endpoint URL: %w", err)
	}
	host := target.Hostname()
	if (target.Scheme != schemeHTTP && target.Scheme != schemeHTTPS) ||
		(!strings.EqualFold(host, localhostName) && !net.ParseIP(host).IsLoopback()) ||
		target.User != nil || target.Fragment != "" {
		return nil, errors.New("loopback endpoint URL must be a loopback HTTP(S) URL without user info or fragment")
	}
	if target.RawQuery != "" || target.ForceQuery || (target.Path != "" && target.Path != "/") || target.RawPath != "" {
		return nil, errors.New("use the loopback base URL without a path or query")
	}
	return target, nil
}

// NewClient constructs a direct HTTP client without environment proxies or redirect following.
func NewClient(opts ClientOptions) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = opts.ResponseHeaderTimeout
	transport.IdleConnTimeout = opts.IdleConnTimeout
	return &http.Client{
		Transport:     transport,
		CheckRedirect: rejectRedirect,
		Jar:           nil,
		Timeout:       opts.Timeout,
	}
}

// rejectRedirect keeps the daemon endpoint fixed without following HTTP redirects.
func rejectRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
