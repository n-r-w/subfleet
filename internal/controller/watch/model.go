package watch

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/n-r-w/subfleet/api/operator"
)

// refreshInterval gives live session summaries time to change between serial requests.
const refreshInterval = 500 * time.Millisecond

// model owns the terminal's selection, viewport and only active history subscription.
type model struct {
	project       string
	palette       *Theme
	width         int
	height        int
	focus         pane
	mouse         bool
	expanded      bool
	loaded        bool
	sessions      []operator.Session
	listError     error
	selection     *selection
	view          listView
	errors        errorPane
	refreshErrors tea.Cmd
	runs          runPane
	refreshRuns   tea.Cmd
	refresh       tea.Cmd
	subscribe     func(string, int64) *subscription
}

var _ tea.Model = (*model)(nil)

// selection keeps a global session ID and its stream generation, cursor and projected history.
type selection struct {
	summary  operator.Session
	stream   *subscription
	cursor   int64
	faultTop int
	history  history
	err      error
}

// collection is the result of one Operator refresh.
type collection struct {
	sessions []operator.Session
	err      error
}

// refreshDue triggers the next list request without delaying the terminal event loop.
type refreshDue struct{}

// Init starts the first refresh asynchronously.
func (m *model) Init() tea.Cmd { return tea.Batch(m.refresh, m.refreshRuns, m.refreshErrors) }

// Update routes terminal input and network results on the Bubble Tea event loop.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var next tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		next = m.key(msg.String())
	case tea.MouseClickMsg:
		next = m.click(msg.Mouse())
	case tea.MouseWheelMsg:
		next = m.wheel(msg.Mouse())
	case errorsDue:
		return m, m.refreshErrors
	case errorCollection:
		m.errors.apply(msg.failures, msg.err, sameFailure)
		next = tea.Tick(refreshInterval, func(time.Time) tea.Msg { return errorsDue{} })
	case runsDue:
		return m, m.refreshRuns
	case runCollection:
		m.runs.apply(msg.runs, msg.err, sameRun)
		next = tea.Tick(refreshInterval, func(time.Time) tea.Msg { return runsDue{} })
	case refreshDue:
		return m, m.refresh
	case collection:
		next = tea.Batch(
			m.useCollection(msg),
			tea.Tick(refreshInterval, func(time.Time) tea.Msg { return refreshDue{} }),
		)
	case received:
		next = m.useEvents(msg)
	}
	if l, ok := m.layout(); ok && m.selection != nil {
		m.selection.history.format(l.history.innerWidth(), l.history.bodyHeight(), m.expanded, m.palette)
	}
	return m, next
}

// useCollection keeps the selected journal even after it ages out of the discovery window.
func (m *model) useCollection(msg collection) tea.Cmd {
	m.loaded, m.listError = true, msg.err
	if msg.err != nil {
		if denied(msg.err) {
			m.sessions = nil
			return m.selectSession(operator.Session{})
		}
		return nil
	}
	m.sessions = msg.sessions
	if m.selection == nil {
		if len(m.sessions) == 0 {
			return nil
		}
		return m.selectSession(m.sessions[0])
	}
	if i := m.selectedIndex(); i >= 0 {
		if before, after := m.selection.summary.WriteFault, m.sessions[i].WriteFault; before == nil || after == nil ||
			before.Message != after.Message {
			m.selection.faultTop = 0
		}
		m.selection.summary = m.sessions[i]
	}
	if m.selection.stream == nil {
		return m.openSelected()
	}
	return nil
}

// useEvents ignores messages from an abandoned reader and accepts committed records in order.
func (m *model) useEvents(msg received) tea.Cmd {
	s := m.selection
	if s == nil || s.stream != msg.stream {
		return nil
	}
	s.err = msg.err
	for i := range msg.events {
		ev := &msg.events[i]
		if ev.Seq <= s.cursor {
			continue
		}
		s.history.apply(ev)
		s.cursor = ev.Seq
	}
	if msg.err == nil {
		return s.stream.receive
	}
	s.stream.cancel()
	s.stream = nil
	if denied(msg.err) {
		return m.selectSession(operator.Session{})
	}
	return nil
}

// denied identifies an Operator rejection that invalidates previously visible data.
func denied(err error) bool {
	r, ok := errors.AsType[*rejection](err)
	return ok && (r.status == http.StatusForbidden || r.status == http.StatusNotFound)
}

