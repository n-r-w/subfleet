// Package memoryhttp adapts HTTP inference providers to session memory's ports.
package memoryhttp

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// Limits and wire values shared by both provider operations.
const (
	maxErrorBytes    = 4 << 10
	maxResponseBytes = 16 << 20
	jsonContentType  = "application/json"
	bearerPrefix     = "Bearer "
	redactedKey      = "[redacted]"
)

// Service sends embeddings and reranking requests through a shared HTTP connection pool.
type Service struct {
	client *http.Client
}

// Service implements both provider ports directly.
var (
	_ memory.Embedder = (*Service)(nil)
	_ memory.Reranker = (*Service)(nil)
)

// New constructs the shared provider adapter.
func New() *Service {
	return &Service{client: &http.Client{
		Transport:     http.DefaultTransport.(*http.Transport).Clone(),
		CheckRedirect: stopRedirect,
		Jar:           nil,
		Timeout:       0,
	}}
}

// CloseIdleConnections releases pooled connections that are not in use.
func (s *Service) CloseIdleConnections() { s.client.CloseIdleConnections() }

// stopRedirect returns the provider's original response without sending another request.
func stopRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// endpoint selects the target, credential reference, and time budget for one provider operation.
type endpoint struct {
	baseURL   string            // Configured URL prefix.
	route     string            // Operation path suffix, beginning with a slash.
	apiKeyEnv mo.Option[string] // Environment variable name, not its secret value.
	timeout   time.Duration     // Request time budget; nonpositive leaves the parent deadline unchanged.
}

// requestURL appends the operation to the decoded path, preserving the configured query.
func (e endpoint) requestURL() (string, error) {
	u, err := url.Parse(e.baseURL)
	if err != nil {
		return "", fmt.Errorf("parse memory provider base URL: %w", err)
	}
	u.Path = strings.TrimRight(u.Path, "/") + e.route
	u.RawPath = ""
	u.Fragment = ""
	return u.String(), nil
}

// apiKey resolves the configured Bearer credential for this call.
func (e endpoint) apiKey() (string, error) {
	name, ok := e.apiKeyEnv.Get()
	if !ok {
		return "", nil
	}
	key := os.Getenv(name)
	if strings.TrimSpace(key) == "" {
		return "", fmt.Errorf("set environment variable %q to the memory provider API key", name)
	}
	return key, nil
}

// postJSON sends one bounded JSON request and decodes a successful response into result.
func (s *Service) postJSON(ctx context.Context, target endpoint, payload, result any) error {
	if target.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, target.timeout)
		defer cancel()
	}
	key, err := target.apiKey()
	if err != nil {
		return err
	}
	request, err := target.newRequest(ctx, payload, key)
	if err != nil {
		return redactError(err, key)
	}
	resp, err := s.client.Do(request)
	if err != nil {
		return redactError(fmt.Errorf("call memory provider: %w", err), key)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return redactError(responseError(resp), key)
	}
	body := http.MaxBytesReader(nil, resp.Body, maxResponseBytes)
	if decodeErr := json.UnmarshalRead(body, result); decodeErr != nil {
		return redactError(fmt.Errorf("decode memory provider response: %w", decodeErr), key)
	}
	return nil
}

// newRequest builds the authenticated POST without a replayable body.
func (e endpoint) newRequest(ctx context.Context, payload any, key string) (*http.Request, error) {
	address, err := e.requestURL()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode memory provider request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create memory provider request: %w", err)
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", jsonContentType)
	if key != "" {
		req.Header.Set("Authorization", bearerPrefix+key)
	}
	return req, nil
}

// responseError preserves the provider status and the bounded diagnostic body.
func responseError(resp *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	if err != nil {
		return fmt.Errorf("memory provider returned HTTP %s: %s (read response: %w)", resp.Status, body, err)
	}
	return fmt.Errorf("memory provider returned HTTP %s: %s", resp.Status, body)
}

// redactError removes echoed credentials without retaining a secret-bearing wrapped cause.
func redactError(err error, key string) error {
	if key != "" && strings.Contains(err.Error(), key) {
		return errors.New(strings.ReplaceAll(err.Error(), key, redactedKey))
	}
	return err
}
