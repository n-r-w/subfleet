//go:build integration

package operator

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/n-r-w/itestkit"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Streams owns the real SSE response bodies opened by one case.
type Streams struct {
	// open maps logical stream names to active SSE readers.
	open map[string]stream
}

// stream keeps the connection and cursor parser across fixture steps.
type stream struct {
	// reader buffers line-oriented SSE framing over the HTTP body.
	reader *bufio.Reader
	// body is the live HTTP response body closed on disconnect or cleanup.
	body io.ReadCloser
	// cancel aborts the underlying HTTP request context.
	cancel context.CancelFunc
}

// NewStreams creates an empty collection of case-owned readers.
func NewStreams() *Streams { return &Streams{open: make(map[string]stream)} }

// Open admits an SSE request and leaves it open while other fixture steps commit data.
func (s *Streams) Open(ctx context.Context, endpoint string, in OpenRequest) (any, error) {
	if _, ok := s.open[in.Name]; ok {
		return nil, fmt.Errorf("history %q already open", in.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, harness.Timeout)
	resp, err := in.Request.open(ctx, endpoint)
	if err != nil {
		cancel()
		return nil, err
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || media != "text/event-stream" || err != nil {
		cancel()
		return nil, errors.Join(err, fmt.Errorf("history returned %d %q", resp.StatusCode, media), resp.Body.Close())
	}
	s.open[in.Name] = stream{
		reader: bufio.NewReader(resp.Body),
		body:   resp.Body,
		cancel: cancel,
	}
	return struct{}{}, nil
}

// OpenRequest names one history connection and specifies its raw HTTP settings.
type OpenRequest struct {
	// Name is the logical handle used by subsequent Read and Disconnect steps.
	Name string `json:"name"`
	// Request configures the HTTP request that opens the SSE stream.
	Request Request `json:"request"`
}

// StreamRead selects the next frames from one open stream.
type StreamRead struct {
	// Name identifies the open SSE stream handle.
	Name string `json:"name"`
	// Count is the number of SSE events to read before returning.
	Count int `json:"count"`
	// Event skips frames of other kinds while waiting for a named Web SSE event.
	Event string `json:"event"`
	// Match optionally selects frames by a partial JSON expectation.
	Match jsontext.Value `json:"match"`
	// AllowEOF returns partial frames with eof=true if the server closes cleanly.
	AllowEOF bool `json:"allow_eof"`
	// AllowTruncation returns partial frames with truncated=true on unexpected EOF.
	AllowTruncation bool `json:"allow_truncation"`
}

// Read reads actual SSE message boundaries rather than waiting for the whole body.
func (s *Streams) Read(ctx context.Context, in StreamRead) (any, error) {
	opened, ok := s.open[in.Name]
	if !ok {
		return nil, fmt.Errorf("history %q is not open", in.Name)
	}
	var expected any
	if len(in.Match) != 0 {
		var err error
		expected, err = itestkit.DecodeExpectedJSON(in.Match)
		if err != nil {
			return nil, err
		}
	}
	frames := make([]any, 0, in.Count)
	for len(frames) < in.Count {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		frame, err := opened.next()
		if in.AllowTruncation && errors.Is(err, io.ErrUnexpectedEOF) {
			return map[string]any{"frames": frames, "truncated": true}, nil
		}
		if in.AllowEOF && errors.Is(err, io.EOF) {
			return map[string]any{"frames": frames, "eof": true}, nil
		}
		if err != nil {
			return nil, err
		}
		if in.Event != "" && frame["event"] != in.Event {
			continue
		}
		if expected != nil && itestkit.MatchExpectedJSON(expected, frame, itestkit.MatchModePartial) != nil {
			continue
		}
		frames = append(frames, frame)
	}
	return map[string]any{"frames": frames}, nil
}

// next decodes one event, skipping keepalive comments.
func (s stream) next() (map[string]any, error) {
	var id, event, data string
	for {
		line, err := s.reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "id: "):
			id = line
		case strings.HasPrefix(line, "event: "):
			event = line
		case strings.HasPrefix(line, "data: "):
			data = line
		case line == "":
			if id == "" && event == "" && data == "" {
				continue
			}
			return decodeFrame(
				strings.TrimPrefix(id, "id: "),
				strings.TrimPrefix(event, "event: "),
				strings.TrimPrefix(data, "data: "),
			)
		case strings.HasPrefix(line, ":"):
			// Ignore keepalive comments.
		default:
			return nil, fmt.Errorf("unexpected SSE line %q", line)
		}
	}
}

// decodeFrame accepts cursor-based history and named Web events, some of which have no cursor.
func decodeFrame(id, event, data string) (map[string]any, error) {
	if (id == "" && event == "") || data == "" {
		return nil, errors.New("SSE frame requires data and an id or event name")
	}
	var value any
	if err := json.Unmarshal([]byte(data), &value); err != nil {
		return nil, err
	}
	frame := map[string]any{"data": value}
	if id != "" {
		frame["id"] = id
	}
	if event != "" {
		frame["event"] = event
	}
	return frame, nil
}

// Disconnect cancels the named HTTP reader and closes its socket body.
func (s *Streams) Disconnect(_ context.Context, in struct {
	Name string `json:"name"`
},
) (any, error) {
	return nil, s.close(in.Name)
}

// Close releases every reader, including ones left open by a failed fixture step.
func (s *Streams) Close() error {
	var err error
	for name := range s.open {
		err = errors.Join(err, s.close(name))
	}
	return err
}

// close cancels one stream before releasing its response body.
func (s *Streams) close(name string) error {
	opened, ok := s.open[name]
	if !ok {
		return nil
	}
	delete(s.open, name)
	opened.cancel()
	return opened.body.Close()
}
