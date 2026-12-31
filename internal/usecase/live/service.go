// Package live maintains transient observations and coalescing change signals.
package live

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
	"sync"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	chattitleuc "github.com/n-r-w/subfleet/internal/usecase/chattitle"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	projectgroupuc "github.com/n-r-w/subfleet/internal/usecase/projectgroup"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
	settingsuc "github.com/n-r-w/subfleet/internal/usecase/settings"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/workspace"
	workstageuc "github.com/n-r-w/subfleet/internal/usecase/workstage"
)

// Service owns observation snapshots, never execution eligibility.
type Service struct {
	// bootID is immutable and distinguishes snapshots across daemon restarts.
	bootID string
	// mu guards all fields below.
	mu sync.Mutex
	// wake is closed and replaced whenever committed state or faults change.
	wake chan struct{}
	// fleetRev advances whenever task inventory may change.
	fleetRev int64
	// outcomesRev advances whenever outcome or attention snapshots may change.
	outcomesRev int64
	// workspaceRev advances when workspace snapshots need refreshing.
	workspaceRev int64
	// workspaceWake is closed and replaced on workspace invalidation only.
	workspaceWake chan struct{}
	// registryRev and registryWake skip Git-only checkout writes.
	registryRev  int64
	registryWake chan struct{}
	// quotaRev advances whenever cached subscription quota state or preferences change.
	quotaRev int64
	// quotaWake is closed and replaced on subscription quota invalidation only.
	quotaWake chan struct{}
	// gitHints and removals are bounded coalescing queues for the daemon monitor.
	gitHints monitorQueue[string]
	removals monitorQueue[web.MonitorRemoved]
	// invalidatedGrants coalesces cache removals without exposing token details.
	invalidatedGrants monitorQueue[string]
	// chatFaults tracks active chat durability failures keyed by session ID.
	chatFaults map[string]chat.State
	// background tracks the latest active snapshot for each managed owner.
	background map[string]backgroundSnapshot
	// startup tracks the latest ephemeral startup status for each starting managed owner.
	startup map[string]startupSnapshot
	// faults tracks active execution write faults keyed by session ID.
	faults map[string]delegation.View
	// hints tracks live attach hints keyed by session ID.
	hints map[string]execution.AttachHint
	// history maps session IDs to coalescing wakeup channels for history subscribers.
	history map[string]map[chan struct{}]struct{}
	// activity maps task IDs to coalescing wakeups exclusive to output-only commits.
	activity map[string]map[chan struct{}]struct{}
	// outcomeSubs maps each attention subscriber to the task it already observes directly.
	outcomeSubs map[chan struct{}]string
	// deleted holds undelivered IDs independently for each connected Web stream.
	deleted map[chan struct{}][]string
	// memoryWake coalesces durable commit notifications for the memory indexer.
	memoryWake chan struct{}
	// dirtyMemory stores distinct conversation IDs committed since the last drain.
	dirtyMemory map[string]struct{}
	// fullMemoryScan records overflow of the incremental dirty queue.
	fullMemoryScan bool
}

var (
	_ daemon.WorkspaceChangeNotifier     = (*Service)(nil)
	_ memory.ChangeSource                = (*Service)(nil)
	_ mcp.CallSignals                    = (*Service)(nil)
	_ executionuc.ChatSignals            = (*Service)(nil)
	_ workflow.LivePublisher             = (*Service)(nil)
	_ workspace.LiveNotifier             = (*Service)(nil)
	_ settingsuc.LiveNotifier            = (*Service)(nil)
	_ gitopsuc.LiveNotifier              = (*Service)(nil)
	_ executionuc.LivePublisher          = (*Service)(nil)
	_ operator.SessionSource             = (*Service)(nil)
	_ orchestrator.Observations          = (*Service)(nil)
	_ lifecycle.Live                     = (*Service)(nil)
	_ status.LiveObserver                = (*Service)(nil)
	_ quotauc.PreferenceWakeSource       = (*Service)(nil)
	_ quotauc.ChangeNotifier             = (*Service)(nil)
	_ webfile.GrantInvalidationPublisher = (*Service)(nil)
	_ webmonitor.SessionSource           = (*Service)(nil)
	_ workstageuc.Live                   = (*Service)(nil)
	_ projectgroupuc.Live                = (*Service)(nil)
	_ chattitleuc.LiveNotifier           = (*Service)(nil)
)

