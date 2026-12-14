package watch

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/n-r-w/subfleet/api/operator"
)

const (
	// appTitle identifies the project summary bar.
	appTitle = " subfleet watch · "
	// dateLayout distinguishes same-numbered sessions by start time.
	dateLayout = "02.01.2006 15:04"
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
		return m.palette.fill(m.palette.tint(enlarge, textTone), m.width, canvas)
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
			lines = append(lines, line+m.palette.fill(" ", 1, canvas)+transcript[i])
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
	label := singleLine(m.project)
	prefix := appTitle
	if m.selection != nil {
		const attribution = " %s → %s · "
		s := &m.selection.summary
		prefix = fmt.Sprintf(attribution, singleLine(s.Initiator), singleLine(s.Agent))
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
		initiator, agent := singleLine(s.Initiator), singleLine(s.Agent)
		budget := m.width - ansi.StringWidth(arrow+indicator)
		left := fit(initiator, max(budget/roles, budget-ansi.StringWidth(agent)))
		prefix = left + arrow + fit(agent, budget-ansi.StringWidth(left))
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
	return m.palette.fill(bold(m.palette.tint(prefix+label+counts, textTone)), m.width, summaryBackground), caption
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
		return m.palette.fill(
			m.palette.tint(failedErrors+diagnosticText(m.errors.err), failure),
			m.width,
			footerBackground,
		)
	}
	if m.listError != nil {
		const failedRefresh = " Session list: "
		return m.palette.fill(
			m.palette.tint(failedRefresh+diagnosticText(m.listError), failure),
			m.width,
			footerBackground,
		)
	}
	if m.runs.err != nil {
		const failedRuns = " Runs: "
		return m.palette.fill(m.palette.tint(failedRuns+diagnosticText(m.runs.err), failure), m.width, footerBackground)
	}
	return m.palette.fill(m.palette.tint(help, muted), m.width, footerBackground)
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
		rows = append(rows, m.palette.tint(fmt.Sprintf(countLabel, len(m.sessions)), focusTone(m.focus == listPane)))
	}
	if len(m.sessions) == 0 {
		switch {
		case m.listError != nil:
			return append(rows, m.palette.tint(listUnavailable, muted))
		case !m.loaded:
			return append(rows, m.palette.tint(pendingList, muted))
		default:
			return append(rows, m.palette.tint(emptyList, muted))
		}
	}
	width := l.list.innerWidth()
	columns := measureColumns(m.sessions, width, l.itemRows)
	selected := m.selectedIndex()
	for i := v.top; i < min(v.top+v.capacity, len(m.sessions)); i++ {
		rows = append(rows, m.palette.listItem(&m.sessions[i], selected == i, selected == i && m.focus == listPane,
			width, l.itemRows, columns)...)
	}
	return rows
}

// listColumns aligns public identifiers, role names, status and descriptions across visible rows.
type listColumns struct {
	pair        int
	agent       int
	status      int
	description int
}

// measureColumns budgets room for the complete state label before allocating detail space.
func measureColumns(sessions []operator.Session, width, rows int) listColumns {
	c := listColumns{
		pair:        maxPairWidth(sessions),
		agent:       0,
		status:      0,
		description: 0,
	}
	for i := range sessions {
		s := &sessions[i]
		c.agent = max(c.agent, ansi.StringWidth(singleLine(s.Agent)))
		c.status = max(c.status, ansi.StringWidth(singleLine(string(s.Status))))
		c.description = max(c.description, ansi.StringWidth(singleLine(s.Description)))
	}
	const markerWidth, pairPrefix, columnGap, maxPreview, previewSpaceDivisor = 3, 22, 2, 14, 2
	prefix := markerWidth
	if rows == oneLineItem {
		prefix = pairPrefix + c.pair
	}
	space := max(0, width-prefix-columnGap-c.status)
	descriptionSpace := min(c.description+columnGap, maxPreview, space/previewSpaceDivisor)
	if c.description == 0 {
		descriptionSpace = 0
	}
	c.agent = min(c.agent, space-descriptionSpace)
	c.description = max(0, space-c.agent-columnGap)
	return c
}

// listItem formats one session, marking its selection across all of its rows.
func (p *Theme) listItem(s *operator.Session, selected, focused bool, width, count int, c listColumns) []string {
	marker := "   "
	if selected {
		marker = p.tint(" ▸ ", identifierTone(focused))
	}
	date := marker + p.tint(s.CreatedAt.Local().Format(dateLayout), muted)
	pair := p.tint(publicPair(s, " / "), identifierTone(focused))
	status := pad(singleLine(string(s.Status)), c.status)
	details := p.tint(pad(singleLine(s.Agent), c.agent), textTone) + "  " + p.tint(status, stateTone(s.Status))
	if description := singleLine(s.Description); description != "" && c.description > 0 {
		details += "  " + p.tint(fit(description, c.description), textTone)
	}
	var lines []string
	switch count {
	case oneLineItem:
		lines = []string{date + " " + pad(pair, c.pair) + "  " + details}
	case twoLineItem:
		lines = []string{date + " " + pair, "   " + details}
	default:
		pair = "   " + pair
		if ansi.StringWidth(pair) > width {
			pair = p.tint(publicPair(s, "/"), identifierTone(focused))
		}
		lines = []string{date, pair, "   " + details}
	}
	last := len(lines) - 1
	if label := backendLabel(s); ansi.StringWidth(lines[last]+label) <= width {
		lines[last] += p.tint(label, muted)
	}
	if selected {
		background := selectedBackground
		if focused {
			background = focusedBackground
		}
		for i, line := range lines {
			lines[i] = p.fill(line, width, background)
		}
	}
	return lines
}

// maxPairWidth measures public identity labels without using the global history key as display text.
func maxPairWidth(sessions []operator.Session) int {
	width := 13
	for i := range sessions {
		width = max(width, ansi.StringWidth(publicPair(&sessions[i], " / ")))
	}
	return width
}

// publicPair identifies the orchestrator and its owner-local session number.
func publicPair(s *operator.Session, sep string) string {
	return singleLine(s.OrchestratorId) + sep + singleLine(s.LocalSessionId)
}

// backendLabel differentiates the role from its backend when they have different labels.
func backendLabel(s *operator.Session) string {
	if label := singleLine(s.Backend); label != "" && label != singleLine(s.Agent) {
		const labelFormat = " [%s]"
		return fmt.Sprintf(labelFormat, label)
	}
	return ""
}

// stateTone colors the current session status independently of historical turn outcomes.
func stateTone(status operator.SessionStatus) tone {
	switch status {
	case operator.Starting, operator.Running:
		return activity
	case operator.Idle:
		return success
	case operator.Error:
		return failure
	case operator.Suspended:
		return muted
	}
	return muted
}

// diagnosticText puts the transport cause first so a long request URL cannot hide it.
func diagnosticText(err error) string {
	if transport, ok := errors.AsType[*url.Error](err); ok {
		return singleLine(transport.Err.Error()) + " · " + singleLine(err.Error())
	}
	return singleLine(err.Error())
}

// identifierTone keeps identity readable when pane focus moves elsewhere.
func identifierTone(focused bool) tone {
	if focused {
		return accent
	}
	return textTone
}

// focusTone distinguishes the active heading from the other pane.
func focusTone(focused bool) tone {
	if focused {
		return accent
	}
	return muted
}
