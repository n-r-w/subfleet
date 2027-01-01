package lifecycle

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/branch"
)

const (
	// autoArchiveInterval is the built-in cadence between periodic background auto-archive sweeps.
	autoArchiveInterval = time.Hour

	// millisPerDay converts day-based inactivity thresholds into Unix millisecond spans.
	millisPerDay = int64(24 * time.Hour / time.Millisecond)

	// Log messages emitted by background auto-archive sweeps.
	autoArchiveScanFailed  = "auto-archive candidate scan failed"
	autoArchiveAdmitFailed = "auto-archive admission failed"
	autoArchiveTaskFailed  = "auto-archive task failed"
	autoArchiveCompleted   = "auto-archived inactive tasks"
)

// autoArchiveState holds background inactivity-archiving coordination state.
type autoArchiveState struct {
	// mu guards the active threshold and in-flight sweep cancellation function.
	mu sync.Mutex
	// days is the active inactivity threshold in days; zero disables background archiving.
	days int
	// sweepCancel cancels the in-flight sweep when live configuration reloads.
	sweepCancel context.CancelFunc
	// wake coalesces immediate sweep triggers from live configuration reloads.
	wake chan struct{}
}

// newAutoArchiveState initializes background auto-archive coordination state disabled until configured.
func newAutoArchiveState() autoArchiveState {
	return autoArchiveState{
		mu:          sync.Mutex{},
		days:        0,
		sweepCancel: nil,
		wake:        make(chan struct{}, 1),
	}
}

// ApplyAutoArchiveConfig updates the inactivity threshold in days and reschedules background sweeps.
func (s *Service) ApplyAutoArchiveConfig(days int) {
	s.autoArchive.mu.Lock()
	if s.autoArchive.days == days {
		s.autoArchive.mu.Unlock()
		return
	}
	s.autoArchive.days = days
	if s.autoArchive.sweepCancel != nil {
		// Stop any in-flight scan running under the superseded threshold before starting a fresh sweep.
		s.autoArchive.sweepCancel()
	}
	select {
	case s.autoArchive.wake <- struct{}{}:
	default:
	}
	s.autoArchive.mu.Unlock()
}

// RunAutoArchive runs an immediate sweep on startup, on threshold reloads, and hourly until ctx is canceled.
func (s *Service) RunAutoArchive(ctx context.Context) {
	for {
		days, sweepCtx, sweepCancel := s.beginAutoArchiveSweep(ctx)
		if sweepCtx == nil {
			return
		}
		if days > 0 {
			s.runAutoArchiveSweep(sweepCtx, days)
		}
		s.endAutoArchiveSweep(sweepCancel)
		if !s.waitForNextAutoArchiveSweep(ctx) {
			return
		}
	}
}

// beginAutoArchiveSweep snapshots the active threshold, consumes pending wakes, and arms sweep cancellation.
func (s *Service) beginAutoArchiveSweep(ctx context.Context) (int, context.Context, context.CancelFunc) {
	s.autoArchive.mu.Lock()
	defer s.autoArchive.mu.Unlock()
	if ctx.Err() != nil {
		return 0, nil, nil
	}
	// Consume any wake already reflected in the threshold captured below.
	select {
	case <-s.autoArchive.wake:
	default:
	}
	sweepCtx, cancel := context.WithCancel(ctx)
	s.autoArchive.sweepCancel = cancel
	return s.autoArchive.days, sweepCtx, cancel
}

// endAutoArchiveSweep clears the active sweep cancellation handle and releases its context resources.
func (s *Service) endAutoArchiveSweep(cancel context.CancelFunc) {
	s.autoArchive.mu.Lock()
	s.autoArchive.sweepCancel = nil
	s.autoArchive.mu.Unlock()
	cancel()
}

// waitForNextAutoArchiveSweep parks until cancellation, a config reload wake, or the next hourly tick.
func (s *Service) waitForNextAutoArchiveSweep(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case <-s.autoArchive.wake:
		return true
	case <-time.After(autoArchiveInterval):
		return true
	}
}

// runAutoArchiveSweep evaluates inactive candidates one root at a time and publishes committed archives together.
func (s *Service) runAutoArchiveSweep(ctx context.Context, days int) {
	cutoffMS, ok := autoArchiveCutoffMS(time.Now(), days)
	if !ok {
		return
	}
	candidates, err := s.store.InactiveRootIDs(ctx, cutoffMS)
	if err != nil {
		if ctx.Err() == nil {
			slog.WarnContext(ctx, autoArchiveScanFailed, "error", err)
		}
		return
	}
	var archived []string
	for _, id := range candidates {
		if ctx.Err() != nil {
			break
		}
		admitted, admitErr := AdmitAutoArchive(ctx, s.store, id, cutoffMS)
		if admitErr != nil {
			if ctx.Err() != nil {
				break
			}
			slog.WarnContext(ctx, autoArchiveAdmitFailed, "task_id", id, "error", admitErr)
			continue
		}
		if len(admitted.IDs) == 0 {
			continue
		}
		committed, finalizeErr := drainAndFinalize(ctx, s, admitted, FinalizeArchive)
		if finalizeErr != nil {
			slog.WarnContext(ctx, autoArchiveTaskFailed, "task_id", id, "error", finalizeErr)
			continue
		}
		archived = append(archived, committed...)
	}
	if len(archived) > 0 {
		s.live.NotifyTasksChanged(archived)
		slog.InfoContext(
			context.WithoutCancel(ctx),
			autoArchiveCompleted,
			"count", len(archived),
			"threshold_days", days,
		)
	}
}

// AdmitAutoArchive treats busy roots as skips only after a clean rollback.
func AdmitAutoArchive(ctx context.Context, store Store, id string, cutoffMS int64) (Admission, error) {
	a, found, err := store.AdmitAutoArchive(ctx, id, cutoffMS, func(r RootSnapshot) (AdmissionPlan, error) {
		return planRoots(AdmissionQuery{
			Selection:    Selection{},
			Filter:       FilterActive,
			Stop:         false,
			RequireEmpty: false,
		}, []RootSnapshot{r})
	})
	if isCleanAutoArchiveSkip(err) || (!found && err == nil) {
		return Admission{}, nil
	}
	return a, err
}

// isCleanAutoArchiveSkip reports expected active-work or fence rejections without masking rollback failures.
func isCleanAutoArchiveSkip(err error) bool {
	if err == nil {
		return false
	}
	if _, joined := errors.AsType[interface {
		error
		Unwrap() []error
	}](err); joined {
		return false
	}
	if errors.Is(err, branch.ErrFenced) {
		return true
	}
	_, active := errors.AsType[ActiveWorkError](err)
	return active
}

// autoArchiveCutoffMS computes the exclusive upper activity timestamp bound in Unix milliseconds.
func autoArchiveCutoffMS(now time.Time, days int) (int64, bool) {
	if days <= 0 {
		return 0, false
	}
	spanDays := int64(days)
	if spanDays > math.MaxInt64/millisPerDay {
		return 0, false
	}
	spanMS := spanDays * millisPerDay
	nowMS := now.UnixMilli()
	if nowMS < math.MinInt64+spanMS {
		return 0, false
	}
	return nowMS - spanMS, true
}
