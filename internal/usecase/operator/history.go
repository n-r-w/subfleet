package operator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	controller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// historyPageSize bounds a single reader transaction and the records staged for a client.
const historyPageSize = 64

// history reads bounded pages and uses notifications only to know when to read again.
type history struct {
	service *Service

	// live reports whether the stream stays open waiting for new events at the tail.
	live bool
	// cursor tracks the session ID, last delivered sequence, upper bound, and page size.
	cursor EventQuery
	// scope restricts history visibility to the caller's resolved filter.
	scope Scope
	// wake receives coalesced commit notifications when live is true.
	wake <-chan struct{}
	// checkTail remembers a wake across per-read keepalive deadlines until storage is checked.
	checkTail bool

	// release unsubscribes wake from the live source when the stream closes.
	release func()
	// page buffers the remaining events from the latest repository read.
	page []execution.HistoryEvent
}

var _ controller.HistoryStream = (*history)(nil)

// OpenHistory binds the scope and captures the committed snapshot boundary before any bytes are sent.
func (s *Service) OpenHistory(ctx context.Context, req controller.HistoryRequest) (controller.HistoryStream, error) {
	scope, err := s.resolveScope(ctx, req.Selection)
	if err != nil {
		return nil, err
	}
	var wake <-chan struct{}
	var release func()
	if req.Live {
		wake, release = s.source.SubscribeHistory(req.ID)
	}
	h := &history{
		service: s,

		live: req.Live,
		cursor: EventQuery{
			ID:    req.ID,
			After: req.After,
			Upper: math.MaxInt64,
			Limit: historyPageSize,
		},
		scope:     scope,
		wake:      wake,
		checkTail: false,

		release: release,
		page:    nil,
	}
	boundary, err := h.boundary(ctx)
	if err != nil {
		h.Close()
		return nil, err
	}
	if !req.Live {
		h.cursor.Upper = boundary
	}
	return h, nil
}

// boundary finds the last committed sequence without leaking the existence of an invisible session.
func (h *history) boundary(ctx context.Context) (int64, error) {
	result, err := h.service.repo.FindHistoryBoundary(ctx, h.cursor.ID, h.scope)
	if err != nil {
		return 0, err
	}
	if upper, ok := result.Get(); ok {
		return upper, nil
	}
	return 0, fmt.Errorf("%w: %q", controller.ErrUnknownSession, h.cursor.ID)
}

// Close removes the stream's manager subscription.
func (h *history) Close() {
	if h.release != nil {
		h.release()
		h.release = nil
	}
}

// Next returns the next committed record, blocking only at the live tail.
func (h *history) Next(ctx context.Context) (execution.HistoryEvent, error) {
	for {
		if err := ctx.Err(); err != nil {
			return execution.HistoryEvent{}, err
		}

		if len(h.page) != 0 {
			event := h.page[0]
			h.page[0] = execution.HistoryEvent{}
			h.page = h.page[1:]
			h.cursor.After = event.Seq
			return event, nil
		}
		if h.cursor.After < h.cursor.Upper {
			page, err := h.service.repo.ReadEventPage(ctx, h.cursor)
			if err != nil {
				return execution.HistoryEvent{}, err
			}
			if len(page) != 0 {
				h.checkTail = false
				h.page = page
				continue
			}
		}
		if !h.live {
			return execution.HistoryEvent{}, io.EOF
		}
		if h.checkTail {
			// A wake without an event can be a deletion or a non-history change.
			_, err := h.boundary(ctx)
			if errors.Is(err, controller.ErrUnknownSession) {
				h.Close()
				h.live = false
				h.cursor.Upper = h.cursor.After
				return execution.HistoryEvent{}, io.EOF
			}
			if err != nil {
				return execution.HistoryEvent{}, err
			}
			h.checkTail = false
		}
		select {
		case <-ctx.Done():
		case <-h.wake:
			h.checkTail = true
		}
	}
}
