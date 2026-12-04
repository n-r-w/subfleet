//go:build integration

// Package operator exercises the daemon's raw HTTP boundary.
package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"
	"github.com/n-r-w/subfleet-go/tests/internal/mcp"
)

// Request describes a raw loopback request, including intentionally malformed queries and authority.
type Request struct {
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	RawQuery string            `json:"raw_query"`
	Query    url.Values        `json:"query"`
	Host     string            `json:"host"`
	Headers  map[string]string `json:"headers"`
	Body     json.RawMessage   `json:"body"`
}

// Call returns the public status, media type, body and optional MCP session header.
func Call(ctx context.Context, endpoint string, in Request) (any, error) {
	if endpoint == "" {
		return nil, errors.New("daemon is not running")
	}
	limit, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	resp, err := in.open(limit, endpoint)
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
	result := map[string]any{
		"status":     json.Number(strconv.Itoa(resp.StatusCode)),
		"media_type": mediaType,
		"body":       payload,
		"session_id": resp.Header.Get(mcp.SessionHeader),
	}
	if mediaType == "application/x-ndjson" {
		records := make([]any, 0)
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		for decoder.More() {
			var record any
			if err := decoder.Decode(&record); err != nil {
				return nil, err
			}
			records = append(records, record)
		}
		result["body"] = records
		transfer := make([]any, 0, len(resp.TransferEncoding))
		for _, encoding := range resp.TransferEncoding {
			transfer = append(transfer, encoding)
		}
		result["transfer_encoding"] = transfer
	}
	return result, nil
}

// open sends a real request and leaves body ownership with its caller.
func (in Request) open(ctx context.Context, endpoint string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, in.Method, endpoint+in.Path, bytes.NewReader(in.Body))
	if err != nil {
		return nil, err
	}
	req.Host = in.Host
	req.URL.RawQuery = in.RawQuery
	if in.Query != nil {
		req.URL.RawQuery = in.Query.Encode()
	}
	for name, value := range in.Headers {
		req.Header.Set(name, value)
	}
	return http.DefaultClient.Do(req)
}
