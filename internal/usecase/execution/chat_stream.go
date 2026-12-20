package execution

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// maxThinkingNewlines caps consecutive newlines in normalized thinking output to one blank line.
const maxThinkingNewlines = 2

// chatDeltas belongs to the event pump. The first chunk sets the deadline so
// even continuous output becomes visible without waiting for a quiet period.
type chatDeltas struct {
	first    DriverEvent      // First buffered chunk providing metadata for the coalesced event.
	text     strings.Builder  // Concatenated delta text waiting to flush.
	deadline <-chan time.Time // Flush deadline armed when the first chunk arrives.
}

// thinkingStream normalizes thinking text across chunk boundaries by stripping leading
// or trailing whitespace lines and capping consecutive newlines at maxThinkingNewlines.
type thinkingStream struct {
	epoch     uint64          // Handle epoch owning the tracked thinking item.
	attempt   int64           // Attempt ID owning the tracked thinking item.
	itemID    string          // Native item ID currently being streamed.
	started   bool            // True after the first non-whitespace byte has been emitted.
	newlines  int             // Pending line breaks buffered before the next non-whitespace byte.
	pendingWS strings.Builder // Pending horizontal spaces/tabs buffered before non-whitespace text.
}

// matches reports whether an incoming thinking event belongs to the currently tracked item.
func (s *thinkingStream) matches(e DriverEvent) bool {
	return s.started && s.epoch == e.HandleEpoch && s.attempt == e.AttemptID && s.itemID == e.ItemID
}

// reset binds the stream to a new thinking item and clears buffered whitespace state.
func (s *thinkingStream) reset(e DriverEvent) {
	s.epoch = e.HandleEpoch
	s.attempt = e.AttemptID
	s.itemID = e.ItemID
	s.started = false
	s.newlines = 0
	s.pendingWS.Reset()
}

// push normalizes one thinking chunk against the stream's buffered whitespace state.
func (s *thinkingStream) push(chunk string) string {
	var out strings.Builder
	for i := 0; i < len(chunk); {
		switch chunk[i] {
		case '\r':
			if i+1 < len(chunk) && chunk[i+1] == '\n' {
				i++
			}
			i++
			s.noteNewline()
		case '\n':
			i++
			s.noteNewline()
		case ' ', '\t':
			if s.started {
				s.pendingWS.WriteByte(chunk[i])
			}
			i++
		default:
			if s.started {
				for range s.newlines {
					out.WriteByte('\n')
				}
				if s.pendingWS.Len() > 0 {
					out.WriteString(s.pendingWS.String())
				}
			}
			s.started = true
			s.newlines = 0
			s.pendingWS.Reset()
			out.WriteByte(chunk[i])
			i++
		}
	}
	return out.String()
}

// noteNewline records a line break after content has started, dropping trailing line spaces.
func (s *thinkingStream) noteNewline() {
	if !s.started {
		return
	}
	s.pendingWS.Reset()
	if s.newlines < maxThinkingNewlines {
		s.newlines++
	}
}

// normalizeThinking normalizes a complete non-delta thinking snapshot using the same rules as streaming.
func normalizeThinking(text string) string {
	var s thinkingStream
	return s.push(text)
}

// FlushManagedOutput commits prior observations before a bound tool invocation.
// The journal rechecks the binding in its own writer transaction.
func (s *Service) FlushManagedOutput(ctx context.Context, binding delegation.ManagedBinding) error {
	m := &s.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.handles[binding.Owner]
	if a == nil || a.epoch != binding.Epoch {
		return nil
	}
	return m.flushLocked(ctx, a.barriers)
}

// beforeCommand returns with the registry locked for admission against the
// generation just flushed. A replacement has its own output barrier.
func (m *managedRuntime) beforeCommand(ctx context.Context, id string) error {
	for {
		a := m.handles[id]
		if a == nil {
			return nil
		}
		if err := m.flushLocked(ctx, a.barriers); err != nil {
			return err
		}
		if m.handles[id] == a {
			return nil
		}
	}
}

// Snapshot the pump channel under the registry lock, but never hold that lock
// during the rendezvous or output write. A retired pump closes the channel.
func (m *managedRuntime) flushLocked(ctx context.Context, barriers <-chan (<-chan error)) error {
	if barriers == nil {
		return nil
	}
	m.mu.Unlock()
	defer m.mu.Lock()
	select {
	case flushed, ok := <-barriers:
		if !ok {
			return nil
		}
		return <-flushed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// normalizeThinkingEvent normalizes thinking output text and reports whether the event should proceed.
func (a *chatActor) normalizeThinkingEvent(e DriverEvent, delta bool) (DriverEvent, bool) {
	p, ok := e.Progress.Get()
	if e.Kind != Output || !ok || p.Kind != execution.Thinking {
		return e, true
	}
	if delta {
		if !a.thinking.matches(e) {
			a.thinking.reset(e)
		}
		p.Text = a.thinking.push(p.Text)
		if p.Text == "" {
			return e, false
		}
	} else {
		p.Text = normalizeThinking(p.Text)
		a.thinking = thinkingStream{}
	}
	e.Progress = mo.Some(p)
	return e, true
}

// observe coalesces contiguous text or thinking deltas until the flush deadline or a non-matching event.
func (a *chatActor) observe(ctx context.Context, e DriverEvent) error {
	p, ok := e.Progress.Get()
	delta := e.Kind == Output && e.Delta && e.Ack == nil && ok &&
		(p.Kind == execution.Text || p.Kind == execution.Thinking)
	e, keep := a.normalizeThinkingEvent(e, delta)
	if !keep {
		return nil
	}
	p = e.Progress.OrEmpty()
	b := &a.deltas
	if !delta || !b.matches(e, p.Kind) {
		if err := a.flush(ctx); err != nil {
			return err
		}
	}
	if !delta {
		return a.event(ctx, e)
	}
	if b.deadline == nil {
		const window = 50 * time.Millisecond
		b.first = e
		b.deadline = time.After(window)
	}
	b.text.WriteString(p.Text)
	return nil
}

// matches reports whether an incoming delta belongs to the currently buffered output item.
func (b *chatDeltas) matches(e DriverEvent, kind execution.OutputKind) bool {
	return b.first.HandleEpoch == e.HandleEpoch && b.first.AttemptID == e.AttemptID &&
		b.first.ItemID == e.ItemID && b.first.Progress.OrEmpty().Kind == kind
}

// flush commits buffered delta text and ignores stale-handle rejections so barriers proceed.
func (a *chatActor) flush(ctx context.Context) error {
	b := &a.deltas
	if b.deadline == nil {
		return nil
	}
	e := b.first
	p := e.Progress.OrEmpty()
	p.Text = b.text.String()
	e.Progress = mo.Some(p)
	*b = chatDeltas{}
	// Stale, unacknowledged observations must not deny a subsequent barrier.
	if err := a.event(ctx, e); !errors.Is(err, ErrStaleHandle) {
		return err
	}
	return nil
}
