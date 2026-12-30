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

// chatDeltas belongs to the event pump. The first chunk sets the deadline so
// even continuous output becomes visible without waiting for a quiet period.
type chatDeltas struct {
	first    DriverEvent      // First buffered chunk providing metadata for the coalesced event.
	text     strings.Builder  // Concatenated delta text waiting to flush.
	deadline <-chan time.Time // Flush deadline armed when the first chunk arrives.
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

// observe coalesces contiguous deltas and drains the previous item before replacing its stream state.
func (a *chatActor) observe(ctx context.Context, e DriverEvent) error {
	// Telemetry does not interrupt output coalescing or prove prompt acceptance.
	if e.Kind == BackgroundProgressChanged || e.Kind == StartupStatusChanged {
		return a.event(ctx, e)
	}
	p, ok := e.Progress.Get()
	delta := e.Kind == Output && e.Delta && e.Ack == nil && ok &&
		(p.Kind == execution.Text || p.Kind == execution.Thinking)
	b := &a.deltas
	if !delta || !b.matches(e, p.Kind) {
		if err := a.flush(ctx); err != nil {
			return err
		}
	}
	if !delta {
		return a.event(ctx, a.normalizeReplacement(e))
	}
	if b.deadline == nil {
		const window = 50 * time.Millisecond
		b.first = e
		b.deadline = time.After(window)
	}
	b.text.WriteString(p.Text)
	return nil
}

// normalizeReplacement gives final thinking on BlockClosed the same treatment as ordinary output.
func (a *chatActor) normalizeReplacement(e DriverEvent) DriverEvent {
	p, ok := e.Progress.Get()
	if (e.Kind == Output || e.Kind == BlockClosed) && ok && p.Kind == execution.Thinking {
		p.Text = normalizeThinking(p.Text)
		a.thinking = thinkingStream{}
		e.Progress = mo.Some(p)
	}
	return e
}

// matches reports whether an incoming delta belongs to the currently buffered output item.
func (b *chatDeltas) matches(e DriverEvent, kind execution.OutputKind) bool {
	return b.first.HandleEpoch == e.HandleEpoch && b.first.AttemptID == e.AttemptID &&
		b.first.ItemID == e.ItemID && b.first.Progress.OrEmpty().Kind == kind
}

// flushReady publishes the resolved delta prefix at a display deadline.
func (a *chatActor) flushReady(ctx context.Context) error {
	return a.commitDeltas(ctx, false)
}

// flush drains even unmatched delimiters before changing items or acknowledging a barrier.
func (a *chatActor) flush(ctx context.Context) error {
	return a.commitDeltas(ctx, true)
}

// commitDeltas keeps unresolved text bound to its original item between display deadlines.
func (a *chatActor) commitDeltas(ctx context.Context, final bool) error {
	b := &a.deltas
	if b.deadline == nil && a.thinking.pending == "" {
		return nil
	}
	e := b.first
	p := e.Progress.OrEmpty()
	p.Text = b.text.String()
	*b = chatDeltas{}
	if p.Kind == execution.Thinking {
		if !a.thinking.matches(e) {
			a.thinking.reset(e)
		}
		p.Text = a.thinking.push(p.Text, final)
		if a.thinking.pending != "" {
			b.first = e
		}
		if p.Text == "" {
			return nil
		}
	}
	e.Progress = mo.Some(p)
	// Stale, unacknowledged observations must not deny a subsequent barrier.
	if err := a.event(ctx, e); !errors.Is(err, ErrStaleHandle) {
		return err
	}
	return nil
}
