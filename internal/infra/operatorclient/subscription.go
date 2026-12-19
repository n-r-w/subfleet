package operatorclient

import (
	"bufio"
	"context"
	"errors"
	"io"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	watchuc "github.com/n-r-w/subfleet/internal/usecase/watch"
)

// replayBatch limits the number of replay records processed in one terminal update.
const replayBatch = 64

// Subscription identifies a cancelable SSE journal reader independent of the selected session ID.
type Subscription struct {
	cancel context.CancelFunc // cancel aborts the SSE HTTP request and background reader.
	queue  chan delivery      // queue buffers decoded events, admission signals, and terminal errors.
}

var _ watchuc.Subscription = (*Subscription)(nil)

// delivery carries one SSE frame, a quiet-journal admission signal, or a terminal stream error.
type delivery struct {
	event mo.Option[execution.HistoryEvent] // event holds a decoded frame; None with nil err signals admission.
	err   error                             // err carries a terminal stream error when non-nil.
}

// Subscribe opens and incrementally reads the SSE history in a background goroutine.
func (c *Client) Subscribe(ctx context.Context, sessionID string, afterSeq int64) watchuc.Subscription {
	ctx, cancel := context.WithCancel(ctx)
	s := &Subscription{
		cancel: cancel,
		queue:  make(chan delivery, replayBatch),
	}
	go func() {
		defer close(s.queue)
		_ = s.send(ctx, delivery{
			event: mo.None[execution.HistoryEvent](),
			err:   c.readJournal(ctx, s, sessionID, afterSeq),
		})
	}()
	return s
}

// Close cancels the underlying SSE stream request and releases its background reader.
func (s *Subscription) Close() {
	if s != nil && s.cancel != nil {
		s.cancel()
	}
}

// readJournal releases the HTTP body on completion, including immediately after cancellation.
func (c *Client) readJournal(ctx context.Context, target *Subscription, id string, after int64) (err error) {
	body, err := c.journal(ctx, id, after)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, body.Close()) }()
	if !target.send(ctx, delivery{}) {
		return ctx.Err()
	}
	reader := bufio.NewReader(body)
	for {
		event, readErr := readEvent(reader)
		if readErr != nil {
			return readErr
		}
		if !target.send(ctx, delivery{
			event: mo.Some(event),
			err:   nil,
		}) {
			return ctx.Err()
		}
	}
}

// send delivers a result without holding a canceled reader open behind a full queue.
func (s *Subscription) send(ctx context.Context, item delivery) bool {
	select {
	case s.queue <- item:
		return true
	case <-ctx.Done():
		return false
	}
}

// Receive waits for one delivery and drains a bounded batch of already-available events.
func (s *Subscription) Receive() watchuc.Batch {
	batch := watchuc.Batch{
		Events:   nil,
		Admitted: false,
		Err:      nil,
		Closed:   false,
	}
	item, ok := <-s.queue
	for {
		if !ok {
			batch.Err = io.EOF
			batch.Closed = true
			return batch
		}
		if item.err != nil {
			batch.Err = item.err
			return batch
		}
		event, present := item.event.Get()
		if !present {
			batch.Admitted = true
			return batch
		}
		batch.Events = append(batch.Events, event)
		if len(batch.Events) == replayBatch {
			return batch
		}
		select {
		case item, ok = <-s.queue:
		default:
			return batch
		}
	}
}
