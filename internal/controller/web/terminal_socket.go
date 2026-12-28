package web

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/samber/mo"
	"golang.org/x/sync/errgroup"
)

// Terminal WebSocket framing and connection bounds.
const (
	terminalReadLimit      = 256 << 10
	terminalInputQueue     = 16
	terminalWriteTimeout   = 5 * time.Second
	terminalPingInterval   = 20 * time.Second
	terminalResizeFrame    = "resize"
	terminalReplayEndFrame = "replay_end"
	terminalExitFrame      = "exit"
	terminalErrorFrame     = "error"
	terminalColsParam      = "cols"
	terminalRowsParam      = "rows"
	terminalIDParam        = "id"
)

// terminalControl is a text frame in the terminal protocol.
type terminalControl struct {
	// Type distinguishes resize, replay completion, exit, and error messages.
	Type string `json:"type"`
	// Cols is the requested character width on resize.
	Cols int32 `json:"cols,omitzero"`
	// Rows is the requested character height on resize.
	Rows int32 `json:"rows,omitzero"`
	// ExitCode is included even for a successful (zero) exit.
	ExitCode *int `json:"exit_code,omitempty"`
	// Error contains the diagnostic for an unsuccessful operation.
	Error string `json:"error,omitempty"`
}

// serveTerminalSocket verifies the browser authority before interacting with a terminal.
func (s *Service) serveTerminalSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(terminalReadLimit)
	ctx := r.Context()
	size, err := socketSize(r.URL.Query())
	if err != nil {
		_ = sendTerminalError(ctx, conn, err)
		return
	}
	if s.terminals == nil {
		_ = sendTerminalError(ctx, conn, ErrTerminalShutdown)
		return
	}
	a, err := s.terminals.AttachTerminal(ctx, r.PathValue(terminalIDParam), size)
	if err != nil {
		_ = sendTerminalError(ctx, conn, err)
		return
	}
	defer a.Detach()
	bridgeTerminal(ctx, conn, a)
}

// socketSize parses optional dimensions without performing any PTY resize.
func socketSize(query url.Values) (mo.Option[TerminalSize], error) {
	if !query.Has(terminalColsParam) && !query.Has(terminalRowsParam) {
		return mo.None[TerminalSize](), nil
	}
	cols, err := socketDimension(query, terminalColsParam)
	if err != nil {
		return mo.None[TerminalSize](), err
	}
	rows, err := socketDimension(query, terminalRowsParam)
	if err != nil {
		return mo.None[TerminalSize](), err
	}
	return mo.Some(TerminalSize{
		Cols: cols,
		Rows: rows,
	}), nil
}

// socketDimension rejects malformed or nonpositive explicit grid dimensions.
func socketDimension(query url.Values, key string) (int32, error) {
	if !query.Has(key) {
		return 0, nil
	}
	n, err := strconv.ParseInt(query.Get(key), 10, 32)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%w: %s must be a positive integer", ErrTerminalInvalidInput, key)
	}
	return int32(n), nil
}

// terminalInput is one ordered client frame waiting to be dispatched.
type terminalInput struct {
	// kind is the WebSocket framing mode.
	kind websocket.MessageType
	// data is the message owned by this queue.
	data []byte
}

// bridgeTerminal joins all I/O when the client disconnects or daemon ownership is revoked.
func bridgeTerminal(ctx context.Context, conn *websocket.Conn, a TerminalAttachment) {
	group, ctx := errgroup.WithContext(ctx)
	input := make(chan terminalInput, terminalInputQueue)
	var queued atomic.Int64
	group.Go(func() error {
		select {
		case <-a.Done():
			return ErrTerminalDetached
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	group.Go(func() error { return readTerminalFrames(ctx, conn, input, &queued) })
	group.Go(func() error { return dispatchTerminalInput(ctx, conn, a, input, &queued) })
	group.Go(func() error { return writeTerminalFrames(ctx, conn, a) })
	group.Go(func() error { return pingTerminal(ctx, conn) })
	_ = group.Wait() // Connection failure detaches the view, not the shell.
}

// readTerminalFrames keeps receiving network control frames even when the PTY stops consuming stdin.
func readTerminalFrames(
	ctx context.Context,
	conn *websocket.Conn,
	input chan<- terminalInput,
	queued *atomic.Int64,
) error {
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if queued.Add(int64(len(data))) <= terminalReadLimit {
			select {
			case input <- terminalInput{
				kind: kind,
				data: data,
			}:
				continue
			default:
			}
		}
		// Refuse to accumulate unbounded paste data for a shell that is not reading.
		err = errors.New("terminal input backlog is full")
		return errors.Join(err, sendTerminalError(ctx, conn, err))
	}
}

// dispatchTerminalInput applies client input in order without holding up the WebSocket reader.
func dispatchTerminalInput(
	ctx context.Context,
	conn *websocket.Conn,
	a TerminalAttachment,
	input <-chan terminalInput,
	queued *atomic.Int64,
) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame := <-input:
			queued.Add(-int64(len(frame.data)))
			var err error
			switch frame.kind {
			case websocket.MessageBinary:
				err = a.Write(ctx, frame.data)
			case websocket.MessageText:
				err = resizeTerminal(ctx, a, frame.data)
			}
			if err == nil || errors.Is(err, ErrTerminalExited) {
				continue
			}
			if ctx.Err() != nil || errors.Is(err, ErrTerminalDetached) {
				return err
			}
			if sendErr := sendTerminalError(ctx, conn, err); sendErr != nil {
				return sendErr
			}
		}
	}
}

