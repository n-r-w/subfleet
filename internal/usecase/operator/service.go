// Package operator composes committed and live views for local inspection.
package operator

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/samber/mo"

	controller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// Project inspection limits only inactive sessions, not ongoing work or explicit history.
const (
	inactiveWindow = 24 * time.Hour
	inactiveLimit  = 20
)

// Service owns scoped operator reads.
type Service struct {
	workflows WorkflowDiagnostics
	runs      RunQueryRepository
	repo      SessionQueryRepository
	source    SessionSource
	dirs      ProjectDirResolver
	launches  map[driver.Kind]LaunchReader
}

var _ controller.OperatorUsecase = (*Service)(nil)

// New constructs the inspection use case.
func New(
	repo SessionQueryRepository, source SessionSource, dirs ProjectDirResolver,
	workflows WorkflowDiagnostics, runs RunQueryRepository, launches map[driver.Kind]LaunchReader,
) *Service {
	return &Service{
		workflows: workflows,
		runs:      runs,
		repo:      repo,
		source:    source,
		dirs:      dirs,
		launches:  launches,
	}
}

// ListSessions reads committed summaries and overlays any live fault at the same sequence.
func (s *Service) ListSessions(
	ctx context.Context,
	selection controller.SessionSelection,
) (controller.SessionListing, error) {
	scope, err := s.resolveScope(ctx, selection)
	if err != nil {
		return controller.SessionListing{}, err
	}
	query := ListQuery{
		Scope:         scope,
		InactiveSince: time.Time{},
		InactiveLimit: 0,
	}
	if scope.Root.IsSome() || scope.GitCommonDir.IsSome() {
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
			Initiator:        row.Initiator,
			Backend:          row.Backend,
			BackendAgent:     mo.EmptyableToOption(launch.BackendAgent),
			Model:            mo.EmptyableToOption(launch.Model),
			Thinking:         mo.EmptyableToOption(launch.Thinking),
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
		Initiator: scope.Initiator,
		Sessions:  sessions,
	}, nil
}

// inspectLaunch keeps optional launch facts independent of recorded diagnostics.
func (s *Service) inspectLaunch(ctx context.Context, row *SessionRecord) driver.LaunchSelection {
	read, ok := s.launches[driver.Kind(row.Driver)]
	if !ok {
		return driver.LaunchSelection{}
	}
	launch, err := read(row.Launch)
	if err != nil {
		slog.WarnContext(ctx, "cannot inspect saved launch selections", "session_id", row.View.ID, "error", err)
		return driver.LaunchSelection{}
	}
	return launch
}

// resolveScope validates directory and Git repository filters.
func (s *Service) resolveScope(
	ctx context.Context,
	in controller.SessionSelection,
) (Scope, error) {
	var scope Scope
	scope.Initiator = in.Initiator
	if dir, ok := in.GitCommonDir.Get(); ok {
		if !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) {
			return Scope{}, fmt.Errorf(
				"%w %q: Git common directory must be an absolute path without NUL bytes",
				controller.ErrInvalidProject,
				dir,
			)
		}
		scope.GitCommonDir = in.GitCommonDir
	}
	if project, ok := in.Project.Get(); ok {
		if contextErr := ctx.Err(); contextErr != nil {
			return Scope{}, contextErr
		}
		root, resolveErr := s.dirs.ResolveWorkingDirectory(project)
		if resolveErr != nil {
			return Scope{}, fmt.Errorf("%w %q: %w", controller.ErrInvalidProject, project, resolveErr)
		}
		scope.Root = mo.Some(root)
	}
	return scope, ctx.Err()
}