// New creates a shared observation source for the daemon.
func New() *Service {
	var boot [16]byte
	rand.Read(boot[:])
	return &Service{
		bootID:            hex.EncodeToString(boot[:]),
		fleetRev:          0,
		outcomesRev:       0,
		mu:                sync.Mutex{},
		wake:              make(chan struct{}),
		workspaceRev:      0,
		workspaceWake:     make(chan struct{}),
		registryRev:       0,
		registryWake:      make(chan struct{}),
		quotaRev:          0,
		quotaWake:         make(chan struct{}),
		gitHints:          newMonitorQueue[string](),
		removals:          newMonitorQueue[web.MonitorRemoved](),
		invalidatedGrants: newMonitorQueue[string](),
		chatFaults:        make(map[string]chat.State),
		background:        make(map[string]backgroundSnapshot),
		startup:           make(map[string]startupSnapshot),
		faults:            make(map[string]delegation.View),
		hints:             make(map[string]execution.AttachHint),
		history:           make(map[string]map[chan struct{}]struct{}),
		activity:          make(map[string]map[chan struct{}]struct{}),
		outcomeSubs:       make(map[chan struct{}]string),
		deleted:           make(map[chan struct{}][]string),
		memoryWake:        make(chan struct{}, 1),
		dirtyMemory:       make(map[string]struct{}),
		fullMemoryScan:    false,
	}
}

// FleetCut samples the task and registry revisions under a single lock.
func (s *Service) FleetCut() webmonitor.FleetCut {
	s.mu.Lock()
	defer s.mu.Unlock()
	return webmonitor.FleetCut{
		BootID:      s.bootID,
		FleetRev:    s.fleetRev,
		RegistryRev: s.registryRev,
	}
}

// OutcomesCut samples the outcome and attention revision.
func (s *Service) OutcomesCut() webmonitor.OutcomesCut {
	s.mu.Lock()
	defer s.mu.Unlock()
	return webmonitor.OutcomesCut{
		BootID:      s.bootID,
		OutcomesRev: s.outcomesRev,
	}
}

// WorkspaceState returns the current workspace revision and its next invalidation signal.
func (s *Service) WorkspaceState() (revision int64, wake <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workspaceRev, s.workspaceWake
}

// QuotaState returns the current subscription quota revision and its next invalidation signal.
func (s *Service) QuotaState() (revision int64, wake <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.quotaRev, s.quotaWake
}

// NotifyQuotaChanged invalidates subscription quota views without affecting fleet or workspace signals.
func (s *Service) NotifyQuotaChanged() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.quotaRev++
	close(s.quotaWake)
	s.quotaWake = make(chan struct{})
}

// NotifyWorkspaceChanged invalidates workspace snapshots after a registry or configuration change.
func (s *Service) NotifyWorkspaceChanged() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notifyLegacyWorkspaceLocked()
	s.registryRev++
	close(s.registryWake)
	s.registryWake = make(chan struct{})
}

// NotifyWorkStagesChanged invalidates the fleet after a committed catalog or assignment edit.
func (s *Service) NotifyWorkStagesChanged() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broadcastLocked()
}

// CallCommitted wakes the managed actor and task readers without retiring a storage fault.
func (s *Service) CallCommitted(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broadcastLocked()
	s.signalHistoryLocked(id)
	s.markMemoryDirtyLocked(id)
}

// PublishChatFault pins an unresolved managed fault to its committed execution version.
func (s *Service) PublishChatFault(state chat.State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chatFaults[state.ID] = state
	s.broadcastLocked()
}

// ChatFaults returns a snapshot for task projections.
func (s *Service) ChatFaults() map[string]chat.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.chatFaults)
}

// WriteFault returns the live write-fault snapshot for sessionID, if one is active.
func (s *Service) WriteFault(sessionID string) (delegation.View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fault, ok := s.faults[sessionID]
	return fault, ok
}

// SubscribeChanges returns the channel closed on the next committed-state or write-fault change.
func (s *Service) SubscribeChanges() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wake
}

// ExecutionCommitted retires a prior write fault and wakes fleet and history readers.
func (s *Service) ExecutionCommitted(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.faults, id)
	s.broadcastLocked()
	s.signalHistoryLocked(id)
	s.markMemoryDirtyLocked(id)
}

