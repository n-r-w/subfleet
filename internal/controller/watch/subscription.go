package watch

import (
	"bufio"
	"context"
	"errors"
	"io"

	tea "charm.land/bubbletea/v2"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
)

// replayBatch limits the number of replay records processed in one terminal update.
const replayBatch = 64

// subscription identifies a cancelable reader independent of the selected session ID.
type subscription struct {
	cancel context.CancelFunc
	queue  chan delivery
}

// An empty delivery confirms admission even when the resumed journal is quiet.
type delivery struct {
	event mo.Option[operator.HistoryEvent]
	err   error
}

// received collects ready events from one reader for a terminal update.
type received struct {
	stream *subscription
	events []operator.HistoryEvent
	err    error
}

// subscribe opens and incrementally reads the SSE history in a background goroutine.
func (c client) subscribe(ctx context.Context, id string, after int64) *subscription {
	ctx, cancel := context.WithCancel(ctx)
	s := &subscription{
		cancel: cancel,
		queue:  make(chan delivery, replayBatch),
	}
	go func() {
		defer close(s.queue)
		_ = s.send(ctx, delivery{
			event: mo.None[operator.HistoryEvent](),
			err:   c.readJournal(ctx, s, id, after),
		})
	}()
	return s
}

// readJournal releases the HTTP body on completion, including immediately after cancellation.
func (c client) readJournal(ctx context.Context, target *subscription, id string, after int64) (err error) {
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
func (s *subscription) send(ctx context.Context, item delivery) bool {
	select {
	case s.queue <- item:
		return true
	case <-ctx.Done():
		return false
	}
}

// receive waits for one event and drains a bounded batch of already-available events.
func (s *subscription) receive() tea.Msg {
	msg := received{
		stream: s,
		events: nil,
		err:    nil,
	}
	item, ok := <-s.queue
	for {
		if !ok {
			msg.err = io.EOF
			return msg
		}
		if item.err != nil {
			msg.err = item.err
			return msg
		}
		event, present := item.event.Get()
		if !present {
			return msg
		}
		msg.events = append(msg.events, event)
		if len(msg.events) == replayBatch {
			return msg
		}
		select {
		case item, ok = <-s.queue:
		default:
			return msg
		}
	}
}
