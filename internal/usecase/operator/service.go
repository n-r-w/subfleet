// Package operator composes committed and live views for local inspection.
package operator

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/samber/mo"

	controller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
)

// Project inspection limits only inactive sessions, not ongoing work or explicit history.
const (
	inactiveWindow = 24 * time.Hour
	inactiveLimit  = 20
)

// Service owns operator read policy and policy invalidation for live streams.
type Service struct {
	repo     SessionQueryRepository
	source   SessionSource
	dirs     ProjectDirResolver
	callers  CallerPolicy
	launches map[driver.Kind]LaunchReader
	mu       sync.Mutex
	changed  chan struct{}
}

var (
	_ controller.OperatorUsecase = (*Service)(nil)
	_ daemon.OperatorLifecycle   = (*Service)(nil)
)

// New constructs the inspection use case.
func New(
	repo SessionQueryRepository, source SessionSource, dirs ProjectDirResolver,
	callers CallerPolicy, launches map[driver.Kind]LaunchReader,
) *Service {
	return &Service{
		repo:     repo,
		source:   source,
		dirs:     dirs,
		callers:  callers,
		launches: launches,
		mu:       sync.Mutex{},
		changed:  make(chan struct{}),
	}
}

// ListSessions reads committed summaries and overlays any live fault at the same sequence.
func (s *Service) ListSessions(
	ctx context.Context,
	selection controller.SessionSelection,
) (controller.SessionListing, error) {
	caller, scope, err := s.resolveScope(ctx, selection)
	if err != nil {
		return controller.SessionListing{}, err
	}
	query := ListQuery{
		Scope:         scope,
		InactiveSince: time.Time{},
		InactiveLimit: 0,
	}
	if len(scope.Roots) != 0 || scope.GitCommonDir.IsSome() {
		query.InactiveSince, query.InactiveLimit = time.Now().Add(-inactiveWindow), inactiveLimit
	}
	rows, err := s.repo.ListOperatorSessions(ctx, query)
	if err != nil {
		return controller.SessionListing{}, err
	}
	faults, hints := s.source.InspectLiveSessions()
	sessions := make([]controller.SessionSummary, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		view := row.View
		var writeFault mo.Option[state.FailureError]
		if fault, found := faults[view.ID]; found && fault.LastSeq == view.LastSeq {
			// A failed write changes live state but cannot replace committed result or runtime facts.
			view.Status = fault.Status
			if view.Outcome.IsNone() {
				view.Outcome = fault.Outcome
			}
			writeFault = fault.Failure
		}
		launch := s.inspectLaunch(ctx, row)
		sessions = append(sessions, controller.SessionSummary{
			View:             view,
			Owner:            row.Owner,
			Caller:           row.Caller,
			Backend:          row.Backend,
			BackendAgent:     mo.EmptyableToOption(launch.BackendAgent),
			Model:            mo.EmptyableToOption(launch.Model),
			Driver:           row.Driver,
			CWD:              row.CWD,
			PhysicalCWD:      row.PhysicalCWD,
			BackendID:        row.BackendID,
			HandlerID:        row.HandlerID,
			InstalledVersion: row.InstalledVersion,
			PromptNumber:     row.PromptNumber,
			CreatedAt:        row.CreatedAt,
			UpdatedAt:        row.UpdatedAt,
			LastTurnAt:       row.LastTurnAt,
			WriteFault:       writeFault,
			AttachHint:       hints[view.ID],
		})
	}
	return controller.SessionListing{
		Caller:   caller,
		Sessions: sessions,
	}, nil
}

// inspectLaunch keeps optional launch facts independent of recorded diagnostics.
func (s *Service) inspectLaunch(ctx context.Context, row *SessionRecord) LaunchSelection {
	read, ok := s.launches[driver.Kind(row.Driver)]
	if !ok {
		return LaunchSelection{}
	}
	launch, err := read(row.Launch)
	if err != nil {
		slog.WarnContext(ctx, "cannot inspect saved launch selections", "session_id", row.View.ID, "error", err)
		return LaunchSelection{}
	}
	return launch
}

// resolveScope binds the caller and resolves physical project roots.
func (s *Service) resolveScope(
	ctx context.Context,
	in controller.SessionSelection,
) (mo.Option[string], Scope, error) {
	var caller mo.Option[string]
	var scope Scope
	if name, ok := in.Caller.Get(); ok {
		bound, all, err := s.callers.ResolveSessionCaller(name)
		if err != nil {
			return caller, Scope{}, fmt.Errorf("%w: %w", controller.ErrCallerDenied, err)
		}
		caller = mo.Some(bound)
		if !all {
			scope.Caller = caller
		}
	}
	if dir, ok := in.GitCommonDir.Get(); ok {
		if !filepath.IsAbs(dir) {
			return caller, Scope{}, fmt.Errorf(
				"%w %q: Git common directory must be an absolute path",
				controller.ErrInvalidProject,
				dir,
			)
		}
		scope.GitCommonDir = in.GitCommonDir
	}
	for _, project := range in.Projects {
		if contextErr := ctx.Err(); contextErr != nil {
			return caller, Scope{}, contextErr
		}
		root, resolveErr := s.dirs.ResolveWorkingDirectory(project)
		if resolveErr != nil {
			return caller, Scope{}, fmt.Errorf("%w %q: %w", controller.ErrInvalidProject, project, resolveErr)
		}
		scope.Roots = includeRoot(scope.Roots, root)
	}
	return caller, scope, ctx.Err()
}

// bindScope applies session visibility for the same caller, even if its policy has changed.
func (s *Service) bindScope(scope Scope, caller mo.Option[string]) (Scope, error) {
	scope.Caller = caller
	if name, ok := caller.Get(); ok {
		all, err := s.callers.CanViewAllSessions(name)
		if err != nil {
			return Scope{}, fmt.Errorf("%w: %w", controller.ErrCallerDenied, err)
		}
		if all {
			scope.Caller = mo.None[string]()
		}
	}
	return scope, nil
}

// includeRoot retains only outer worktree roots, regardless of the order of the input.
func includeRoot(roots []string, added string) []string {
	for _, root := range roots {
		if withinRoot(added, root) {
			return roots
		}
	}
	kept := roots[:0]
	for _, root := range roots {
		if !withinRoot(root, added) {
			kept = append(kept, root)
		}
	}
	return append(kept, added)
}

// withinRoot distinguishes descendants from siblings with the same path prefix.
func withinRoot(path, root string) bool {
	return path == root ||
		strings.HasPrefix(path, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

// PolicyChanged fences the previous stream policy while publishing its replacement.
func (s *Service) PolicyChanged(publish func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Readers subscribe under the same lock before they inspect the new policy.
	close(s.changed)
	publish()
	s.changed = make(chan struct{})
}

// policyChanges subscribes before policy resolution so a concurrent change is not lost.
func (s *Service) policyChanges() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}
