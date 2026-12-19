package watch

import (
	"context"
	"errors"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/watch/render"
	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// refreshInterval gives live session summaries time to change between serial requests.
const refreshInterval = 500 * time.Millisecond

// journalStream adapts one journal subscription into Bubble Tea commands with pointer-identity fencing.
type journalStream struct {
	// receive blocks for the next batch from the underlying subscription.
	receive tea.Cmd
	// cancel closes the subscription and prevents further reads.
	cancel func()
}

// received wraps one journal batch with the stream identity that produced it.
type received struct {
	// stream identifies the reader generation that emitted batch.
	stream *journalStream
	// batch carries the delivered journal update, admission, or termination signal.
	batch Batch
}

// model owns the terminal's selection, viewport and only active history subscription.
type model struct {
	// project is the scoped working directory path displayed in the summary bar.
	project string
	// palette holds the active color theme and Markdown styling.
	palette *theme.Theme
	// width is the latest terminal column count.
	width int
	// height is the latest terminal row count.
	height int
	// focus identifies which pane receives keyboard navigation.
	focus pane
	// mouse enables cell-motion mouse navigation when true; false allows native text selection.
	mouse bool
	// expanded toggles full detail rendering for transcript cards and run metadata.
	expanded bool
	// loaded reports whether at least one session list refresh has completed.
	loaded bool
	// sessions holds the latest scoped session summaries returned by the Operator API.
	sessions []viewdata.Session
	// listError stores the error from the most recent session list refresh, if any.
	listError error
	// selection holds the pinned session journal and viewport, or nil when none is selected.
	selection *selection
	// view selects which collection is displayed in the left discovery pane.
	view listView
	// errors holds the state of the workflow errors pane.
	errors errorPane
	// refreshErrors issues an asynchronous workflow errors query.
	refreshErrors tea.Cmd
	// runs holds the state of the workflow runs pane.
	runs runPane
	// refreshRuns issues an asynchronous workflow runs query.
	refreshRuns tea.Cmd
	// refresh issues an asynchronous session list query.
	refresh tea.Cmd
	// openJournal creates a journal projector for the given session ID.
	openJournal func(string) Journal
	// subscribe starts a live stream reader for the given journal.
	subscribe func(Journal) *journalStream
}

var _ tea.Model = (*model)(nil)

// selection keeps a global session ID, its journal projector, stream generation, and viewport cache.
type selection struct {
	// summary holds the latest known metadata for the selected session.
	summary viewdata.Session
	// journal projects the selected session's event stream into transcript snapshots.
	journal Journal
	// stream identifies the currently active subscription, or nil when disconnected.
	stream *journalStream
	// faultTop tracks the scroll offset within the wrapped write-fault banner.
	faultTop int
	// viewport caches formatted transcript rows and scroll position.
	viewport historyViewport
	// err stores the most recent journal stream error, if any.
	err error
}

// collection is the result of one Operator refresh.
type collection struct {
	// sessions holds the fetched session summaries when err is nil.
	sessions []viewdata.Session
	// err reports a failed session list refresh.
	err error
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
			m.selection.journal.Snapshot(),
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
		if errors.Is(msg.err, ErrDenied) {
			m.sessions = nil
			return m.selectSession(viewdata.Session{})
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
		before, beforeOK := m.selection.summary.WriteFault.Get()
		after, afterOK := m.sessions[i].WriteFault.Get()
		if !beforeOK || !afterOK || before.Message != after.Message {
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
	if msg.batch.Apply != nil {
		msg.batch.Apply()
	}
	if msg.batch.Err == nil && !msg.batch.Closed {
		return s.stream.receive
	}
	s.stream.cancel()
	s.stream = nil
	if errors.Is(msg.batch.Err, ErrDenied) {
		return m.selectSession(viewdata.Session{})
	}
	return nil
}

// selectSession cancels the previous reader before moving to another global journal key.
func (m *model) selectSession(selected viewdata.Session) tea.Cmd {
	if m.selection != nil && m.selection.summary.ID == selected.ID {
		return nil
	}
	if m.selection != nil && m.selection.stream != nil {
		m.selection.stream.cancel()
	}
	m.selection = nil
	if selected.ID == "" {
		return nil
	}
	m.selection = &selection{
		summary:  selected,
		journal:  m.openJournal(selected.ID),
		stream:   nil,
		faultTop: 0,
		viewport: historyViewport{},
		err:      nil,
	}
	return m.openSelected()
}

// openSelected starts one reader and resumes an interrupted, still visible stream at its cursor.
func (m *model) openSelected() tea.Cmd {
	s := m.selection
	s.stream = m.subscribe(s.journal)
	return s.stream.receive
}

// selectedIndex finds the selected global journal key in the latest sorted collection.
func (m *model) selectedIndex() int {
	if m.selection == nil {
		return -1
	}
	return slices.IndexFunc(m.sessions, func(s viewdata.Session) bool { return s.ID == m.selection.summary.ID })
}

// openRunSession jumps from a delegated workflow run to its session journal.
func (m *model) openRunSession() tea.Cmd {
	r, ok := m.runs.selected()
	sessionID := ""
	if ok {
		sessionID = r.SessionID.OrEmpty()
	}
	if !ok || sessionID == "" {
		return nil
	}
	m.view = sessionsView
	m.focus = historyPane
	if i := slices.IndexFunc(m.sessions, func(s viewdata.Session) bool { return s.ID == sessionID }); i >= 0 {
		return m.selectSession(m.sessions[i])
	}
	agent := r.Initiator
	if delegated := r.Agent.OrEmpty(); delegated != "" {
		agent = delegated
	}
	return m.selectSession(viewdata.Session{
		ID:             sessionID,
		OrchestratorID: "",
		LocalSessionID: sessionID,
		Initiator:      r.Initiator,
		Agent:          agent,
		Backend:        "",
		BackendAgent:   mo.None[string](),
		Model:          mo.None[string](),
		Thinking:       mo.None[string](),
		Description:    r.WorkflowID,
		CWD:            r.CWD,
		PhysicalCWD:    r.PhysicalCWD,
		Status:         viewdata.SessionIdle,
		WriteFault:     mo.None[viewdata.WriteFault](),
		LastEventSeq:   0,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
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
		if fault, hasFault := m.selection.summary.WriteFault.Get(); hasFault {
			l.showFault(fault.Message, m.selection.faultTop)
		} else if l.history.bodyHeight() > 1 {
			l.history.headers++ // Leave at least one row for the transcript.
		}
		l.history.headers = min(l.history.headers, l.history.innerHeight()-1)
	}
	return l, ok
}

// newModel connects terminal actions to the context-bound watch session.
func newModel(ctx context.Context, session Session, colors *theme.Theme) *model {
	return &model{
		project:   session.PhysicalCWD(),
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
			failures, err := session.ListErrors(ctx)
			return errorCollection{
				failures: failures,
				err:      err,
			}
		},
		runs: runPane{},
		refreshRuns: func() tea.Msg {
			runs, err := session.ListRuns(ctx)
			return runCollection{
				runs: runs,
				err:  err,
			}
		},
		refresh: func() tea.Msg {
			sessions, err := session.ListSessions(ctx)
			return collection{
				sessions: sessions,
				err:      err,
			}
		},
		openJournal: session.OpenJournal,
		subscribe: func(journal Journal) *journalStream {
			sub := journal.Subscribe(ctx)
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
