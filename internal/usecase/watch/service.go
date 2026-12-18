package watch

import (
	"context"

	watchctrl "github.com/n-r-w/subfleet/internal/controller/watch"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Service resolves watch project scopes and opens scoped Operator watch sessions.
type Service struct {
	dirs   ScopeResolver
	opener ClientOpener
}

var _ watchctrl.Usecase = (*Service)(nil)

// New constructs the watch use case with its scope resolver and Operator client opener.
func New(dirs ScopeResolver, opener ClientOpener) *Service {
	return &Service{
		dirs:   dirs,
		opener: opener,
	}
}

// Open resolves the physical working directory and optional Git common directory, then opens a scoped Operator client.
func (s *Service) Open(ctx context.Context, cwd string) (watchctrl.Session, error) {
	scope, err := s.dirs.ResolveScope(ctx, cwd)
	if err != nil {
		if ctx.Err() != nil {
			return nil, watchctrl.ErrStartupCanceled
		}
		return nil, err
	}
	client, err := s.opener.Open(scope.PhysicalCWD, scope.GitCommonDir)
	if err != nil {
		return nil, err
	}
	return &scopedSession{
		physicalCWD: scope.PhysicalCWD,
		client:      client,
	}, nil
}

type scopedSession struct {
	physicalCWD string
	client      OperatorClient
}

var _ watchctrl.Session = (*scopedSession)(nil)

func (s *scopedSession) PhysicalCWD() string { return s.physicalCWD }

func (s *scopedSession) ListSessions(ctx context.Context) ([]viewdata.Session, error) {
	items, err := s.client.ListSessions(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	return mapSessions(items), nil
}

func (s *scopedSession) ListRuns(ctx context.Context) ([]viewdata.WorkflowRun, error) {
	items, err := s.client.ListRuns(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	return mapWorkflowRuns(items), nil
}

func (s *scopedSession) ListErrors(ctx context.Context) ([]viewdata.WorkflowError, error) {
	items, err := s.client.ListErrors(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	return mapWorkflowErrors(items), nil
}

func (s *scopedSession) OpenJournal(sessionID string) watchctrl.Journal {
	return &sessionJournal{
		client:    s.client,
		sessionID: sessionID,
		cursor:    0,
		history:   history{},
	}
}

type sessionJournal struct {
	client    OperatorClient
	sessionID string
	cursor    int64
	history   history
}

var _ watchctrl.Journal = (*sessionJournal)(nil)

func (j *sessionJournal) Cursor() int64 { return j.cursor }

func (j *sessionJournal) Snapshot() viewdata.HistorySnapshot { return j.history.Snapshot() }

func (j *sessionJournal) Subscribe(ctx context.Context) watchctrl.Subscription {
	return &journalSubscription{
		journal: j,
		sub:     j.client.Subscribe(ctx, j.sessionID, j.cursor),
	}
}

func (j *sessionJournal) applyEvents(events []execution.HistoryEvent) {
	for i := range events {
		ev := &events[i]
		if ev.Seq <= j.cursor {
			continue
		}
		j.history.Apply(ev)
		j.cursor = ev.Seq
	}
}

type journalSubscription struct {
	journal *sessionJournal
	sub     Subscription
}

var _ watchctrl.Subscription = (*journalSubscription)(nil)

func (s *journalSubscription) Receive() watchctrl.Batch {
	raw := s.sub.Receive()
	var apply func()
	if len(raw.Events) > 0 {
		events := raw.Events
		journal := s.journal
		apply = func() {
			journal.applyEvents(events)
		}
	}
	return watchctrl.Batch{
		Apply:    apply,
		Admitted: raw.Admitted,
		Err:      mapError(raw.Err),
		Closed:   raw.Closed,
	}
}

func (s *journalSubscription) Close() { s.sub.Close() }
