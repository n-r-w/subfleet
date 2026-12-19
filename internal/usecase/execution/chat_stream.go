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
	first    DriverEvent
	text     strings.Builder
	deadline <-chan time.Time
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
	return a.beforeCommand(ctx)
}

// beforeCommand runs under the managed admission lock. A running pump offers
// a receipt for its next flush; a retired pump closes the channel instead.
func (a *chatActor) beforeCommand(ctx context.Context) error {
	if a == nil || a.barriers == nil {
		return nil
	}
	select {
	case flushed, ok := <-a.barriers:
		if !ok {
			return nil
		}
		return <-flushed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *chatActor) observe(ctx context.Context, e DriverEvent) error {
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

func (b *chatDeltas) matches(e DriverEvent, kind execution.OutputKind) bool {
	return b.first.HandleEpoch == e.HandleEpoch && b.first.AttemptID == e.AttemptID &&
		b.first.ItemID == e.ItemID && b.first.Progress.OrEmpty().Kind == kind
}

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
