package webmonitor

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/samber/mo"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	sessionprojection "github.com/n-r-w/subfleet/internal/pkg/projection/session"
	"github.com/n-r-w/subfleet/internal/usecase/transcript"
)

const (
	// historyPageSize bounds each durable event read transaction.
	historyPageSize = 64

	// defaultThrottleInterval coalesces rapid fleet-change broadcasts on the unified SSE stream.
	defaultThrottleInterval = 150 * time.Millisecond

	projectKeyPrefix = "p_"
	projectKeyHexLen = 16
	gitDirSuffix     = ".git"
	gitHashPrefix    = "git:"
	dirHashPrefix    = "dir:"
)

// Service orchestrates project-scoped monitoring queries and live SSE streams.
type Service struct {
	grants           FileGrantIssuer
	homeDir          string // User home directory used when resolving tilde-prefixed file references.
	repo             SessionQueryRepository
	source           SessionSource
	launches         map[driver.Kind]LaunchReader
	throttleInterval time.Duration // Coalescing delay before emitting throttled fleet updates on SSE streams.
}

var _ webcontroller.MonitorUsecase = (*Service)(nil)

// New constructs the web monitoring use case.
func New(
	repo SessionQueryRepository,
	source SessionSource,
	launches map[driver.Kind]LaunchReader,
	grants FileGrantIssuer,
	homeDir string,
) *Service {
	return &Service{
		repo:             repo,
		source:           source,
		launches:         launches,
		grants:           grants,
		homeDir:          homeDir,
		throttleInterval: defaultThrottleInterval,
	}
}

// ListProjects returns all canonical projects ordered active-first, then newest activity, then key ascending.
func (s *Service) ListProjects(ctx context.Context) ([]webcontroller.ProjectSummary, error) {
	faults := s.source.InspectLiveFaults()
	rows, err := s.repo.ListProjects(ctx, buildFaultOverrides(faults))
	if err != nil {
		return nil, err
	}
	projects := make([]webcontroller.ProjectSummary, 0, len(rows))
	for i := range rows {
		projects = append(projects, projectSummaryFromRow(&rows[i]))
	}
	slices.SortFunc(projects, compareProjectSummaries)
	return projects, nil
}

// ListProjectSessions resolves the opaque project key and returns one consistent filtered/paginated snapshot.
func (s *Service) ListProjectSessions(
	ctx context.Context,
	query webcontroller.ProjectSessionsQuery,
) (webcontroller.ProjectSessionsPage, error) {
	faults := s.source.InspectLiveFaults()
	overrides := buildFaultOverrides(faults)

	rows, err := s.repo.ListProjects(ctx, overrides)
	if err != nil {
		return webcontroller.ProjectSessionsPage{}, err
	}
	target, found := findProjectByKey(rows, query.ProjectKey)
	if !found {
		return webcontroller.ProjectSessionsPage{}, fmt.Errorf(
			"%w: %q", webcontroller.ErrUnknownProject, query.ProjectKey,
		)
	}

	result, err := s.repo.ListProjectSessions(ctx, ProjectSessionsQuery{
		ProjectGitDir: target.ProjectGitDir,
		ProjectDir:    target.ProjectDir,
		Status:        query.Status,
		Role:          query.Role,
		Query:         query.Query,
		Limit:         query.Limit,
		Offset:        query.Offset,
		Faults:        overrides,
	})
	if err != nil {
		return webcontroller.ProjectSessionsPage{}, err
	}
	if !result.Found {
		return webcontroller.ProjectSessionsPage{}, fmt.Errorf(
			"%w: %q", webcontroller.ErrUnknownProject, query.ProjectKey,
		)
	}

	sessions := make([]webcontroller.SessionSummary, 0, len(result.Sessions))
	for i := range result.Sessions {
		sessions = append(sessions, buildSessionSummary(&result.Sessions[i], faults))
	}

	project := projectSummaryFromRow(&result.Project)
	return webcontroller.ProjectSessionsPage{
		Project: project,
		Summary: webcontroller.ProjectSessionsSummary{
			Total:   project.TotalCount,
			Active:  project.ActiveCount,
			Errored: project.ErrorCount,
			Faulted: project.FaultCount,
		},
		AvailableRoles: result.AvailableRoles,
		Sessions:       sessions,
		TotalMatching:  result.TotalMatching,
		TotalGroups:    result.TotalGroups,
		HasMore:        result.HasMore,
	}, nil
}

