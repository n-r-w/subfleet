package watch

import (
	"errors"
	"slices"

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

// listView determines which collection receives input in the discovery pane.
type listView uint8

const (
	sessionsView listView = iota // sessionsView selects journals.
	runsView                     // runsView shows workflow progress.
	errorsView                   // errorsView shows recent operation failures.
)

// workflowPane keeps the selected item and detail page independent of the journal.
type workflowPane[T any] struct {
	// loaded reports whether at least one refresh has completed.
	loaded bool
	// items holds the latest fetched collection.
	items []T
	// index and top track the selected item and detail scroll offset.
	index, top int
	// err stores the most recent refresh error, if any.
	err error
}

// apply retains the selected record across reordering and transient failures.
func (p *workflowPane[T]) apply(items []T, err error, same func(*T, *T) bool) {
	p.loaded, p.err = true, err
	if err != nil && !errors.Is(err, ErrDenied) {
		return
	}
	previous := p.items
	p.items = items
	if len(previous) > 0 {
		if i := slices.IndexFunc(items, func(item T) bool { return same(&previous[p.index], &item) }); i >= 0 {
			p.index = i
			return
		}
	}
	p.index, p.top = 0, 0
}

// move changes the inspected item without selecting a linked session.
func (p *workflowPane[T]) move(delta int) {
	if i := p.index + delta; i >= 0 && i < len(p.items) {
		p.index, p.top = i, 0
	}
}

// page advances by a pane of details from the visible position after resizing.
func (p *workflowPane[T]) page(delta int, b bounds, rows []string) {
	p.top = detailRange(p.top, b.innerHeight(), len(rows)).page(delta)
}

// lines colors the visible details and reports the scroll range for the frame.
func (p *workflowPane[T]) lines(b bounds, colors *theme.Theme, rows []string) ([]string, viewRange) {
	v := detailRange(p.top, b.innerHeight(), len(rows))
	shown := rows[v.top:min(v.top+v.capacity, v.total)]
	for i, line := range shown {
		color := theme.ToneText
		if v.top+i == 0 {
			color = theme.ToneAccent
		}
		shown[i] = colors.Tint(line, color)
	}
	return shown, v
}
