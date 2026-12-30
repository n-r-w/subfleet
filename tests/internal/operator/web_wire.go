//go:build integration

package operator

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/klauspost/compress/zstd"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Wire responses record these HTTP negotiation fields without transparent gzip handling.
const (
	wireContentEncoding = "Content-Encoding"
	wireContentType     = "Content-Type"
	wireVary            = "Vary"
	wireCacheControl    = "Cache-Control"
	wireContentOptions  = "X-Content-Type-Options"
	wireContentPolicy   = "Content-Security-Policy"
	wireGzip            = "gzip"
	wireZstd            = "zstd"
	wireEventStream     = "text/event-stream"
	wireHTML            = "text/html"
)

// indexAssetURL discovers the generated URLs rather than pinning build hashes in cases.
var indexAssetURL = regexp.MustCompile(`"(/assets/index-[\w-]+\.(js|css))"`)

// Request describes an HTTP exchange that requires direct access to the response body.
type Request struct {
	// Method is the HTTP verb sent to the daemon.
	Method string `json:"method"`
	// Path is the path relative to the daemon endpoint.
	Path string `json:"path"`
	// Task substitutes the task ID for an attachment probe.
	Task string `json:"task"`
	// Part substitutes the attachment ID for an attachment probe.
	Part string `json:"part"`
	// Query selects the task and cursor for the raw event stream probe.
	Query url.Values `json:"query"`
	// Headers contain negotiation and cursor headers sent verbatim.
	Headers map[string]string `json:"headers"`
}

// open sends a bodyless request and leaves the response body with the caller.
func (in Request) open(ctx context.Context, endpoint string, client *http.Client) (*http.Response, error) {
	const taskPlaceholder, partPlaceholder = "{task}", "{part}"
	path := strings.NewReplacer(taskPlaceholder, url.PathEscape(in.Task), partPlaceholder, url.PathEscape(in.Part)).
		Replace(in.Path)
	req, err := http.NewRequestWithContext(ctx, in.Method, endpoint+path, nil)
	if err != nil {
		return nil, err
	}
	req.URL.RawQuery = in.Query.Encode()
	for name, value := range in.Headers {
		req.Header.Set(name, value)
	}
	return client.Do(req)
}

// ProbeWebWire returns wire metadata and a body integrity summary from a live HTTP response.
func ProbeWebWire(ctx context.Context, endpoint string, in Request) (_ map[string]any, err error) {
	ctx, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: nil,
		Jar:           nil,
		Timeout:       0,
	}
	resp, err := in.open(ctx, endpoint, client)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, resp.Body.Close()) }()
	media, _, _ := mime.ParseMediaType(resp.Header.Get(wireContentType))
	coding := resp.Header.Get(wireContentEncoding)
	result := map[string]any{
		"status": resp.StatusCode, "media_type": media, "encoding": coding,
		"vary": resp.Header.Get(wireVary), "cache_control": resp.Header.Get(wireCacheControl),
	}
	if strings.HasPrefix(media, "image/") {
		result["content_type_options"] = resp.Header.Get(wireContentOptions)
		result["content_security_policy"] = resp.Header.Get(wireContentPolicy)
	}
	if media == wireEventStream {
		// Read a flushed frame without waiting for the open stream to finish.
		reader := bufio.NewReader(resp.Body)
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			return nil, readErr
		}
		end, readErr := reader.ReadString('\n')
		result["flushed_comment"] = strings.HasPrefix(line, ":") && end == "\n"
		return result, readErr
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	result["length_matches"] = resp.ContentLength == int64(len(body))
	if media == wireHTML {
		for _, match := range indexAssetURL.FindAllSubmatch(body, -1) {
			kind, asset := string(match[2]), string(match[1])
			result[kind] = asset
			result[kind+"_br"] = asset + ".br"
			result[kind+"_gzip"] = asset + ".gz"
		}
	}
	switch coding {
	case "":
		result["decoded_digest"] = webBodyDigest(body)
	case wireGzip:
		reader, openErr := gzip.NewReader(bytes.NewReader(body))
		if openErr != nil {
			return nil, openErr
		}
		decoded, readErr := io.ReadAll(reader)
		if readErr = errors.Join(readErr, reader.Close()); readErr != nil {
			return nil, readErr
		}
		result["decoded_digest"] = webBodyDigest(decoded)
	case wireZstd:
		reader, openErr := zstd.NewReader(bytes.NewReader(body))
		if openErr != nil {
			return nil, openErr
		}
		decoded, readErr := io.ReadAll(reader)
		reader.Close()
		if readErr != nil {
			return nil, readErr
		}
		result["decoded_digest"] = webBodyDigest(decoded)
	}
	return result, nil
}

// webBodyDigest compares decoded file bytes across requests without copying large bundles into case reports.
func webBodyDigest(body []byte) string {
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}
