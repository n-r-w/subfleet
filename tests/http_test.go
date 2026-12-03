//go:build integration

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
)

// httpRequest describes a raw loopback request, including intentionally malformed queries and authority.
type httpRequest struct {
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	RawQuery string            `json:"raw_query"`
	Host     string            `json:"host"`
	Headers  map[string]string `json:"headers"`
	Body     json.RawMessage   `json:"body"`
}

// callHTTP returns the public status, media type, body and optional MCP session header.
func callHTTP(ctx context.Context, h *harness, in httpRequest) (any, error) {
	if h.served == nil {
		return nil, errors.New("daemon is not running")
	}
	limit, cancel := context.WithTimeout(ctx, fixtureTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(limit, in.Method, h.baseURL+in.Path, bytes.NewReader(in.Body))
	if err != nil {
		return nil, err
	}
	req.Host = in.Host
	req.URL.RawQuery = in.RawQuery
	for name, value := range in.Headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	if err = errors.Join(err, resp.Body.Close()); err != nil {
		return nil, err
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}
	var payload any = string(body)
	if mediaType == "application/json" {
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"status":     json.Number(strconv.Itoa(resp.StatusCode)),
		"media_type": mediaType,
		"body":       payload,
		"session_id": resp.Header.Get(mcpSessionHeader),
	}, nil
}
