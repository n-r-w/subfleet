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

// scopedSession adapts a scoped OperatorClient to the watch controller Session contract.
type scopedSession struct {
	physicalCWD string // Resolved canonical working directory for this watch scope.
	client      OperatorClient
}

var _ watchctrl.Session = (*scopedSession)(nil)

// PhysicalCWD returns the canonical working directory resolved for this session.
func (s *scopedSession) PhysicalCWD() string { return s.physicalCWD }

// ListSessions fetches scoped session snapshots and maps scope denials and DTOs for the controller.
func (s *scopedSession) ListSessions(ctx context.Context) ([]viewdata.Session, error) {
	items, err := s.client.ListSessions(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	return mapSessions(items), nil
}

// ListRuns fetches scoped workflow run snapshots and maps scope denials and DTOs for the controller.
func (s *scopedSession) ListRuns(ctx context.Context) ([]viewdata.WorkflowRun, error) {
	items, err := s.client.ListRuns(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	return mapWorkflowRuns(items), nil
}

// ListErrors fetches scoped workflow error snapshots and maps scope denials and DTOs for the controller.
func (s *scopedSession) ListErrors(ctx context.Context) ([]viewdata.WorkflowError, error) {
	items, err := s.client.ListErrors(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	return mapWorkflowErrors(items), nil
}

// OpenJournal creates a cursor-tracked journal projection for one session ID.
func (s *scopedSession) OpenJournal(sessionID string) watchctrl.Journal {
	return &sessionJournal{
		client:    s.client,
		sessionID: sessionID,
		cursor:    0,
		history:   history{},
	}
}

// sessionJournal tracks the last applied event sequence and projected transcript for one session.
type sessionJournal struct {
	client    OperatorClient
	sessionID string  // Target session identifier for event subscriptions.
	cursor    int64   // Highest committed event sequence already applied to history.
	history   history // Projected transcript entries derived from applied events.
}

var _ watchctrl.Journal = (*sessionJournal)(nil)

// Cursor returns the highest event sequence applied to this journal.
func (j *sessionJournal) Cursor() int64 { return j.cursor }

// Snapshot returns the current projected transcript snapshot.
func (j *sessionJournal) Snapshot() viewdata.HistorySnapshot { return j.history.Snapshot() }

// Subscribe opens a live event subscription starting after the current cursor.
func (j *sessionJournal) Subscribe(ctx context.Context) watchctrl.Subscription {
	return &journalSubscription{
		journal: j,
		sub:     j.client.Subscribe(ctx, j.sessionID, j.cursor),
	}
}

// applyEvents projects events strictly newer than the current cursor and advances the cursor.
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

// journalSubscription adapts an Operator Subscription to defer journal mutation until Apply runs.
type journalSubscription struct {
	journal *sessionJournal // Parent journal updated when the controller invokes Batch.Apply.
	sub     Subscription    // Underlying Operator event stream subscription.
}

var _ watchctrl.Subscription = (*journalSubscription)(nil)

// Receive waits for the next event batch and binds its events to a deferred Apply callback.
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

// Close terminates the underlying event stream subscription.
func (s *journalSubscription) Close() { s.sub.Close() }
