package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/api/operator"
)

const (
	// defaultDaemonTimeout bounds hook calls so a slow or hung daemon never blocks a client.
	defaultDaemonTimeout = 2 * time.Second
)

// Daemon calls the local Subfleet daemon's generated hook HTTP endpoints.
type Daemon struct {
	baseURL string
	client  *operator.ClientWithResponses
}

// NewDaemon creates a direct loopback HTTP client without proxies or redirects.
func NewDaemon(endpoint string, timeout time.Duration) *Daemon {
	if timeout <= 0 {
		timeout = defaultDaemonTimeout
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	httpClient := &http.Client{
		Transport:     transport,
		CheckRedirect: rejectRedirect,
		Jar:           nil,
		Timeout:       timeout,
	}
	baseURL := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	apiClient, err := operator.NewClientWithResponses(baseURL, operator.WithHTTPClient(httpClient))
	if err != nil {
		return &Daemon{
			baseURL: baseURL,
			client:  nil,
		}
	}
	return &Daemon{
		baseURL: baseURL,
		client:  apiClient,
	}
}

// rejectRedirect prevents local hook traffic from following redirects off loopback.
func rejectRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// SessionStart requests startup credentials and catalogs from the daemon.
func (d *Daemon) SessionStart(
	ctx context.Context,
	req operator.HookSessionStartRequest,
) (operator.HookSessionStartResponse, error) {
	if d == nil || d.client == nil || d.baseURL == "" {
		return operator.HookSessionStartResponse{}, errors.New("daemon endpoint is not configured")
	}
	resp, err := d.client.PostHookSessionStartWithResponse(ctx, req)
	if err != nil {
		return operator.HookSessionStartResponse{}, fmt.Errorf("call hook session-start: %w", err)
	}
	if resp.JSON200 == nil {
		return operator.HookSessionStartResponse{}, fmt.Errorf("hook session-start returned HTTP %d", resp.StatusCode())
	}
	return *resp.JSON200, nil
}

// Restore requests active workflow and subagent state after context compaction.
func (d *Daemon) Restore(
	ctx context.Context,
	req operator.HookRestoreRequest,
) (operator.HookRestoreResponse, error) {
	if d == nil || d.client == nil || d.baseURL == "" {
		return operator.HookRestoreResponse{}, errors.New("daemon endpoint is not configured")
	}
	resp, err := d.client.PostHookRestoreWithResponse(ctx, req)
	if err != nil {
		return operator.HookRestoreResponse{}, fmt.Errorf("call hook restore: %w", err)
	}
	if resp.JSON200 == nil {
		return operator.HookRestoreResponse{}, fmt.Errorf("hook restore returned HTTP %d", resp.StatusCode())
	}
	return *resp.JSON200, nil
}
