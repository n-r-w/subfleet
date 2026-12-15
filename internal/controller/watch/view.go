package watch

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/watch/history"
	"github.com/n-r-w/subfleet/internal/controller/watch/render"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/transport"
)

const (
	// appTitle identifies the project summary bar.
	appTitle = " subfleet watch · "
	// mouseHelp lists navigation controls.
	mouseHelp = " q quit · w runs · e errors · p fold/expand · m select text · Tab/click focus · ↑/↓ move · wheel scroll"
	// selectHelp identifies native text-selection mode.
	selectHelp = " Drag to select · m mouse navigation · w runs · e errors · p fold/expand · Tab focus · ↑/↓ move · q quit"
	// compactMouseHelp keeps the navigation keys visible in a narrow footer.
	compactMouseHelp = " q quit · p fold · m text · e errors · w runs · Tab · ↑/↓"
	// compactSelectHelp keeps the selection toggle visible in a narrow footer.
	compactSelectHelp = " Drag to select · m mouse · e errors · w runs · q quit"
	// pendingList describes the initial refresh.
	pendingList = " Loading sessions…"
	// emptyList identifies a successful empty refresh.
	emptyList = " No sessions"
	// listUnavailable identifies a failed refresh without a retained list.
	listUnavailable = " Session list unavailable"
	// emptyHistory explains the inactive history pane.
	emptyHistory = " Select a session to read its history"
	// pendingHistory describes an empty selected stream.
	pendingHistory = " Waiting for events…"
)

// View gives Bubble Tea the complete screen and its terminal-mode requirements.
func (m *model) View() tea.View {
	view := tea.NewView(m.screen())
	view.AltScreen = true
	if m.mouse {
		view.MouseMode = tea.MouseModeCellMotion
	}
	return view
}

// screen combines the summary, viewport frames and controls for the current terminal size.
func (m *model) screen() string {
	layout, ok := m.layout()
	if !ok {
		const enlarge = "Enlarge the terminal"
		return m.palette.Fill(m.palette.Tint(enlarge, theme.ToneText), m.width, theme.ToneCanvas)
	}
	header, caption := m.summary()
	list := m.listFrame(layout, caption)
	var historyLines []string
	var visible viewRange
	var alert string
	if m.view == runsView {
		historyLines, visible = m.runs.detailLines(layout.history, m.focus == historyPane, m.expanded, m.palette)
	} else {
		historyLines, visible, alert = m.historyLines(layout)
	}
	transcript := layout.history.frame(historyLines, m.focus == historyPane, visible, m.palette, alert)
	lines := make([]string, 0, m.height)
	lines = append(lines, header)
	if layout.history.x > 0 {
		for i, line := range list {
			lines = append(lines, line+m.palette.Fill(" ", 1, theme.ToneCanvas)+transcript[i])
		}
	} else {
		lines = append(lines, list...)
		lines = append(lines, transcript...)
	}
	return strings.Join(append(lines, m.footer()), "\n")
}

// listFrame switches the discovery pane without changing the dimensions of the journal.
func (m *model) listFrame(l layout, caption string) []string {
	b := l.list
	var rows []string
	var visible viewRange
	switch m.view {
	case errorsView:
		b.headers = 0
		rows, visible = m.errors.lines(b, m.palette, m.errors.details(b.innerWidth()))
	case runsView:
		rows, visible = m.runs.listLines(b, m.focus == listPane, m.palette)
	case sessionsView:
		visible = m.listRange(l)
		rows = m.listLines(l, visible)
	}
	return b.frame(rows, m.focus == listPane, visible, m.palette, caption)
}

// summary moves run progress to the list border when it cannot fit beside the project counts.
func (m *model) summary() (header, caption string) {
	var running int
	for i := range m.sessions {
		if m.sessions[i].Status == operator.Running {
			running++
		}
	}
	const countsFormat = " · %d running · %d total"
	const errorLabel, compact = " · e errors: ", " e:"
	n := m.errors.count()
	indicator := errorLabel + n
	counts := fmt.Sprintf(countsFormat, running, len(m.sessions))
	caption = m.runs.summary()
	label := history.SingleLine(m.project)
	prefix := appTitle
	if m.selection != nil {
		const attribution = " %s → %s · "
		s := &m.selection.summary
		prefix = fmt.Sprintf(attribution, history.SingleLine(s.Initiator), history.SingleLine(s.Agent))
	} else if ansi.StringWidth(prefix+label+counts+indicator) > m.width {
		prefix = " "
	}
	// Prefer retaining the session totals to spelling out the error label.
	if ansi.StringWidth(prefix+counts+compact+n) > m.width {
		counts = ""
	}
	if ansi.StringWidth(prefix+counts+indicator) > m.width {
		indicator = compact + n
	}
	if m.selection != nil && ansi.StringWidth(prefix+indicator) > m.width {
		const arrow, roles = "→", 2
		s := &m.selection.summary
		initiator, agent := history.SingleLine(s.Initiator), history.SingleLine(s.Agent)
		budget := m.width - ansi.StringWidth(arrow+indicator)
		left := theme.Fit(initiator, max(budget/roles, budget-ansi.StringWidth(agent)))
		prefix = left + arrow + theme.Fit(agent, budget-ansi.StringWidth(left))
		label = ""
	}
	counts += indicator
	const separator = " ·"
	if len(m.runs.items) > 0 && ansi.StringWidth(prefix+counts+separator+caption) < m.width {
		counts += separator + caption
		caption = ""
	}
	available := m.width - ansi.StringWidth(prefix+counts)
	if extra := ansi.StringWidth(label) - available; extra > 0 {
		label = ansi.TruncateLeft(label, extra+1, "…")
	}
	return m.palette.Fill(
		theme.Bold(m.palette.Tint(prefix+label+counts, theme.ToneText)),
		m.width,
		theme.ToneSummaryBackground,
	), caption
}