// OutputCommitted announces managed output without invalidating metadata.
func (s *Service) OutputCommitted(id string, hasRootText bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	signalKeyed(s.activity, id)
	s.markMemoryDirtyLocked(id)
	if hasRootText {
		s.outcomesRev++
		for wake, excludeTask := range s.outcomeSubs {
			if excludeTask != id {
				signalWake(wake)
			}
		}
	}
}

// SubscribeTaskActivity subscribes to output-only commits to one task.
func (s *Service) SubscribeTaskActivity(id string) (notifications <-chan struct{}, release func()) {
	return s.subscribeKeyed(s.activity, id)
}

// SubscribeOutcomes subscribes to attention changes from chats other than excludeTask.
func (s *Service) SubscribeOutcomes(excludeTask string) (notifications <-chan struct{}, release func()) {
	wake := make(chan struct{}, 1)
	s.mu.Lock()
	s.outcomeSubs[wake] = excludeTask
	s.mu.Unlock()
	return wake, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.outcomeSubs, wake)
	}
}

// NotifyTasksChanged wakes task history and fleet subscribers after a lifecycle commit.
func (s *Service) NotifyTasksChanged(taskIDs []string) {
	if len(taskIDs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notifyTasksChangedLocked(taskIDs)
}

// notifyTasksChangedLocked wakes readers without creating any activity cursor.
func (s *Service) notifyTasksChangedLocked(taskIDs []string) {
	for _, id := range taskIDs {
		s.signalHistoryLocked(id)
	}
	s.broadcastLocked()
}

// WorkflowCommitted wakes readers without changing execution observations.
func (s *Service) WorkflowCommitted(owner mo.Option[string]) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broadcastLocked()
	if id, ok := owner.Get(); ok {
		s.signalHistoryLocked(id)
	}
}

// PublishFault broadcasts an active write fault at its last committed execution revision.
func (s *Service) PublishFault(view delegation.View) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults[view.ID] = view
	s.broadcastLocked()
}

// broadcastLocked wakes all current subscribers while holding the observation lock.
func (s *Service) broadcastLocked() {
	s.fleetRev++
	s.outcomesRev++
	close(s.wake)
	s.wake = make(chan struct{})
}

// InspectLiveFaults snapshots write faults without copying attach hints.
func (s *Service) InspectLiveFaults() map[string]delegation.View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.faults)
}

// InspectLiveSessions snapshots overlays without accessing mutable actor state.
func (s *Service) InspectLiveSessions() (faults map[string]delegation.View, hints map[string]execution.AttachHint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.faults), maps.Clone(s.hints)
}

// SubscribeHistory registers a coalescing wakeup for committed changes to one session.
func (s *Service) SubscribeHistory(id string) (notifications <-chan struct{}, release func()) {
	return s.subscribeKeyed(s.history, id)
}

// subscribeKeyed registers one capacity-one subscription and removes empty keys on release.
func (s *Service) subscribeKeyed(
	subs map[string]map[chan struct{}]struct{},
	id string,
) (notifications <-chan struct{}, release func()) {
	wake := make(chan struct{}, 1)
	s.mu.Lock()
	if subs[id] == nil {
		subs[id] = make(map[chan struct{}]struct{})
	}
	subs[id][wake] = struct{}{}
	s.mu.Unlock()
	return wake, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(subs[id], wake)
		if len(subs[id]) == 0 {
			delete(subs, id)
		}
	}
}

// signalHistoryLocked wakes registered readers without blocking the actor.
func (s *Service) signalHistoryLocked(id string) {
	signalKeyed(s.history, id)
}

// signalKeyed delivers a wake to each reader of the selected key under the caller's lock.
func signalKeyed(subs map[string]map[chan struct{}]struct{}, id string) {
	for wake := range subs[id] {
		signalWake(wake)
	}
}

// signalWake coalesces repeated commits while a subscriber is busy.
func signalWake(wake chan<- struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

// SetAttachHint publishes only the safe attach target while the actor holds the handle.
func (s *Service) SetAttachHint(id string, hint execution.AttachHint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if hint == (execution.AttachHint{}) {
		delete(s.hints, id)
		return
	}
	s.hints[id] = hint
}
