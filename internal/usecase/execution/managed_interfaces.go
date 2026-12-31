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

// ManagedOpen supplies the proof only to the scoped bridge, never to the prompt.
// Guidance includes the frozen instructions and current workflow, ready for native setup.
type ManagedOpen struct {
	DaemonURL   string                                  // Current loopback origin for subfleet mcp --url.
	Request     LaunchRequest                           // Session and handle identity for this open attempt.
	Proof       string                                  // Launch-scoped bridge proof passed to the MCP shim.
	RetryProof  func() (string, bool)                   // Rotate the attempt bridge proof before another native open.
	ListedTools func(context.Context) ([]string, error) // First SDK inventory for this binding.
	Guidance    string                                  // Combined instructions and active workflow guidance.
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
	Choice         config.ManagedOrchestrator // Selected orchestrator preset and optional instructions.
	Backend        config.Backend             // Backend configuration resolved for the choice.
	ServerSettings []byte                     // Encoded driver-specific server settings snapshot.
	IdleTTLSeconds int                        // Idle handle lifetime in seconds; zero disables eviction.
	ManagedAgent   string                     // Materialized managed definition bound at creation, if any.
}

//go:generate go tool mockgen -destination=managed_mock_test.go -package=execution -build_constraint=!integration . BindingIssuer,ManagedCatalog,ManagedWorkflow

// ManagedCatalog selects one reviewed launch, optional permitted definition, and live memory access.
type ManagedCatalog interface {
	ManagedDefinition(string, string) (workflow.Definition, error)
	ManagedLaunch(string, string, string) (ManagedSettings, mo.Option[workflow.Definition], error)
	MemoryAccess(actor delegation.Identity) memory.Scope
}

// ManagedWorkflow prepares an initial standalone run and reloads current guidance.
type ManagedWorkflow interface {
	PrepareWorkflow(workflow.Definition) workflow.Run
	ManagedGuidance(context.Context, string) (string, error)
}

// ManagedRecord is read on the writer at decision time, including tool effects.
type ManagedRecord struct {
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
	OutputOnly                bool                       // True when output is the only change to publish.
	Uploads                   []chat.ImageInput          // New image bytes persisted alongside the change.
	Record                    ManagedRecord              // Updated conversation record to commit.
	Bind, Title               string                     // New proof verifier to bind, or updated conversation title.
	Revoke                    bool                       // True to revoke the active bridge binding on release.
	Event                     execution.EventKind        // Journal event kind recorded by this change.
	Item                      chat.Item                  // History item payload emitted with Event.
	FinishOpen, FinishInput   string                     // Terminal dispositions for pending open or input receipts.
	Following                 mo.Option[ManagedRecord]   // Immediately claimed queued record committed in order.
	Pending                   mo.Option[chat.Message]    // Touched item for receipt and blob reconciliation.
	Restored                  []chat.Message             // Definitely unsent members returned to pending.
	Remove                    bool                       // True to delete Pending from the queue.
	CompactionResult          string                     // Terminal disposition for the admitted compaction.
	CompactionError           string                     // Diagnostic for an unsuccessful compaction.
	ActionResult, ActionError string                     // Disposition and diagnostic for the active steer/command.
	Workflow                  mo.Option[workflow.Run]    // Workflow run replacement committed with the change.
	NewCorrection             mo.Option[chat.Correction] // Newly admitted correction, independent of the selected head.
	UpdatedCorrection         mo.Option[chat.Correction] // Revision-fenced change to a selected correction.
	AuthorizeCorrection       string                     // ID of the admitted head to grant exactly once.
	PlaceCorrections          bool                       // True when the observed stream is between assistant blocks.
}
type (

	// ChatDecision runs against the current writer snapshot without external I/O.
	ChatDecision func(ManagedRecord) (ManagedChange, error)

	// ManagedRepository serializes chat changes with receipt and activity writes.
	ManagedRepository interface {
		ReserveChat(
			context.Context,
			chat.Intent,
			Reservation,
			string,
		) (receipt chat.Receipt, replayed, registered bool, err error)
		// ChangeChat loads the optional correction target in the writer snapshot before deciding.
		ChangeChat(
			context.Context,
			string,
			mo.Option[chat.Intent],
			mo.Option[string],
			ChatDecision,
		) (chat.Receipt, bool, error)
		ReadImage(context.Context, string, string) ([]byte, error)
		ActiveChats(context.Context) ([]string, error)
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
	PublishChatFault(chat.State)
	ChatFaults() map[string]chat.State
	SubscribeHistory(string) (<-chan struct{}, func())
}

// TitleNotifier triggers background chat title generation after an initial fallback title commits
// and cancels in-flight generation when the operator manually renames a chat.
type TitleNotifier interface {
	// TriggerInitialTitle schedules one asynchronous title generation for attemptID of taskID.
	TriggerInitialTitle(taskID string, attemptID int64)
	// CancelTask cancels any in-flight background title generation for taskID.
	CancelTask(taskID string)
}

// unavailable supplies current state with a conflict, not a synthetic admission.
func unavailable(state chat.State) error {
	return workbench.ConflictError{
		Cause:   chat.ErrUnavailable,
		Field:   "task",
		Current: mo.Some(state),
	}
}