// selectSession cancels the previous reader before moving to another global journal key.
func (m *model) selectSession(selected operator.Session) tea.Cmd {
	if m.selection != nil && m.selection.summary.Id == selected.Id {
		return nil
	}
	if m.selection != nil && m.selection.stream != nil {
		m.selection.stream.cancel()
	}
	m.selection = nil
	if selected.Id == "" {
		return nil
	}
	m.selection = &selection{
		summary:  selected,
		stream:   nil,
		cursor:   0,
		faultTop: 0,
		history:  history{},
		err:      nil,
	}
	return m.openSelected()
}

// openSelected starts one reader and resumes an interrupted, still visible stream at its cursor.
func (m *model) openSelected() tea.Cmd {
	s := m.selection
	s.stream = m.subscribe(s.summary.Id, s.cursor)
	return s.stream.receive
}

// selectedIndex finds the selected global journal key in the latest sorted collection.
func (m *model) selectedIndex() int {
	if m.selection == nil {
		return -1
	}
	return slices.IndexFunc(m.sessions, func(s operator.Session) bool { return s.Id == m.selection.summary.Id })
}

// openRunSession jumps from a delegated workflow run to its session journal.
func (m *model) openRunSession() tea.Cmd {
	r, ok := m.runs.selected()
	if !ok || r.SessionId == nil || *r.SessionId == "" {
		return nil
	}
	sessionID := *r.SessionId
	m.view = sessionsView
	m.focus = historyPane
	if i := slices.IndexFunc(m.sessions, func(s operator.Session) bool { return s.Id == sessionID }); i >= 0 {
		return m.selectSession(m.sessions[i])
	}
	agent := r.Initiator
	if r.Agent != nil && *r.Agent != "" {
		agent = *r.Agent
	}
	return m.selectSession(operator.Session{
		Id:               sessionID,
		OrchestratorId:   "",
		LocalSessionId:   sessionID,
		Initiator:        r.Initiator,
		Agent:            agent,
		Backend:          "",
		BackendAgent:     nil,
		Model:            nil,
		Driver:           "",
		Description:      r.WorkflowId,
		Cwd:              r.Cwd,
		PhysicalCwd:      r.PhysicalCwd,
		Status:           operator.Idle,
		Outcome:          nil,
		Response:         nil,
		Failure:          nil,
		WriteFault:       nil,
		HasRuntime:       false,
		AttachHint:       nil,
		BackendSessionId: nil,
		HandlerId:        nil,
		InstalledVersion: nil,
		PromptNumber:     0,
		LastEventSeq:     0,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
		LastTurnAt:       nil,
	})
}

// layout gives input and view one set of pane rectangles.
func (m *model) layout() (layout, bool) {
	l, ok := measure(m.width, m.height, maxPairWidth(m.sessions))
	if ok && m.view == runsView {
		if l.history.bodyHeight() > 1 {
			l.history.headers++
		}
		l.history.headers = min(l.history.headers, l.history.innerHeight()-1)
		return l, true
	}
	if ok && m.selection != nil {
		if m.selection.err != nil {
			l.history.headers++ // Reserve a row for the error without replacing the task description.
		}
		if fault := m.selection.summary.WriteFault; fault != nil {
			l.showFault(fault.Message, m.selection.faultTop)
		} else if l.history.bodyHeight() > 1 {
			l.history.headers++ // Leave at least one row for the transcript.
		}
		l.history.headers = min(l.history.headers, l.history.innerHeight()-1)
	}
	return l, ok
}

// newModel connects terminal actions to the context-bound Operator operations.
func newModel(ctx context.Context, client client, project string, colors *Theme) *model {
	return &model{
		project:   project,
		palette:   colors,
		width:     0,
		height:    0,
		focus:     listPane,
		mouse:     true,
		expanded:  false,
		loaded:    false,
		sessions:  nil,
		listError: nil,
		selection: nil,
		view:      sessionsView,
		errors:    errorPane{},
		refreshErrors: func() tea.Msg {
			failures, err := client.listErrors(ctx)
			return errorCollection{
				failures: failures,
				err:      err,
			}
		},
		runs: runPane{},
		refreshRuns: func() tea.Msg {
			runs, err := client.listRuns(ctx)
			return runCollection{
				runs: runs,
				err:  err,
			}
		},
		refresh: func() tea.Msg {
			sessions, err := client.list(ctx)
			return collection{
				sessions: sessions,
				err:      err,
			}
		},
		subscribe: func(id string, after int64) *subscription { return client.subscribe(ctx, id, after) },
	}
}
