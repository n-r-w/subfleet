package webmonitor

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/samber/mo"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	sessionprojection "github.com/n-r-w/subfleet/internal/pkg/projection/session"
)

const (
	// historyPageSize bounds each durable event read transaction.
	historyPageSize = 64

	// defaultThrottleInterval coalesces rapid fleet-change broadcasts on the unified SSE stream.
	defaultThrottleInterval = 150 * time.Millisecond
)

// Service orchestrates Workbench task and session queries and live SSE streams.
type Service struct {
	grants           FileGrantIssuer
	homeDir          string            // User home directory used when resolving tilde-prefixed file references.
	hostUser         mo.Option[string] // Daemon OS username resolved at startup.
	repo             SessionQueryRepository
	source           SessionSource
	monitorFeed      MonitorFeedFactory
	quotaClients     QuotaClientTracker
	refresh          RefreshCapability
	checkouts        CheckoutInspector
	branches         BranchObservationStore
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
	hostUser mo.Option[string],
	checkouts CheckoutInspector,
	branches BranchObservationStore,
	monitorFeed MonitorFeedFactory,
	quotaClients QuotaClientTracker,
	refresh RefreshCapability,
) *Service {
	return &Service{
		repo:             repo,
		source:           source,
		monitorFeed:      monitorFeed,
		quotaClients:     quotaClients,
		refresh:          refresh,
		checkouts:        checkouts,
		branches:         branches,
		launches:         launches,
		grants:           grants,
		homeDir:          homeDir,
		hostUser:         hostUser,
		throttleInterval: defaultThrottleInterval,
	}
}

// GetSessionDetail projects one bounded transcript window and overlays instantaneous session metadata.
func (s *Service) GetSessionDetail(
	ctx context.Context,
	query webcontroller.SessionQuery,
) (webcontroller.SessionDetailView, error) {
	var selected sessionPage
	var window SessionWindow
	err := s.repo.WithReadSnapshot(ctx, func(read SessionReadSnapshot) error {
		var found bool
		var err error
		window, found, err = read.ReadSessionWindow(ctx, query.ID)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%w: %q", webcontroller.ErrUnknownSession, query.ID)
		}
		selected, err = readSessionPage(ctx, read, query, &window)
		return err
	})
	if err != nil {
		return webcontroller.SessionDetailView{}, err
	}
	detail, key := s.sessionDetail(ctx, &window.Record)
	history := make([]webcontroller.SessionActivity, 0, len(selected.rows))
	for i := range selected.rows {
		row := &selected.rows[i]
		if entry, ok := row.entry.Get(); ok {
			preview, deferred := summarizeTranscriptEntry(&entry)
			mapped := s.mapTranscriptEntry(&entry, query.ID, detail.Summary.PhysicalCWD)
			mapped.ToolPreview = preview
			mapped.ToolPayloadDeferred = mapped.ToolPayloadDeferred || deferred
			row.activity.Entry = mo.Some(mapped)
		}
		history = append(history, row.activity)
	}
	return webcontroller.SessionDetailView{
		HomePath:      mo.EmptyableToOption(s.homeDir),
		HostUser:      s.hostUser,
		Cursor:        window.Cursor,
		History:       history,
		ProjectKey:    key,
		Session:       detail,
		LastEventSeq:  detail.LastEventSeq,
		Position:      selected.position,
		HasBefore:     selected.hasBefore,
		HasAfter:      selected.hasAfter,
		ActiveTurn:    window.ActiveTurn,
		SubagentRoles: window.Roles,
	}, nil
}

// sessionDetail overlays live faults and saved launch metadata onto a session record.
func (s *Service) sessionDetail(
	ctx context.Context,
	record *SessionRecord,
) (detail webcontroller.SessionDetail, key string) {
	faults := s.source.InspectLiveFaults()
	summary := buildSessionSummary(record, faults)
	launch := s.inspectLaunch(ctx, record)
	key = projectid.Key(record.ProjectGitDir, record.ProjectDir)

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
		MemoryEligible:     record.MemoryEligible,
		TranscriptCursor:   record.TranscriptCursor,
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
		HasWriteFault:      matched,
		WriteFault:         writeFault,
		Failure:            view.Failure,
		ContextUsage:       view.ContextUsage,
		SessionUsage:       view.SessionUsage,
		CreatedAt:          record.CreatedAt,
		UpdatedAt:          record.UpdatedAt,
		LastTurnAt:         record.LastTurnAt,
		LastActivityAt:     lastActivity,
		LatestActivityAt:   record.LatestActivityAt,
	}
}