// GetSessionDetail loads one session with live fault overlay and projects durable events bounded at LastSeq.
func (s *Service) GetSessionDetail(
	ctx context.Context,
	sessionID string,
) (webcontroller.SessionDetailView, error) {
	history, found, err := s.repo.ReadSessionHistory(ctx, sessionID)
	if err != nil {
		return webcontroller.SessionDetailView{}, err
	}
	if !found {
		return webcontroller.SessionDetailView{}, fmt.Errorf(
			"%w: %q", webcontroller.ErrUnknownSession, sessionID,
		)
	}

	detail, key := s.sessionDetail(ctx, &history.Record)
	var projector transcript.Projector
	projector.VerifiedAfter(history.Record.LegacyToolSeq)
	var timeline []webcontroller.SessionActivity
	after := int64(0)
	upper := detail.LastEventSeq
	for after < upper {
		page, pageErr := s.repo.ReadWebEventPage(ctx, WebEventQuery{
			ID:    sessionID,
			After: after,
			Upper: upper,
			Limit: historyPageSize,
		})
		if pageErr != nil {
			return webcontroller.SessionDetailView{}, pageErr
		}
		if len(page) == 0 {
			break
		}
		for i := range page {
			changes := projector.Apply(page[i])
			timeline = appendActivity(timeline, history.Positions[page[i].Seq], &page[i], changes.Patches)
			after = page[i].Seq
		}
	}

	sessionCWD := detail.Summary.PhysicalCWD
	projected := projector.Entries()
	entries := make([]webcontroller.TranscriptEntry, 0, len(projected))
	for i := range projected {
		entries = append(entries, s.mapTranscriptEntry(&projected[i], sessionID, sessionCWD))
	}
	roles := maps.Clone(projector.SubagentRoles())
	if roles == nil {
		roles = make(map[string]string)
	}

	return webcontroller.SessionDetailView{
		HomePath:      mo.EmptyableToOption(s.homeDir),
		Cursor:        history.Cursor,
		History:       mergeActions(timeline, history.Actions),
		ProjectKey:    key,
		Session:       detail,
		LastEventSeq:  detail.LastEventSeq,
		Entries:       entries,
		SubagentRoles: roles,
	}, nil
}

// loadSessionDetail fetches one session record and builds its detail view and project key.
func (s *Service) loadSessionDetail(
	ctx context.Context,
	sessionID string,
) (detail webcontroller.SessionDetail, key string, found bool, err error) {
	record, found, err := s.repo.GetWebSession(ctx, sessionID)
	if err != nil {
		return webcontroller.SessionDetail{}, "", false, err
	}
	if !found {
		return webcontroller.SessionDetail{}, "", false, nil
	}
	detail, key = s.sessionDetail(ctx, &record)
	return detail, key, true, nil
}

// sessionDetail overlays live faults and saved launch metadata onto a session record.
func (s *Service) sessionDetail(
	ctx context.Context,
	record *SessionRecord,
) (detail webcontroller.SessionDetail, key string) {
	faults := s.source.InspectLiveFaults()
	summary := buildSessionSummary(record, faults)
	launch := s.inspectLaunch(ctx, record)
	key = projectKey(record.ProjectGitDir, record.ProjectDir)

	return webcontroller.SessionDetail{
		Summary:       summary,
		Backend:       record.Backend,
		Driver:        record.Driver,
		Model:         mo.EmptyableToOption(launch.Model),
		Thinking:      mo.EmptyableToOption(launch.Thinking),
		LastEventSeq:  record.View.LastSeq,
		HasRuntime:    record.View.HasRuntime,
		Response:      record.View.Current().Response,
		TurnStartedAt: record.TurnStartedAt,
	}, key
}

// inspectLaunch reads saved model and thinking selections, logging and degrading on reader failure.
func (s *Service) inspectLaunch(ctx context.Context, record *SessionRecord) driver.LaunchSelection {
	read, ok := s.launches[driver.Kind(record.Driver)]
	if !ok {
		return driver.LaunchSelection{}
	}
	launch, err := read(record.Launch)
	if err != nil {
		slog.WarnContext(ctx, "cannot inspect saved launch selections", "session_id", record.View.ID, "error", err)
		return driver.LaunchSelection{}
	}
	return launch
}

// buildFaultOverrides converts live fault snapshots into deterministically sorted repository overrides.
func buildFaultOverrides(faults map[string]delegation.View) []FaultOverride {
	if len(faults) == 0 {
		return nil
	}
	overrides := make([]FaultOverride, 0, len(faults))
	for id := range faults {
		overrides = append(overrides, FaultOverride{
			SessionID: id,
			Expected:  faults[id].Version,
			Status:    faults[id].Status,
		})
	}
	slices.SortFunc(overrides, func(a, b FaultOverride) int {
		return cmp.Compare(a.SessionID, b.SessionID)
	})
	return overrides
}

