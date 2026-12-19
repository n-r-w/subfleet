package watch

import tea "charm.land/bubbletea/v2"

// key handles terminal navigation without performing network I/O on the event loop.
func (m *model) key(key string) tea.Cmd {
	const (
		runsKey      = "w"
		errorsKey    = "e"
		enterKey     = "enter"
		pageUp       = "pgup"
		pageDown     = "pgdown"
		quitKey      = "q"
		interruptKey = "ctrl+c"
		focusKey     = "tab"
		foldKey      = "p"
		mouseKey     = "m"
		upKey        = "up"
		downKey      = "down"
	)
	switch key {
	case runsKey:
		m.toggleView(runsView)
	case errorsKey:
		m.toggleView(errorsView)
	case enterKey:
		if m.view == runsView {
			return m.openRunSession()
		}
	case pageUp:
		m.pageFocused(-1)
	case pageDown:
		m.pageFocused(1)
	case quitKey, interruptKey:
		return tea.Quit
	case focusKey:
		m.toggleFocus()
	case foldKey:
		m.toggleFold()
	case mouseKey:
		m.mouse = !m.mouse
	case upKey:
		return m.move(m.focus, -1)
	case downKey:
		return m.move(m.focus, 1)
	}
	return nil
}

// toggleView switches the left discovery pane to target or returns to sessions when already selected.
func (m *model) toggleView(target listView) {
	if m.view == target {
		target = sessionsView
	}
	m.view = target
	m.focus = listPane
}

// toggleFocus alternates keyboard focus between the list pane and the history pane.
func (m *model) toggleFocus() {
	if m.focus == listPane {
		m.focus = historyPane
	} else {
		m.focus = listPane
	}
}

// toggleFold switches between collapsed previews and expanded detail rendering.
func (m *model) toggleFold() {
	m.expanded = !m.expanded
}

// pageFocused scrolls the focused pane by delta pages when the terminal can fit a layout.
func (m *model) pageFocused(delta int) {
	if l, ok := m.layout(); ok {
		m.page(delta, l)
	}
}

// page scrolls only the focused detail viewport.
func (m *model) page(delta int, l layout) {
	if m.view == runsView {
		m.runs.pageDetails(delta, l.history, m.expanded, m.palette)
		return
	}
	if m.focus == historyPane {
		if l.faultPage.total > 0 {
			m.selection.faultTop = l.faultPage.page(delta)
		}
		return
	}
	switch m.view {
	case sessionsView, runsView:
		return
	case errorsView:
		m.errors.page(delta, l.list, m.errors.details(l.list.innerWidth()))
	}
}

// move navigates the requested pane independently of which pane currently has focus.
func (m *model) move(target pane, delta int) tea.Cmd {
	l, ok := m.layout()
	if !ok {
		return nil
	}
	switch {
	case target == listPane:
		switch m.view {
		case errorsView:
			m.errors.move(delta)
		case runsView:
			m.runs.move(delta)
		case sessionsView:
			i := m.selectedIndex() + delta
			if i >= 0 && i < len(m.sessions) {
				return m.selectSession(m.sessions[i])
			}
		}
	case m.view == runsView:
		m.runs.scrollDetails(delta, l.history, m.expanded, m.palette)
	case m.selection != nil:
		m.selection.viewport.move(delta, l.history.bodyHeight())
	}
	return nil
}

// click focuses history or selects a visible session or run and focuses the list.
func (m *model) click(mouse tea.Mouse) tea.Cmd {
	l, ok := m.layout()
	if !ok || !m.mouse || mouse.Button != tea.MouseLeft {
		return nil
	}
	if l.history.contains(mouse.X, mouse.Y) {
		m.focus = historyPane
		return nil
	}
	if !l.list.contains(mouse.X, mouse.Y) {
		return nil
	}
	m.focus = listPane
	if mouse.X == l.list.x || mouse.X == l.list.x+l.list.width-1 {
		return nil
	}
	return m.clickListItem(l, mouse.Y)
}

// clickListItem selects the visible session or run row located at terminal coordinate y.
func (m *model) clickListItem(l layout, y int) tea.Cmd {
	row := y - l.list.y - 1 - l.list.headers
	switch m.view {
	case runsView:
		v := m.runs.listRange(l.list)
		if row >= 0 && row < v.capacity*runItemRows {
			if i := v.top + row/runItemRows; i < len(m.runs.items) {
				m.runs.selectIndex(i)
			}
		}
	case sessionsView:
		v := m.listRange(l)
		if row >= 0 && row < v.capacity*l.itemRows {
			if i := v.top + row/l.itemRows; i < len(m.sessions) {
				return m.selectSession(m.sessions[i])
			}
		}
	case errorsView:
	}
	return nil
}

// wheel moves the pane under the pointer without changing keyboard focus.
func (m *model) wheel(mouse tea.Mouse) tea.Cmd {
	layout, ok := m.layout()
	if !ok || !m.mouse {
		return nil
	}
	var delta int
	switch mouse.Button {
	case tea.MouseWheelUp:
		delta = -1
	case tea.MouseWheelDown:
		delta = 1
	default:
		return nil
	}
	if layout.list.contains(mouse.X, mouse.Y) {
		return m.move(listPane, delta)
	}
	if layout.history.contains(mouse.X, mouse.Y) {
		return m.move(historyPane, delta)
	}
	return nil
}
