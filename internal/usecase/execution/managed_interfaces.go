package execution

import (
	"context"
	"errors"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// ManagedDriver is a separate, content-free launch capability. OpenManaged verifies
// client tool exposure, policy and session identity. Publish a BackendSessionBound
// barrier only for a durable ID. Every input and output carries its attempt ID.
// The handle context lasts through release; a failed open owns its own cleanup.
type ManagedDriver interface {
	PrepareManaged(context.Context, ManagedSettings, string) (PreparedLaunch, error)
	ValidateSaved(PreparedLaunch) error
	PrepareResume(context.Context, PreparedLaunch, string) (PreparedLaunch, error)
	OpenManaged(context.Context, PreparedLaunch, ManagedOpen, chan<- DriverEvent) (AgentHandle, error)
}

// WaitLimitedDriver optionally declares a safe timeout for waits on a managed bridge.
type WaitLimitedDriver interface {
	ManagedWaitLimit(prepared PreparedLaunch) mo.Option[time.Duration]
}

// AutomaticDeliveryDriver optionally enables automatic background result delivery for a prepared managed launch.
type AutomaticDeliveryDriver interface {
	// AutomaticManagedDelivery reports whether the prepared launch can deliver background results to the model.
	AutomaticManagedDelivery(prepared PreparedLaunch) bool
}

// CatalogProber discovers available models and thinking levels without creating a persisted session.
type CatalogProber interface {
	// SupportsCatalogProbe reports whether settings can be probed side-effect-free.
	SupportsCatalogProbe(settings ManagedSettings) bool
	// ProbeModelCatalog queries available models and thinking levels without creating a session.
	ProbeModelCatalog(ctx context.Context, settings ManagedSettings) (chat.CatalogSnapshot, error)
}

// LiveRefreshDriver optionally reports whether a managed driver's live handles support capability refresh.
type LiveRefreshDriver interface {
	// SupportsLiveRefresh reports whether open live handles for backend can rediscover capabilities.
	SupportsLiveRefresh(backend config.Backend) bool
}

// ManagedRefresher rediscovers live session capabilities on an open idle handle.
type ManagedRefresher interface {
	// SupportsLiveRefresh reports whether this live handle can rediscover capabilities on demand.
	SupportsLiveRefresh() bool
	// RefreshCapabilities queries live capabilities and publishes CapabilitiesChanged on change.
	RefreshCapabilities(ctx context.Context) error
}

// ManagedOpen supplies the proof only to the scoped bridge, never to the prompt.
// Guidance includes the frozen instructions and current workflow, ready for native setup.
type ManagedOpen struct {
	DaemonURL      string                                  // Current loopback origin for subfleet mcp --url.
	Request        LaunchRequest                           // Session and handle identity for this open attempt.
	Proof          string                                  // Launch-scoped bridge proof passed to the MCP shim.
	RetryProof     func() (string, bool)                   // Rotate the attempt bridge proof before another native open.
	ListedTools    func(context.Context) ([]string, error) // First SDK inventory for this binding.
	Guidance       string                                  // Combined instructions and active workflow guidance.
	LaunchOverride mo.Option[chat.Selection]               // Explicit launch selection override for fresh opens only.
}

// Validate checks the binding and guidance required before any managed launch.
func (o ManagedOpen) Validate() error {
	if o.Proof == "" || o.DaemonURL == "" || o.ListedTools == nil || o.Guidance == "" {
		return errors.New("missing managed bridge or guidance")
	}
	return nil
}

// ManagedSettings freezes the role-independent launch intent before any process work.
type ManagedSettings struct {
	Choice  config.ManagedOrchestrator // Selected orchestrator preset and optional instructions.
	Backend config.Backend             // Backend configuration resolved for the choice.

	IdleTTLSeconds int                       // Idle handle lifetime in seconds; zero disables eviction.
	ManagedAgent   string                    // Materialized managed definition bound at creation, if any.
	LaunchOverride mo.Option[chat.Selection] // Explicit launch selection submitted when creating the chat.
}

// BackendBinding returns the canonical backend compatibility key for these settings.
func (s ManagedSettings) BackendBinding() string {
	return chat.BackendBindingKey(
		s.Choice.Backend,
		string(s.Backend.Driver),
		string(s.Backend.Profile),
		s.Backend.Bin,
	)
}

// OrchestratorLaunchSpec pairs one configured managed orchestrator with its resolved launch settings.
type OrchestratorLaunchSpec struct {
	// Configuration is the named managed orchestrator key.
	Configuration string
	// Settings freezes the resolved orchestrator preset and backend configuration.
	Settings ManagedSettings
}

// ManagedLaunchCatalog captures an atomic publication snapshot of workflows and configured orchestrators.
type ManagedLaunchCatalog struct {
	// Revision pins the publication revision for staleness checks and probe deduplication.
	Revision string
	// Workflows lists permitted workflow identifiers.
	Workflows []string
	// WorkflowOptions lists permitted workflows with human-readable descriptions.
	WorkflowOptions []workbench.WorkflowOption
	// Orchestrators lists configured managed orchestrators sorted by configuration name.
	Orchestrators []OrchestratorLaunchSpec
}

//go:generate go tool mockgen -destination=managed_mock_test.go -package=execution -build_constraint=!integration . BindingIssuer,ManagedCatalog,ManagedWorkflow

// ManagedCatalog selects one reviewed launch, optional permitted definition, and live memory access.
type ManagedCatalog interface {
	ManagedDefinition(string, string) (workflow.Definition, error)
	ManagedLaunch(string, string, string) (ManagedSettings, mo.Option[workflow.Definition], error)
	// ManagedLaunchCatalog returns an atomic publication snapshot of workflows and managed orchestrators.
	ManagedLaunchCatalog() ManagedLaunchCatalog
	MemoryAccess(actor delegation.Identity) memory.Scope
}

// ManagedWorkflow prepares an initial standalone run and reloads current guidance.
type ManagedWorkflow interface {
	PrepareWorkflow(workflow.Definition) workflow.Run
	ManagedGuidance(context.Context, string) (string, error)
}

// ManagedRecord is read on the writer at decision time, including tool effects.
type ManagedRecord struct {
	Configuration    string                     // Named managed orchestrator configuration key.
	State            chat.State                 // Current durable chat state snapshot.
	CWD, NativeID    string                     // Canonical workspace directory and bound native conversation ID.
	ProvisionalID    mo.Option[string]          // Input target, not a resume target until execution is proven.
	Messages         []chat.Message             // Ordered, frozen attempt membership.
	Queued           bool                       // True when the attempt was claimed from the pending queue.
	Selection        NextSettings               // Settings override frozen when the attempt began.
	Run              mo.Option[workflow.Run]    // Active workflow run attached to the conversation.
	GitCommonDir     mo.Option[string]          // Shared Git common directory, if inside a repository.
	Settings         ManagedSettings            // Frozen managed launch settings.
	Prepared         PreparedLaunch             // Saved driver preparation binding.
	WorktreeID       mo.Option[string]          // Durable checkout binding, when selected at creation.
	WorktreePath     string                     // Registered root of the bound worktree.
	WorktreeRemoved  bool                       // Durable removal marker for the bound checkout.
	Evidence         bool                       // True when a committed tool effect proves input execution.
	HeadCorrection   mo.Option[chat.Correction] // Oldest admitted correction for this attempt.
	TargetCorrection mo.Option[chat.Correction] // Correction specifically selected by the command.
}

// BackendBinding returns the canonical backend compatibility key for the record's frozen settings.
func (r ManagedRecord) BackendBinding() string {
	return r.Settings.BackendBinding()
}

// OrchestratorTarget describes one configured managed orchestrator reconciled during startup or reload.
type OrchestratorTarget struct {
	// Configuration is the named managed orchestrator key.
	Configuration string
	// BackendBinding is the canonical backend compatibility key.
	BackendBinding string
	// StaticSelection is the configured static model and thinking baseline.
	StaticSelection chat.Selection
}

// OrchestratorDefaultUpdate records a guarded remembered-default update for one orchestrator configuration.
type OrchestratorDefaultUpdate struct {
	// Configuration is the named managed orchestrator key.
	Configuration string
	// BackendBinding guards the write against backend reassignment.
	BackendBinding string
	// StaticSelection guards the write against static configuration edits.
	StaticSelection chat.Selection
	// Selection is the operator-chosen model and thinking pair to remember.
	Selection chat.Selection
}

// OrchestratorCatalogUpdate records a guarded model-catalog cache update for one orchestrator configuration.
type OrchestratorCatalogUpdate struct {
	// Configuration is the named managed orchestrator key.
	Configuration string
	// BackendBinding guards the write against backend reassignment.
	BackendBinding string
	// Catalog holds the observed non-empty model inventory and image metadata.
	Catalog chat.CatalogSnapshot
	// ObservedAtMS records the observation timestamp in Unix milliseconds.
	ObservedAtMS int64
}

// NextSettings freezes the desired pair at the claim boundary.
type NextSettings struct {
	Revision int64                     // Settings revision frozen with Choice.
	Choice   mo.Option[chat.Selection] // Desired model and thinking override, if any.
}

// Reservation combines everything required by the creation commit.
type Reservation struct {
	Configuration string                  // Selected configuration name.
	Origin        delegation.Origin       // Initiator and workspace recorded for the conversation.
	Project       workspace.Project       // Canonical project registry metadata.
	WorktreeID    mo.Option[string]       // Optional durable checkout binding.
	Settings      ManagedSettings         // Frozen managed launch settings.
	Run           mo.Option[workflow.Run] // Initial workflow run assigned at creation.
}

// ManagedChange describes one ordered execution commit. Mutating a borrowed
// record without returning a successful change cannot advance durable state.
type ManagedChange struct {
	OutputOnly          bool                       // True when output is the only change to publish.
	Uploads             []chat.ImageInput          // New image bytes persisted alongside the change.
	Record              ManagedRecord              // Updated conversation record to commit.
	Bind, Title         string                     // New proof verifier to bind, or updated title.
	Revoke              bool                       // True to revoke the active bridge binding on release.
	Event               execution.EventKind        // Journal event kind recorded by this change.
	Item                chat.Item                  // History item payload emitted with Event.
	FinishOpen          string                     // Terminal disposition for pending open receipt.
	FinishInput         string                     // Terminal disposition for pending input receipt.
	Following           mo.Option[ManagedRecord]   // Immediately claimed queued record committed in order.
	Pending             mo.Option[chat.Message]    // Touched item for receipt and blob reconciliation.
	Restored            []chat.Message             // Definitely unsent members returned to pending.
	Remove              bool                       // True to delete Pending from the queue.
	CompactionResult    string                     // Terminal disposition for the admitted compaction.
	CompactionError     string                     // Diagnostic for an unsuccessful compaction.
	ActionResult        string                     // Disposition for the active steer/command.
	ActionError         string                     // Diagnostic for the active steer/command.
	Workflow            mo.Option[workflow.Run]    // Workflow run replacement committed with the change.
	NewCorrection       mo.Option[chat.Correction] // Newly admitted correction.
	UpdatedCorrection   mo.Option[chat.Correction] // Revision-fenced change to a selected correction.
	AuthorizeCorrection string                     // ID of the admitted head to grant exactly once.
	PlaceCorrections    bool                       // True when the stream is between assistant blocks.
	ReturnedAttempt     bool                       // True to mark the attempt returned before dispatch.
	// SaveDefault holds an optional guarded remembered-default write committed atomically.
	SaveDefault mo.Option[OrchestratorDefaultUpdate]
	// SaveCatalog holds an optional guarded orchestrator catalog write committed atomically.
	SaveCatalog mo.Option[OrchestratorCatalogUpdate]
}
type (

	// ChatDecision runs against the current writer snapshot without external I/O.
	ChatDecision func(ManagedRecord) (ManagedChange, error)

	// ReserveResult distinguishes fresh registration from receipt replay.
	ReserveResult struct {
		// State seeds the actor on fresh admission only.
		State chat.State
		// Receipt identifies the original operation.
		Receipt chat.Receipt
		// Replayed suppresses duplicate launches.
		Replayed bool
		// Registered signals a committed workspace registration.
		Registered bool
	}

	// ChangeResult carries the writer snapshot for no-ops and committed conversation and controls for writes.
	ChangeResult struct {
		// State excludes post-receipt correction reloads and is unused on replay.
		State chat.State
		// Receipt carries the operation coordinates.
		Receipt chat.Receipt
		// Replayed indicates receipt-only resolution.
		Replayed bool
	}

	// ManagedRepository serializes chat changes with receipt and activity writes.
	ManagedRepository interface {
		// ReserveChat admits a new conversation and any workspace registration atomically.
		ReserveChat(
			context.Context,
			chat.Intent,
			Reservation,
			string,
		) (ReserveResult, error)
		// ChangeChat loads the optional correction target in the writer snapshot before deciding.
		ChangeChat(
			context.Context,
			string,
			mo.Option[chat.Intent],
			mo.Option[string],
			ChatDecision,
		) (ChangeResult, error)
		ReadImage(context.Context, string, string) ([]byte, error)
		ActiveChats(context.Context) ([]string, error)
		// ReconcileOrchestrators reconciles durable per-orchestrator catalog and default state in one transaction.
		ReconcileOrchestrators(ctx context.Context, targets []OrchestratorTarget) error
		// ReadOrchestratorStates loads all reconciled per-orchestrator catalog and default rows.
		ReadOrchestratorStates(ctx context.Context) ([]chat.OrchestratorState, error)
		// ReadOrchestratorState loads one reconciled per-orchestrator state row by configuration name.
		ReadOrchestratorState(ctx context.Context, configuration string) (chat.OrchestratorState, bool, error)
		// SaveOrchestratorCatalog persists an observed non-empty catalog snapshot guarded by backend binding and timestamp.
		SaveOrchestratorCatalog(ctx context.Context, update OrchestratorCatalogUpdate) error
	}
)

// ManagedServices groups the ports needed for managed admission and recovery.
type ManagedServices struct {
	Stops     StopRepository
	DaemonURL string // Current loopback origin passed to subfleet mcp --url on managed launches.
	Signals   ChatSignals
	Bindings  BindingIssuer
	Store     ManagedRepository
	Catalog   ManagedCatalog
	Workflows ManagedWorkflow
}

// ChatSignals wakes observers and exposes unresolved managed execution faults.
type ChatSignals interface {
	// PublishBackgroundProgress records counts for one owner, handle epoch, and attempt.
	PublishBackgroundProgress(owner string, epoch, attemptID int64, progress chat.BackgroundProgress)
	// ClearBackgroundProgress removes the owning epoch's snapshot without clearing a newer handle's counts.
	ClearBackgroundProgress(owner string, epoch int64)
	// PublishStartupStatus records ephemeral starting progress for one owner and handle epoch.
	PublishStartupStatus(owner string, epoch int64, status string)
	// ClearStartupStatus removes the owning epoch's startup progress without clearing a newer handle.
	ClearStartupStatus(owner string, epoch int64)
	CallCommitted(string)
	// PublishChatFault pins an unresolved failure to a conversation version.
	PublishChatFault(chat.Fault)
	// ChatFaults returns unresolved failures keyed by conversation.
	ChatFaults() map[string]chat.Fault
	SubscribeHistory(string) (<-chan struct{}, func())
}

// SuggestionInvalidator supersedes drafts on committed turn starts and settlements.
type SuggestionInvalidator interface {
	// Invalidate cancels any in-flight generation for the chat.
	Invalidate(chatID string)
}

// TitleNotifier triggers background chat title generation after an initial fallback title commits
// and cancels in-flight generation when the operator manually renames a chat.
type TitleNotifier interface {
	// TriggerInitialTitle schedules one asynchronous title generation for attemptID of taskID.
	TriggerInitialTitle(taskID string, attemptID int64)
	// CancelTask cancels any in-flight background title generation for taskID.
	CancelTask(taskID string)
}

// Field names reported in managed execution validation and conflict errors.
const (
	taskField          = "task"
	configurationField = "configuration"
	revisionField      = "revision"
)

// unavailable supplies current state with a conflict, not a synthetic admission.
func unavailable(state chat.State) error {
	return workbench.ConflictError{
		Cause:   chat.ErrUnavailable,
		Field:   taskField,
		Current: mo.Some(state),
	}
}