// buildSessionSummary applies live write-fault overlay onto a session record summary.
func buildSessionSummary(record *SessionRecord, faults map[string]delegation.View) webcontroller.SessionSummary {
	view, writeFault, matched := sessionprojection.OverlayWriteFault(record.View, faults)

	var lastActivity mo.Option[time.Time]
	if !record.LastActivityAt.IsZero() {
		lastActivity = mo.Some(record.LastActivityAt)
	}

	return webcontroller.SessionSummary{
		Waiting:            record.Waiting && view.Status == execution.Running,
		ID:                 view.ID,
		LocalID:            view.LocalID,
		OrchestratorID:     record.Owner,
		RootOrchestratorID: record.RootOrchestratorID,
		ParentSessionID:    record.ParentSessionID,
		Agent:              view.Agent,
		Initiator:          record.Initiator,
		CWD:                record.CWD,
		PhysicalCWD:        record.PhysicalCWD,
		Status:             view.Status,
		Outcome:            view.Outcome,
		StoppedBy:          view.StoppedBy,
		Description:        view.Description,
		HasWriteFault:      record.HasWriteFault || matched,
		WriteFault:         writeFault,
		Failure:            view.Failure,
		CreatedAt:          record.CreatedAt,
		UpdatedAt:          record.UpdatedAt,
		LastTurnAt:         record.LastTurnAt,
		LastActivityAt:     lastActivity,
		LatestActivityAt:   record.LatestActivityAt,
		ContextOnly:        record.ContextOnly,
	}
}

// projectSummaryFromRow derives display identity and opaque key for an aggregated project row.
func projectSummaryFromRow(row *ProjectRow) webcontroller.ProjectSummary {
	kind, name, path := projectIdentity(row.ProjectGitDir, row.ProjectDir)
	return webcontroller.ProjectSummary{
		Key:              projectKey(row.ProjectGitDir, row.ProjectDir),
		Name:             name,
		Path:             path,
		Kind:             kind,
		TotalCount:       row.TotalCount,
		ActiveCount:      row.ActiveCount,
		ErrorCount:       row.ErrorCount,
		FaultCount:       row.FaultCount,
		LatestActivityAt: row.LatestActivityAt,
	}
}

// projectIdentity resolves the project kind, display name, and canonical path from Git or directory scope.
func projectIdentity(projectGitDir, projectDir string) (kind webcontroller.ProjectKind, name, path string) {
	if projectGitDir != "" {
		if filepath.Base(projectGitDir) == gitDirSuffix {
			repoPath := filepath.Dir(projectGitDir)
			return webcontroller.ProjectKindGit, filepath.Base(repoPath), repoPath
		}
		return webcontroller.ProjectKindGit, filepath.Base(projectGitDir), projectGitDir
	}
	return webcontroller.ProjectKindDir, filepath.Base(projectDir), projectDir
}

// projectKey computes a stable opaque identifier for a canonical Git or directory project scope.
func projectKey(projectGitDir, projectDir string) string {
	var raw string
	if projectGitDir != "" {
		raw = gitHashPrefix + projectGitDir
	} else {
		raw = dirHashPrefix + projectDir
	}
	sum := sha256.Sum256([]byte(raw))
	return projectKeyPrefix + hex.EncodeToString(sum[:])[:projectKeyHexLen]
}

// findProjectByKey locates the project row whose derived opaque key matches key.
func findProjectByKey(rows []ProjectRow, key string) (ProjectRow, bool) {
	for i := range rows {
		if projectKey(rows[i].ProjectGitDir, rows[i].ProjectDir) == key {
			return rows[i], true
		}
	}
	return ProjectRow{}, false
}

// compareProjectSummaries orders active projects first, then newest activity, then key ascending.
func compareProjectSummaries(a, b webcontroller.ProjectSummary) int {
	aActive := a.ActiveCount > 0
	bActive := b.ActiveCount > 0
	if aActive != bActive {
		if aActive {
			return -1
		}
		return 1
	}
	if diff := cmp.Compare(b.LatestActivityAt.UnixMilli(), a.LatestActivityAt.UnixMilli()); diff != 0 {
		return diff
	}
	return cmp.Compare(a.Key, b.Key)
}
