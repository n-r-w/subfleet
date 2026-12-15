package watch

import (
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/watch/render"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
)

// historyHeaderRows reserves the identity and task description before any divider or diagnostic.
const historyHeaderRows = 2

// historyLines composes the heading, scroll range and visible transcript without changing the model.
func (m *model) historyLines(l layout) (rows []string, v viewRange, caption string) {
	b := l.history
	p := m.palette
	v = viewRange{
		top:      0,
		capacity: b.bodyHeight(),
		total:    0,
	}
	s := m.selection
	if s == nil {
		const label = " History"
		rows = make([]string, b.headers, b.innerHeight())
		rows[0] = p.Tint(label, render.FocusTone(m.focus == historyPane))
		return append(rows, p.Tint(emptyHistory, theme.ToneMuted)), v, ""
	}
	v.top, v.total = s.viewport.top, len(s.viewport.rows)
	rows = render.HistoryHeader(p, &s.summary, b.innerWidth(), m.focus == historyPane, v.below())
	fixed := historyHeaderRows + l.faultPage.capacity
	if s.err != nil {
		fixed++
	}
	if b.headers < fixed {
		rows = rows[:len(rows)-(fixed-b.headers)]
	}
	if b.headers > fixed {
		rows = append(rows, p.Tint(strings.Repeat("─", b.innerWidth()), theme.ToneDivider))
	}
	if s.err != nil {
		const unavailable = " × History unavailable: "
		rows = append(rows, p.Tint(unavailable+diagnosticLine(s.err), theme.ToneFailure))
	}
	if page := l.faultPage; page.total > 0 {
		const title = "Storage error"
		const paging = " PgUp/Dn"
		caption = title
		if page.total > page.capacity {
			caption += paging
		}
		caption = p.Tint(caption, theme.ToneFailure)
		for _, line := range l.faultRows[page.top : page.top+page.capacity] {
			rows = append(rows, p.Tint(line, theme.ToneFailure))
		}
	}
	for _, row := range s.viewport.rows[v.top:min(v.top+v.capacity, v.total)] {
		rows = append(rows, row.text)
	}
	if v.total == 0 && s.err == nil {
		rows = append(rows, p.Tint(pendingHistory, theme.ToneMuted))
	}
	return rows, v, caption
}
