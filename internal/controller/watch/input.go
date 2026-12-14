package watch

import tea "charm.land/bubbletea/v2"

// key handles terminal navigation without performing network I/O on the event loop.
func (m *model) key(key string) tea.Cmd {
	const (
		runsKey      = "w"
		errorsKey    = "e"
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
	case runsKey, errorsKey:
		target := runsView
		if key == errorsKey {
			target = errorsView
		}
		if m.view == target {
			target = sessionsView
		}
		m.view = target
		m.focus = listPane
	case pageUp, pageDown:
		delta := 1
		if key == pageUp {
			delta = -1
		}
		if l, ok := m.layout(); ok {
			m.page(delta, l)
		}
	case quitKey, interruptKey:
		return tea.Quit
	case focusKey:
		if m.focus == listPane {
			m.focus = historyPane
		} else {
			m.focus = listPane
		}
	case foldKey:
		m.expanded = !m.expanded
		if m.selection != nil {
			m.selection.history.width = 0
		}
	case mouseKey:
		m.mouse = !m.mouse
	case upKey:
		return m.move(m.focus, -1)
	case downKey:
		return m.move(m.focus, 1)
	}
	return nil
}

// page scrolls only the focused detail viewport.
func (m *model) page(delta int, l layout) {
	if m.focus == historyPane {
		if l.faultPage.total > 0 {
			m.selection.faultTop = l.faultPage.page(delta)
		}
		return
	}
	switch m.view {
	case sessionsView:
		return
	case runsView:
		m.runs.page(delta, l.list, m.runs.details(l.list.innerWidth()))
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
	if target == listPane {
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
	} else if m.selection != nil {
		m.selection.history.move(delta, l.history.bodyHeight())
	}
	return nil
}

// click focuses history or selects a visible session and focuses the list.
func (m *model) click(mouse tea.Mouse) tea.Cmd {
	layout, ok := m.layout()
	if !ok || !m.mouse || mouse.Button != tea.MouseLeft {
		return nil
	}
	if layout.history.contains(mouse.X, mouse.Y) {
		m.focus = historyPane
		return nil
	}
	if !layout.list.contains(mouse.X, mouse.Y) {
		return nil
	}
	m.focus = listPane
	if m.view != sessionsView || mouse.X == layout.list.x || mouse.X == layout.list.x+layout.list.width-1 {
		return nil
	}
	v := m.listRange(layout)
	row := mouse.Y - layout.list.y - 1 - layout.list.headers
	if row < 0 || row >= v.capacity*layout.itemRows {
		return nil
	}
	if i := v.top + row/layout.itemRows; i < len(m.sessions) {
		return m.selectSession(m.sessions[i])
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
