package watch

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/api/operator"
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
		rows[0] = p.tint(label, focusTone(m.focus == historyPane))
		return append(rows, p.tint(emptyHistory, muted)), v, ""
	}
	v.top, v.total = s.history.top, len(s.history.rows)
	rows = p.historyHeader(&s.summary, b, m.focus == historyPane, v.below())
	fixed := historyHeaderRows + l.faultPage.capacity
	if s.err != nil {
		fixed++
	}
	if b.headers < fixed {
		rows = rows[:len(rows)-(fixed-b.headers)]
	}
	if b.headers > fixed {
		rows = append(rows, p.tint(strings.Repeat("─", b.innerWidth()), divider))
	}
	if s.err != nil {
		const unavailable = " × History unavailable: "
		rows = append(rows, p.tint(unavailable+diagnosticText(s.err), failure))
	}
	if page := l.faultPage; page.total > 0 {
		const title = "Storage error"
		const paging = " PgUp/Dn"
		caption = title
		if page.total > page.capacity {
			caption += paging
		}
		caption = p.tint(caption, failure)
		for _, line := range l.faultRows[page.top : page.top+page.capacity] {
			rows = append(rows, p.tint(line, failure))
		}
	}
	for _, row := range s.history.rows[v.top:min(v.top+v.capacity, v.total)] {
		rows = append(rows, row.text)
	}
	if v.total == 0 && s.err == nil {
		rows = append(rows, p.tint(pendingHistory, muted))
	}
	return rows, v, caption
}

// headerSeparator distinguishes fields without competing with their content.
const headerSeparator = " · "

// historyHeader reserves room for the badge and status before laying out identity and launch details.
func (p *Theme) historyHeader(s *operator.Session, b bounds, focused bool, below int) []string {
	const follow, scrolled, compactScroll = "[FOLLOW]", "[SCROLL +%d]", "[SCROLL]"
	width := b.innerWidth()
	status := singleLine(string(s.Status))
	compact := compactPublicPair(s)
	badge, badgeTone := follow, success
	if below > 0 {
		badge, badgeTone = fmt.Sprintf(scrolled, below), activity
		if ansi.StringWidth(compact+" "+status+badge) > width {
			badge = compactScroll
		}
	}
	badgeGap := " "
	if ansi.StringWidth(compact+" "+status+badgeGap+badge) > width {
		badgeGap = ""
	}
	beforeBadge := width - ansi.StringWidth(badgeGap+badge)
	pair := publicPair(s, ": ")
	separator := headerSeparator
	if ansi.StringWidth(pair+separator+status) > beforeBadge {
		separator = " "
		if ansi.StringWidth(pair+separator+status) > beforeBadge {
			pair = compact
			const minStateWidth = 3
			status = fit(status, max(minStateWidth, beforeBadge-ansi.StringWidth(pair+separator)))
		}
	}
	budget := beforeBadge - ansi.StringWidth(separator+status)
	name := p.tint(fit(pair, budget), identifierTone(focused))
	launch := p.headerLaunch(s, budget-ansi.StringWidth(name))
	line := name + launch + p.tint(separator, muted) + p.tint(status, stateTone(s.Status))
	return []string{
		pad(line, beforeBadge) + badgeGap + p.tint(badge, badgeTone),
		p.tint(singleLine(s.Description), textTone),
	}
}

// compactPublicPair retains both owner-local numbers without their prefixes at minimum width.
func compactPublicPair(s *operator.Session) string {
	owner := strings.TrimPrefix(singleLine(s.OrchestratorId), "orch-")
	local := strings.TrimPrefix(singleLine(s.LocalSessionId), "sf-")
	return owner + ":" + local
}

// headerLaunch adds complete labels in priority order and omits selections that cannot fit in full.
func (p *Theme) headerLaunch(s *operator.Session, budget int) string {
	backend := singleLine(s.Backend)
	var visible string
	for _, field := range []struct {
		label string
		color tone
	}{
		{label: singleLine(s.Agent), color: textTone},
		{label: backend, color: muted},
	} {
		if field.label == "" {
			continue
		}
		if ansi.StringWidth(visible+headerSeparator+field.label) > budget {
			return visible
		}
		visible += p.tint(headerSeparator, muted) + p.tint(field.label, field.color)
	}
	if backend == "" {
		return visible
	}
	var selections []string
	for _, field := range []*string{s.BackendAgent, s.Model} {
		if field == nil {
			continue
		}
		if value := singleLine(*field); value != "" {
			selections = append(selections, value)
		}
	}
	if len(selections) == 0 {
		return visible
	}
	const format, separator = " [%s]", ", "
	suffix := fmt.Sprintf(format, strings.Join(selections, separator))
	if ansi.StringWidth(visible+suffix) <= budget {
		return visible + p.tint(suffix, muted)
	}
	return visible
}
