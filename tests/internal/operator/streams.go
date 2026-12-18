//go:build integration

package operator

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Streams owns the real SSE response bodies opened by one case.
type Streams struct {
	open map[string]stream
}

// stream keeps the connection and cursor parser across fixture steps.
type stream struct {
	reader *bufio.Reader
	body   io.ReadCloser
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
	Name    string  `json:"name"`
	Request Request `json:"request"`
}

// StreamRead selects the next frames from one open stream.
type StreamRead struct {
	Name            string `json:"name"`
	Count           int    `json:"count"`
	AllowEOF        bool   `json:"allow_eof"`
	AllowTruncation bool   `json:"allow_truncation"`
}

// Read reads actual SSE message boundaries rather than waiting for the whole body.
func (s *Streams) Read(ctx context.Context, in StreamRead) (any, error) {
	opened, ok := s.open[in.Name]
	if !ok {
		return nil, fmt.Errorf("history %q is not open", in.Name)
	}
	frames := make([]any, 0, in.Count)
	for range in.Count {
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
		frames = append(frames, frame)
	}
	return map[string]any{"frames": frames}, nil
}

// next decodes one event, skipping keepalive comments.
func (s stream) next() (any, error) {
	var id, data string
	for {
		line, err := s.reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "id: "):
			id = line
		case strings.HasPrefix(line, "data: "):
			data = line
		case line == "":
			if id == "" && data == "" {
				continue
			}
			id, data = strings.TrimPrefix(id, "id: "), strings.TrimPrefix(data, "data: ")
			if id == "" || data == "" {
				return nil, errors.New("SSE event frame requires a nonempty id and data")
			}
			var value any
			if err := json.Unmarshal([]byte(data), &value); err != nil {
				return nil, err
			}
			return map[string]any{"id": id, "data": value}, nil
		case strings.HasPrefix(line, ":"):
			// Ignore keepalive comments.
		default:
			return nil, fmt.Errorf("unexpected SSE line %q", line)
		}
	}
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
