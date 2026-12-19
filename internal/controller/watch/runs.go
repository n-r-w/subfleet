package watch

import (
	"fmt"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/watch/render"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// runItemRows gives each run a compact two-line summary in the left list.
const runItemRows = 2

// runsDue schedules another run refresh independently of the session list.
type runsDue struct{}

// runCollection carries one completed workflow query.
type runCollection struct {
	// runs holds the fetched workflow runs when err is nil.
	runs []viewdata.WorkflowRun
	// err reports a failed workflow runs query.
	err error
}

// runPane shows the runs list on the left and the selected run's chronology on the right.
type runPane struct {
	workflowPane[viewdata.WorkflowRun]
}

// sameRun identifies a run even when its status or revision changes.
func sameRun(a, b *viewdata.WorkflowRun) bool { return a.RunID == b.RunID }

// selected returns the currently highlighted run, if any.
func (p *runPane) selected() (*viewdata.WorkflowRun, bool) {
	if len(p.items) == 0 || p.index < 0 || p.index >= len(p.items) {
		return nil, false
	}
	return &p.items[p.index], true
}

// selectIndex jumps directly to one run in the list and resets chronology scroll.
func (p *runPane) selectIndex(i int) {
	if i >= 0 && i < len(p.items) && i != p.index {
		p.index, p.top = i, 0
	}
}

// summary compares both status groups because the latest change may be a closure.
func (p *runPane) summary() string {
	const (
		pending      = " w runs… "
		unavailable  = " w runs ! "
		none         = " w runs: 0 active "
		activeFormat = " w %d active · %s: %s/%s "
		closedFormat = " w %d active · %s: %s/%s %s "
	)
	switch {
	case p.err != nil:
		return unavailable
	case !p.loaded:
		return pending
	case len(p.items) == 0:
		return none
	}
	active := 0
	latest := &p.items[0]
	for i := range p.items {
		run := &p.items[i]
		if run.Status == viewdata.WorkflowRunActive {
			active++
		}
		if run.UpdatedAt.After(latest.UpdatedAt) {
			latest = run
		}
	}
	owner := render.RunOwner(latest)
	workflow := theme.SingleLine(latest.WorkflowID)
	stage := theme.SingleLine(latest.StageID)
	if latest.Status == viewdata.WorkflowRunActive {
		return fmt.Sprintf(activeFormat, active, owner, workflow, stage)
	}
	return fmt.Sprintf(closedFormat, active, owner, workflow, stage, theme.SingleLine(string(latest.Status)))
}

// listRange keeps the selected run in view in the left pane.
func (p *runPane) listRange(b bounds) viewRange {
	capacity := max(1, b.bodyHeight()/runItemRows)
	return viewRange{
		top:      max(0, p.index-capacity+1),
		capacity: capacity,
		total:    len(p.items),
	}
}

// listLines renders the compact scrollable list of all workflow runs.
func (p *runPane) listLines(b bounds, focused bool, colors *theme.Theme) ([]string, viewRange) {
	const (
		countLabel  = " Runs (%d)"
		unavailable = " Run list unavailable"
		pending     = " Loading runs…"
		empty       = " No runs"
	)
	var rows []string
	if b.headers > 0 {
		rows = append(rows, colors.Tint(fmt.Sprintf(countLabel, len(p.items)), render.FocusTone(focused)))
	}
	v := p.listRange(b)
	if len(p.items) == 0 {
		switch {
		case p.err != nil:
			return append(rows, colors.Tint(unavailable, theme.ToneMuted)), v
		case !p.loaded:
			return append(rows, colors.Tint(pending, theme.ToneMuted)), v
		default:
			return append(rows, colors.Tint(empty, theme.ToneMuted)), v
		}
	}
	width := b.innerWidth()
	for i := v.top; i < min(v.top+v.capacity, len(p.items)); i++ {
		rows = append(rows, render.RunListItem(colors, &p.items[i], i == p.index, i == p.index && focused, width)...)
	}
	return rows, v
}

// detailLines renders the selected run's summary header and chronological transition history in the right pane.
func (p *runPane) detailLines(b bounds, focused, expand bool, colors *theme.Theme) (rows []string, v viewRange) {
	const (
		emptyHeading = " Workflow Run"
		unavailable  = " Run list unavailable"
		pending      = " Loading runs…"
		empty        = " Select a run to inspect its history"
	)
	v = viewRange{
		top:      0,
		capacity: b.bodyHeight(),
		total:    0,
	}
	r, ok := p.selected()
	if !ok {
		rows = make([]string, b.headers, b.innerHeight())
		if len(rows) > 0 {
			rows[0] = colors.Tint(emptyHeading, render.FocusTone(focused))
		}
		msg := empty
		switch {
		case p.err != nil:
			msg = unavailable
		case !p.loaded:
			msg = pending
		}
		return append(rows, colors.Tint(msg, theme.ToneMuted)), v
	}
	width := b.innerWidth()
	body := render.ChronologyRows(colors, r, width, expand)
	v = detailRange(p.top, b.bodyHeight(), len(body))
	rows = render.RunHeader(colors, r, width, b.headers, focused, v.below())
	if b.headers > render.RunHeaderRows {
		rows = append(rows, colors.Tint(strings.Repeat("─", width), theme.ToneDivider))
	}
	rows = append(rows, body[v.top:min(v.top+v.capacity, v.total)]...)
	return rows, v
}

// scrollDetails moves the run chronology viewport by delta display rows.
func (p *runPane) scrollDetails(delta int, b bounds, expand bool, colors *theme.Theme) {
	r, ok := p.selected()
	if !ok {
		return
	}
	body := render.ChronologyRows(colors, r, b.innerWidth(), expand)
	v := detailRange(p.top, b.bodyHeight(), len(body))
	bottom := max(0, v.total-v.capacity)
	p.top = min(max(0, v.top+delta), bottom)
}

// pageDetails moves the run chronology viewport by one full page.
func (p *runPane) pageDetails(delta int, b bounds, expand bool, colors *theme.Theme) {
	r, ok := p.selected()
	if !ok {
		return
	}
	body := render.ChronologyRows(colors, r, b.innerWidth(), expand)
	p.top = detailRange(p.top, b.bodyHeight(), len(body)).page(delta)
}
