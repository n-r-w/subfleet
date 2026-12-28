package terminal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/armon/circbuf"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// Output chunk, queue, and drain bounds.
const (
	terminalChunk   = 4096
	attachmentQueue = 64
	drainGrace      = 200 * time.Millisecond
)

// session owns a shell's replay and at most one interactive attachment.
type session struct {
	// scope is immutable for the life of this session.
	scope scope
	// info is immutable launch metadata; exit status is stored separately.
	info web.TerminalSession
	proc PTYProcess
	// retired is protected by the owning registry mutex.
	retired bool
	// mu serializes stream fanout, exit publication, and attachment ownership.
	mu sync.Mutex
	// ring retains bounded raw output for reconnects.
	ring *circbuf.Buffer
	// active is the current view, if any.
	active *attachment
	// exitCode becomes visible only after the output drain.
	exitCode mo.Option[int]
	// leaderExited prevents an attach resize from racing a closing master during output drain.
	leaderExited bool
	// done closes once the reader, reaper, and master have settled.
	done chan struct{}
}

// newSession initializes the shell's retained output state.
func newSession(key scope, info web.TerminalSession, proc PTYProcess, ring *circbuf.Buffer) *session {
	return &session{
		scope:        key,
		info:         info,
		proc:         proc,
		retired:      false,
		mu:           sync.Mutex{},
		ring:         ring,
		active:       nil,
		exitCode:     mo.None[int](),
		leaderExited: false,
		done:         make(chan struct{}),
	}
}

// snapshot returns metadata with the last published process state.
func (s *session) snapshot() web.TerminalSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	info := s.info
	if s.exitCode.IsSome() {
		info.Status, info.ExitCode = web.TerminalExited, s.exitCode
	}
	return info
}

// run drains output before recording a single exit event.
func (s *session) run(ctx context.Context) {
	drained := make(chan struct{})
	go func() { defer close(drained); s.readOutput(ctx) }()
	go func() {
		defer close(s.done)
		code, waitErr := s.proc.Wait()
		s.mu.Lock()
		s.leaderExited = true
		s.mu.Unlock()
		timer := time.NewTimer(drainGrace)
		defer timer.Stop()
		select {
		case <-drained:
		case <-timer.C:
			// A stray slave holder cannot delay exit notification indefinitely.
			if err := s.proc.Close(); err != nil {
				slog.ErrorContext(ctx, "close undrained terminal", "error", err)
			}
			<-drained
		}
		if err := errors.Join(waitErr, s.proc.Close()); err != nil {
			slog.ErrorContext(ctx, "settle terminal process", "terminal_id", s.info.ID, "error", err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.exitCode = mo.Some(code)
		s.send(web.TerminalEvent{
			Output:   nil,
			ExitCode: s.exitCode,
		})
	}()
}

// readOutput continuously retains output even while no view is attached.
func (s *session) readOutput(ctx context.Context) {
	buf := make([]byte, terminalChunk)
	for {
		n, err := s.proc.Read(buf)
		if n > 0 {
			s.mu.Lock()
			_, _ = s.ring.Write(buf[:n]) // circbuf overwrites old bytes and never fails.
			if s.active != nil {
				s.send(web.TerminalEvent{
					Output:   bytes.Clone(buf[:n]),
					ExitCode: mo.None[int](),
				})
			}
			s.mu.Unlock()
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				slog.WarnContext(ctx, "read terminal output", "terminal_id", s.info.ID, "error", err)
			}
			return
		}
	}
}

// send requires the session lock and invalidates a stalled subscriber instead of blocking the reader.
func (s *session) send(event web.TerminalEvent) {
	if s.active == nil {
		return
	}
	select {
	case s.active.events <- event:
	default:
		s.invalidate()
	}
}

// attach snapshots retained output, applies the optional initial size, and takes ownership atomically.
func (s *session) attach(size mo.Option[web.TerminalSize]) (*attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dims, ok := size.Get(); ok && !s.leaderExited {
		if err := s.proc.Resize(dims.Dimensions()); err != nil {
			return nil, err
		}
	}
	s.invalidate()
	a := &attachment{
		session:     s,
		replay:      bytes.Clone(s.ring.Bytes()),
		events:      make(chan web.TerminalEvent, attachmentQueue),
		done:        make(chan struct{}),
		writeMu:     sync.Mutex{},
		cancelWrite: nil,
	}
	// An already published exit follows replay through the same stream as a live exit.
	if s.exitCode.IsSome() {
		a.events <- web.TerminalEvent{
			Output:   nil,
			ExitCode: s.exitCode,
		}
	}
	s.active = a
	return a, nil
}

// revoke invalidates the current subscriber without stopping the reader.
func (s *session) revoke() { s.mu.Lock(); defer s.mu.Unlock(); s.invalidate() }

// invalidate requires the session lock and releases both bridge directions.
func (s *session) invalidate() {
	if s.active == nil {
		return
	}
	if s.active.cancelWrite != nil {
		s.active.cancelWrite()
	}
	close(s.active.done)
	close(s.active.events)
	s.active = nil
}

// attachment is a revocable handle to one replay snapshot and live output stream.
type attachment struct {
	session *session
	// replay is immutable output captured at attach time.
	replay []byte
	// events buffers ordered output and the final exit.
	events chan web.TerminalEvent
	// done broadcasts loss of ownership.
	done chan struct{}
	// writeMu serializes submitted writes without blocking the session lock on PTY I/O.
	writeMu sync.Mutex
	// cancelWrite interrupts pending stdin and is guarded by the session lock.
	cancelWrite context.CancelFunc
}

// Verify that an attachment can be consumed by the Web bridge.
var _ web.TerminalAttachment = (*attachment)(nil)

// Replay returns output retained before the first live event.
func (a *attachment) Replay() []byte { return a.replay }

// Events returns ordered terminal output and exit events after replay.
func (a *attachment) Events() <-chan web.TerminalEvent { return a.events }

// Done closes when the view loses ownership.
func (a *attachment) Done() <-chan struct{} { return a.done }

// Write sends input while allowing supersession to cancel a blocked write.
func (a *attachment) Write(ctx context.Context, data []byte) error {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	s := a.session
	s.mu.Lock()
	if err := a.checkActive(); err != nil {
		s.mu.Unlock()
		return err
	}
	writeCtx, cancel := context.WithCancel(ctx)
	a.cancelWrite = cancel
	s.mu.Unlock()
	defer cancel()
	n, err := s.proc.Write(writeCtx, data)
	s.mu.Lock()
	a.cancelWrite = nil
	s.mu.Unlock()
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

// Resize updates the character grid of the active view.
func (a *attachment) Resize(ctx context.Context, size web.TerminalSize) error {
	s := a.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.checkActive(); err != nil {
		return err
	}
	return s.proc.Resize(size.Dimensions())
}

// Detach releases the view only if it still owns the terminal.
func (a *attachment) Detach() {
	s := a.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == a {
		s.invalidate()
	}
}

// checkActive requires the session lock.
func (a *attachment) checkActive() error {
	if a.session.active != a {
		return web.ErrTerminalDetached
	}
	if a.session.leaderExited {
		return web.ErrTerminalExited
	}
	return nil
}
