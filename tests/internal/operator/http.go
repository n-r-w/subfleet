//go:build integration

// Package operator exercises the daemon's raw HTTP boundary.
package operator

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"github.com/n-r-w/itestkit/v2"

	"github.com/n-r-w/subfleet/tests/internal/harness"
	"github.com/n-r-w/subfleet/tests/internal/mcp"
)

// Request describes a raw loopback request, including intentionally malformed queries and authority.
type Request struct {
	// Method is the HTTP verb sent on the wire.
	Method string `json:"method"`
	// Path is the request path appended to the daemon endpoint.
	Path string `json:"path"`
	// Task substitutes a task ID resolved by the case from a previous response.
	Task string `json:"task"`
	// Project substitutes a project key resolved by the case from a previous response.
	Project string `json:"project"`
	// Worktree substitutes the registered checkout ID returned by a previous response.
	Worktree string `json:"worktree"`
	// Token substitutes an opaque file grant returned by a previous response.
	Token string `json:"token"`
	// Part substitutes an immutable attachment ID.
	Part string `json:"part"`
	// Item substitutes a pending queue item ID.
	Item string `json:"item"`
	// RawQuery supplies an unencoded query string when Query is nil.
	RawQuery string `json:"raw_query"`
	// Query supplies structured query parameters encoded over RawQuery when non-nil.
	Query url.Values `json:"query"`
	// Host overrides the HTTP Host header sent to the server.
	Host string `json:"host"`
	// Headers contains additional request headers applied verbatim.
	Headers map[string]string `json:"headers"`
	// Images requests multipart encoding, including an explicit empty file list.
	Images []string `json:"images"`
	// ImageWidth sets the pixel width of generated PNGs (default one).
	ImageWidth int `json:"image_width"`
	// Body is the raw JSON request body bytes.
	Body jsontext.Value `json:"body"`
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
	result := map[string]any{
		"status":     resp.StatusCode,
		"media_type": mediaType,
		"body":       string(body),
		"session_id": resp.Header.Get(mcp.SessionHeader),
	}
	switch mediaType {
	case "application/json":
		var payload any
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		result["body"] = payload
	case "application/x-ndjson":
		records, err := readRecords(body)
		if err != nil {
			return nil, err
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

// readRecords preserves JSON numbers and field access in history request templates.
func readRecords(body []byte) ([]any, error) {
	records := make([]any, 0)
	decoder := jsontext.NewDecoder(bytes.NewReader(body))
	for {
		raw, err := decoder.ReadValue()
		if errors.Is(err, io.EOF) {
			return records, nil
		}
		if err != nil {
			return nil, err
		}
		record, err := itestkit.DecodeExpectedJSON(raw)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
}

// encodeImages builds multipart metadata followed by test PNG or JPEG files.
func (in Request) encodeImages(body *bytes.Buffer) (string, error) {
	writer := multipart.NewWriter(body)
	if err := writer.WriteField("metadata", string(in.Body)); err != nil {
		return "", err
	}
	for _, name := range in.Images {
		part, err := writer.CreateFormFile("images", name)
		if err != nil {
			return "", err
		}
		pixels := image.NewRGBA(image.Rect(0, 0, max(1, in.ImageWidth), 1))
		const jpegShort, jpegLong = ".jpg", ".jpeg"
		if strings.HasSuffix(name, jpegShort) || strings.HasSuffix(name, jpegLong) {
			err = jpeg.Encode(part, pixels, nil)
		} else {
			err = png.Encode(part, pixels)
		}
		if err != nil {
			return "", err
		}
	}
	if err := writer.Close(); err != nil {
		return "", err
	}

	return writer.FormDataContentType(), nil
}

// open sends a real request and leaves body ownership with its caller.
func (in Request) open(ctx context.Context, endpoint string) (*http.Response, error) {
	return in.openWithClient(ctx, endpoint, http.DefaultClient)
}

// openWithClient sends a request using the wire behavior selected by the caller.
func (in Request) openWithClient(ctx context.Context, endpoint string, client *http.Client) (*http.Response, error) {
	var body bytes.Buffer
	if in.Images != nil {
		mimeType, err := in.encodeImages(&body)
		if err != nil {
			return nil, err
		}
		in.Headers = map[string]string{"Content-Type": mimeType}
	} else {
		body.Write(in.Body)
	}
	path := strings.NewReplacer(
		"{task}", url.PathEscape(in.Task),
		"{project}", url.PathEscape(in.Project),
		"{worktree}", url.PathEscape(in.Worktree),
		"{token}", url.PathEscape(in.Token),
		"{part}", url.PathEscape(in.Part),
		"{item}", url.PathEscape(in.Item),
	).Replace(in.Path)
	req, err := http.NewRequestWithContext(ctx, in.Method, endpoint+path, &body)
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
	return client.Do(req)
}
