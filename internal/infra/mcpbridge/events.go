package mcpbridge

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	bridgeuc "github.com/n-r-w/subfleet/internal/usecase/bridge"
)

const (
	// eventField selects which kind of event the data represents.
	eventField = "event"

	// dataField contributes one line to an event payload.
	dataField = "data"

	// messageEvent is the SSE event type that carries MCP messages.
	messageEvent = "message"
)

// sseStream adapts an admitted HTTP SSE response body to usecase/bridge.Stream.
type sseStream struct {
	body io.ReadCloser                         // body is the open HTTP SSE response stream.
	next func() (jsonrpc.Message, error, bool) // next pulls the next decoded JSON-RPC message.
	stop func()                                // stop terminates the pull iterator.
}

var _ bridgeuc.Stream = (*sseStream)(nil)

// newSSEStream wraps an open SSE response body with pull-based JSON-RPC decoding.
func newSSEStream(body io.ReadCloser) *sseStream {
	next, stop := iter.Pull2(streamMessages(body))
	return &sseStream{
		body: body,
		next: next,
		stop: stop,
	}
}

// Next reads and converts the next unsolicited server frame from the SSE stream.
func (s *sseStream) Next() (bridgeuc.Frame, bool, error) {
	msg, err, ok := s.next()
	if !ok {
		return bridgeuc.Frame{}, false, nil
	}
	if err != nil {
		return bridgeuc.Frame{}, false, err
	}
	frame, convErr := toFrame(msg)
	if convErr != nil {
		return bridgeuc.Frame{}, false, convErr
	}
	return frame, true, nil
}

// Close releases the pull iterator and closes the underlying HTTP response body.
func (s *sseStream) Close() error {
	s.stop()
	return s.body.Close()
}

// streamMessages decodes the JSON-RPC payload of each complete SSE message event.
func streamMessages(reader io.Reader) iter.Seq2[jsonrpc.Message, error] {
	return func(yield func(jsonrpc.Message, error) bool) {
		scan := bufio.NewScanner(reader)
		scan.Buffer(nil, mcp.DefaultMaxEventSize)
		var payload bytes.Buffer
		var event string
		for scan.Scan() {
			line := scan.Text()
			if line == "" {
				if !emitEvent(event, payload.Bytes(), yield) {
					return
				}
				event = ""
				payload.Reset()
				continue
			}
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case eventField:
				event = value
			case dataField:
				if payload.Len()+len(value)+1 > mcp.DefaultMaxEventSize {
					yield(nil, errors.New("MCP SSE event exceeds the frame size limit"))
					return
				}
				payload.WriteString(value)
				payload.WriteByte('\n')
			}
		}
		if err := scan.Err(); err != nil {
			yield(nil, err)
		}
	}
}

// emitEvent skips non-message records and translates one payload into a JSON-RPC frame.
func emitEvent(event string, payload []byte, yield func(jsonrpc.Message, error) bool) bool {
	if (event != "" && event != messageEvent) || len(payload) <= 1 {
		return true
	}
	msg, err := jsonrpc.DecodeMessage(payload)
	if err != nil {
		yield(nil, fmt.Errorf("decode SSE message: %w", err))
		return false
	}
	return yield(msg, nil)
}
