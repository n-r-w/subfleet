package watch

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/watch/history"
	"github.com/n-r-w/subfleet/internal/controller/watch/render"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/transport"
)

// refreshInterval gives live session summaries time to change between serial requests.
const refreshInterval = 500 * time.Millisecond

// journalStream adapts one transport subscription into Bubble Tea commands with pointer-identity fencing.
type journalStream struct {
	receive tea.Cmd
	cancel  func()
}

// received wraps one transport batch with the stream identity that produced it.
type received struct {
	stream *journalStream
	batch  transport.Batch
}

// model owns the terminal's selection, viewport and only active history subscription.
type model struct {
	project       string
	palette       *theme.Theme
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
	subscribe     func(string, int64) *journalStream
}

var _ tea.Model = (*model)(nil)

// selection keeps a global session ID and its stream generation, cursor, projected history, and viewport cache.
type selection struct {
	summary  operator.Session
	stream   *journalStream
	cursor   int64
	faultTop int
	history  history.History
	viewport historyViewport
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
		m.selection.viewport.format(
			&m.selection.history,
			l.history.innerWidth(),
			l.history.bodyHeight(),
			m.expanded,
			m.palette,
		)
	}
	return m, next
}

// useCollection keeps the selected journal even after it ages out of the discovery window.
func (m *model) useCollection(msg collection) tea.Cmd {
	m.loaded, m.listError = true, msg.err
	if msg.err != nil {
		if transport.IsDenied(msg.err) {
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
	s.err = msg.batch.Err
	for i := range msg.batch.Events {
		ev := &msg.batch.Events[i]
		if ev.Seq <= s.cursor {
			continue
		}
		s.history.Apply(ev)
		s.cursor = ev.Seq
	}
	if msg.batch.Err == nil && !msg.batch.Closed {
		return s.stream.receive
	}
	s.stream.cancel()
	s.stream = nil
	if transport.IsDenied(msg.batch.Err) {
		return m.selectSession(operator.Session{})
	}
	return nil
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
		history:  history.History{},
		viewport: historyViewport{},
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
	l, ok := measure(m.width, m.height, render.MaxPairWidth(m.sessions))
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
func newModel(ctx context.Context, client *transport.Client, project string, colors *theme.Theme) *model {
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
			failures, err := client.ListErrors(ctx)
			return errorCollection{
				failures: failures,
				err:      err,
			}
		},
		runs: runPane{},
		refreshRuns: func() tea.Msg {
			runs, err := client.ListRuns(ctx)
			return runCollection{
				runs: runs,
				err:  err,
			}
		},
		refresh: func() tea.Msg {
			sessions, err := client.ListSessions(ctx)
			return collection{
				sessions: sessions,
				err:      err,
			}
		},
		subscribe: func(id string, after int64) *journalStream {
			sub := client.Subscribe(ctx, id, after)
			var stream *journalStream
			stream = &journalStream{
				receive: func() tea.Msg {
					return received{
						stream: stream,
						batch:  sub.Receive(),
					}
				},
				cancel: sub.Close,
			}
			return stream
		},
	}
}