// resizeTerminal validates a client text frame before changing the grid.
func resizeTerminal(ctx context.Context, a TerminalAttachment, data []byte) error {
	var message terminalControl
	if err := json.Unmarshal(data, &message); err != nil {
		return errors.Join(ErrTerminalInvalidInput, err)
	}
	if message.Type != terminalResizeFrame || message.Cols <= 0 || message.Rows <= 0 {
		return ErrTerminalInvalidInput
	}
	return a.Resize(ctx, TerminalSize{
		Cols: message.Cols,
		Rows: message.Rows,
	})
}

// writeTerminalFrames serializes replay, live output, and the final exit notification.
func writeTerminalFrames(ctx context.Context, conn *websocket.Conn, a TerminalAttachment) error {
	if replay := a.Replay(); len(replay) > 0 {
		if err := writeTerminalFrame(ctx, conn, websocket.MessageBinary, replay); err != nil {
			return err
		}
	}
	// Even an empty replay needs a boundary so the client can enable live input.
	if err := writeTerminalControl(ctx, conn, terminalControl{
		Type:     terminalReplayEndFrame,
		Cols:     0,
		Rows:     0,
		ExitCode: nil,
		Error:    "",
	}); err != nil {
		return err
	}
	if a.Exited().IsSome() {
		if err := sendTerminalExit(ctx, conn, a.Exited()); err != nil {
			return err
		}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-a.Events():
			if !ok {
				return ErrTerminalDetached
			}
			if ev.ExitCode.IsSome() {
				if err := sendTerminalExit(ctx, conn, ev.ExitCode); err != nil {
					return err
				}
			} else if err := writeTerminalFrame(ctx, conn, websocket.MessageBinary, ev.Output); err != nil {
				return err
			}
		}
	}
}

// sendTerminalExit sends the exit status after all preceding output.
func sendTerminalExit(ctx context.Context, conn *websocket.Conn, code mo.Option[int]) error {
	return writeTerminalControl(ctx, conn, terminalControl{
		Type:     terminalExitFrame,
		Cols:     0,
		Rows:     0,
		ExitCode: code.ToPointer(),
		Error:    "",
	})
}

// sendTerminalError reports input or attachment errors without implying process exit.
func sendTerminalError(ctx context.Context, conn *websocket.Conn, err error) error {
	return writeTerminalControl(ctx, conn, terminalControl{
		Type:     terminalErrorFrame,
		Cols:     0,
		Rows:     0,
		ExitCode: nil,
		Error:    err.Error(),
	})
}

// writeTerminalControl encodes one JSON text frame.
func writeTerminalControl(ctx context.Context, conn *websocket.Conn, msg terminalControl) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return writeTerminalFrame(ctx, conn, websocket.MessageText, data)
}

// writeTerminalFrame bounds socket backpressure independently of PTY input.
func writeTerminalFrame(ctx context.Context, conn *websocket.Conn, kind websocket.MessageType, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, terminalWriteTimeout)
	defer cancel()
	return conn.Write(ctx, kind, data)
}

// pingTerminal detects dead peers even while the shell is idle.
func pingTerminal(ctx context.Context, conn *websocket.Conn) error {
	ticker := time.NewTicker(terminalPingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, terminalWriteTimeout)
			err := conn.Ping(pingCtx)
			cancel()
			if err != nil {
				return err
			}
		}
	}
}
