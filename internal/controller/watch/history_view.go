package watch

import (
	"fmt"

	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet-go/api/operator"
)

// historyLines composes the heading, scroll range and visible transcript without changing the model.
func (m *model) historyLines(b bounds) ([]string, viewRange) {
	v := viewRange{top: 0, capacity: b.bodyHeight(), total: 0}
	s := m.selection
	i := m.selectedIndex()
	if i < 0 || s == nil {
		const label = " History"
		rows := make([]string, b.headers, b.innerHeight())
		rows[0] = tint(label, focusTone(m.focus == historyPane))
		return append(rows, tint(emptyHistory, muted)), v
	}
	v.top, v.total = s.history.top, len(s.history.rows)
	rows := historyHeader(&m.sessions[i], b, m.focus == historyPane, v.below())
	if s.err != nil {
		const unavailable = " × History unavailable: "
		rows[b.headers-1] = tint(unavailable+diagnosticText(s.err), red)
	}
	for _, row := range s.history.rows[v.top:min(v.top+v.capacity, v.total)] {
		rows = append(rows, row.text)
	}
	if v.total == 0 && s.err == nil {
		rows = append(rows, tint(pendingHistory, muted))
	}
	return rows, v
}

// historyHeader leaves a visible follow badge and state label even in narrow panes.
func historyHeader(s *operator.Session, b bounds, focused bool, below int) []string {
	const (
		title    = " History: "
		current  = " Current: "
		role     = " Agent: "
		follow   = "[FOLLOW]"
		scrolled = "[SCROLL +%d]"
	)
	width := b.innerWidth()
	badge, badgeTone := follow, green
	if below > 0 {
		badge, badgeTone = fmt.Sprintf(scrolled, below), amber
	}
	beforeBadge := width - ansi.StringWidth(badge) - 1
	stateLabel := tint(singleLine(string(s.Status)), stateTone(s.Status))
	status := current + stateLabel
	if ansi.StringWidth(status) > beforeBadge {
		status = " " + stateLabel
	}
	stateWithBadge := pad(status, beforeBadge) + " " + tint(badge, badgeTone)
	pair := publicPair(s, " / ")
	name := title + pair
	if ansi.StringWidth(name) > width {
		name = title + publicPair(s, "/")
		if ansi.StringWidth(name) > width {
			name = publicPair(s, "/")
		}
	}
	name = tint(name, focusTone(focused))
	agent := singleLine(s.Agent)
	details := role + agent
	if ansi.StringWidth(details) > width {
		details = " " + agent
	}
	if backend := backendLabel(s); ansi.StringWidth(details+backend) <= width {
		details += backend
	}
	if desc := singleLine(s.Description); desc != "" && ansi.StringWidth(details)+3 < width {
		details += " · " + desc
	}
	details = tint(details, muted)
	if b.headers == compactHistoryHeaders {
		return []string{name, stateWithBadge, details}
	}
	if heading := name + " ·" + status; ansi.StringWidth(heading) <= beforeBadge {
		return []string{pad(heading, beforeBadge) + " " + tint(badge, badgeTone), details}
	}
	if heading := " " + tint(pair, focusTone(focused)) + " " + stateLabel; ansi.StringWidth(heading) <= beforeBadge {
		return []string{pad(heading, beforeBadge) + " " + tint(badge, badgeTone), details}
	}
	if heading := name + " · " + tint(agent, muted); ansi.StringWidth(heading) <= width {
		name = heading
	}
	return []string{name, stateWithBadge}
}
