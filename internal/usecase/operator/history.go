package operator

import (
	"context"
	"fmt"
	"io"
	"math"

	"github.com/samber/mo"

	controller "github.com/n-r-w/subfleet-go/internal/controller/http"
	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

// historyPageSize bounds a single reader transaction and the records staged for a client.
const historyPageSize = 64

// history reads bounded pages and uses notifications only to know when to read again.
type history struct {
	service *Service
	caller  mo.Option[string]
	live    bool
	cursor  EventQuery
	scope   Scope
	wake    <-chan struct{}
	policy  <-chan struct{}
	release func()
	page    []state.HistoryEvent
}

var _ controller.HistoryStream = (*history)(nil)

// OpenHistory binds the scope and captures the committed snapshot boundary before any bytes are sent.
func (s *Service) OpenHistory(ctx context.Context, req controller.HistoryRequest) (controller.HistoryStream, error) {
	policy := s.policyChanges()
	caller, scope, err := s.resolveScope(ctx, req.Selection)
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
		caller:  caller,
		live:    req.Live,
		cursor: EventQuery{
			ID:    req.ID,
			After: req.After,
			Upper: math.MaxInt64,
			Limit: historyPageSize,
		},
		scope:   scope,
		wake:    wake,
		policy:  policy,
		release: release,
		page:    nil,
	}
	boundary, err := h.boundary(ctx)
	if err == nil && req.Live {
		err = h.recheckPolicy(ctx)
	}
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
	}
}

// Next returns the next committed record, blocking only at the live tail.
func (h *history) Next(ctx context.Context) (state.HistoryEvent, error) {
	for {
		if err := ctx.Err(); err != nil {
			return state.HistoryEvent{}, err
		}
		if h.live {
			if err := h.recheckPolicy(ctx); err != nil {
				return state.HistoryEvent{}, err
			}
		}
		if len(h.page) != 0 {
			event := h.page[0]
			h.page[0] = state.HistoryEvent{}
			h.page = h.page[1:]
			h.cursor.After = event.Seq
			return event, nil
		}
		if h.cursor.After < h.cursor.Upper {
			page, err := h.service.repo.ReadEventPage(ctx, h.cursor)
			if err != nil {
				return state.HistoryEvent{}, err
			}
			if len(page) != 0 {
				h.page = page
				continue
			}
		}
		if !h.live {
			return state.HistoryEvent{}, io.EOF
		}
		select {
		case <-ctx.Done():
		case <-h.policy:
		case <-h.wake:
		}
	}
}

// recheckPolicy refreshes the same bound caller before returning even already buffered events.
func (h *history) recheckPolicy(ctx context.Context) error {
	for {
		select {
		case <-h.policy:
			next := h.service.policyChanges()
			scope, err := h.service.bindScope(h.scope, h.caller)
			if err != nil {
				return err
			}
			h.scope = scope
			if _, visibilityErr := h.boundary(ctx); visibilityErr != nil {
				return visibilityErr
			}
			h.policy = next
		default:
			return nil
		}
	}
}