// footer displays either the refresh diagnostic or the controls for the current mouse mode.
func (m *model) footer() string {
	help := mouseHelp
	if !m.mouse {
		help = selectHelp
	}
	const compactFooterWidth = 64
	if m.width < compactFooterWidth {
		help = compactMouseHelp
		if !m.mouse {
			help = compactSelectHelp
		}
	}
	if m.view == errorsView {
		const errorHelp = " e sessions · ↑/↓ errors · PgUp/PgDn details · w runs · Tab focus · q quit"
		const compactErrorHelp = " e back ↑↓ errors PgUp/Dn"
		help = errorHelp
		if m.width < compactFooterWidth {
			help = compactErrorHelp
		}
	}
	if m.view == runsView {
		const runHelp = " w sessions · ↑/↓ move · Enter session · p details · Tab focus · e errors · q quit"
		const compactRunHelp = " w back ↑↓ Enter p Tab"
		help = runHelp
		if m.width < compactFooterWidth {
			help = compactRunHelp
		}
	}
	if m.errors.err != nil && (m.view == errorsView || (m.listError == nil && m.runs.err == nil)) {
		const failedErrors = " Errors: "
		return m.palette.Fill(
			m.palette.Tint(failedErrors+diagnosticLine(m.errors.err), theme.ToneFailure),
			m.width,
			theme.ToneFooterBackground,
		)
	}
	if m.listError != nil {
		const failedRefresh = " Session list: "
		return m.palette.Fill(
			m.palette.Tint(failedRefresh+diagnosticLine(m.listError), theme.ToneFailure),
			m.width,
			theme.ToneFooterBackground,
		)
	}
	if m.runs.err != nil {
		const failedRuns = " Runs: "
		return m.palette.Fill(
			m.palette.Tint(failedRuns+diagnosticLine(m.runs.err), theme.ToneFailure),
			m.width,
			theme.ToneFooterBackground,
		)
	}
	return m.palette.Fill(m.palette.Tint(help, theme.ToneMuted), m.width, theme.ToneFooterBackground)
}

// listRange keeps the selected item in view while ordering remains server-defined.
func (m *model) listRange(l layout) viewRange {
	capacity := l.list.bodyHeight() / l.itemRows
	return viewRange{
		top:      max(0, m.selectedIndex()-capacity+1),
		capacity: capacity,
		total:    len(m.sessions),
	}
}

// listLines lays out the visible rows using stable columns measured across the collection.
func (m *model) listLines(l layout, v viewRange) []string {
	var rows []string
	if l.list.headers > 0 {
		const countLabel = " Sessions (%d)"
		rows = append(
			rows,
			m.palette.Tint(fmt.Sprintf(countLabel, len(m.sessions)), render.FocusTone(m.focus == listPane)),
		)
	}
	if len(m.sessions) == 0 {
		switch {
		case m.listError != nil:
			return append(rows, m.palette.Tint(listUnavailable, theme.ToneMuted))
		case !m.loaded:
			return append(rows, m.palette.Tint(pendingList, theme.ToneMuted))
		default:
			return append(rows, m.palette.Tint(emptyList, theme.ToneMuted))
		}
	}
	width := l.list.innerWidth()
	columns := render.MeasureColumns(m.sessions, width, l.itemRows)
	selected := m.selectedIndex()
	for i := v.top; i < min(v.top+v.capacity, len(m.sessions)); i++ {
		rows = append(
			rows,
			render.SessionListItem(
				m.palette,
				&m.sessions[i],
				selected == i,
				selected == i && m.focus == listPane,
				width,
				l.itemRows,
				columns,
			)...,
		)
	}
	return rows
}

// diagnosticLine formats a transport or refresh error as a single terminal-safe line.
func diagnosticLine(err error) string {
	return history.SingleLine(transport.DiagnosticText(err))
}
