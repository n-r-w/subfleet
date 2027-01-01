package execution

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// StopFenceDecision returns the reviewed scope, durable plan and updated root.
type StopFenceDecision func(BranchSnapshot) (branch.Scope, branch.FencePlan, chat.State, error)

// StopSettlementDecision returns the terminal disposition when settled and whether to release exclusions.
type StopSettlementDecision func([]branch.MemberStatus) (disposition string, settled, release bool)

// StopRecoveryDecision checks restored generations and their operations independently.
type StopRecoveryDecision struct {
	// Clear verifies a retained member using current session or managed state.
	Clear func(phase execution.Attempt, hasRuntime, hasOutcome bool, managedStatus string) bool
	// Release verifies all members after retention updates.
	Release func([]branch.MemberStatus) bool
}

// StopRepository keeps membership, exclusions and pending launches in the admission writer.
type StopRepository interface {
	// ReadBranchSnapshot pins the lineage and exclusions in one read.
	ReadBranchSnapshot(context.Context, branch.Target) (BranchSnapshot, error)
	// TransactStop revalidates and stores a new intent in one writer decision.
	TransactStop(context.Context, chat.Intent, branch.Target, StopFenceDecision) (chat.Receipt, branch.Scope, error)
	// ReconcileOutstandingStops verifies cleanup before resuming unfinished drains.
	ReconcileOutstandingStops(context.Context, StopRecoveryDecision) ([]branch.Node, error)
	// FinishStopMember publishes one drain to all overlapping operations.
	FinishStopMember(context.Context, branch.Node, branch.Result, StopSettlementDecision) error
	ReserveLaunch(context.Context, string, string, string, string) error
	ForgetLaunch(context.Context, string) error
	Fenced(context.Context, string) error
}

//go:generate go tool mockgen -destination=repository_mock_test.go -package=execution -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/execution SessionRepository,ViewReader,StopRepository,ManagedRepository,ChatSignals

//go:generate go tool mockgen -destination=selection_mock_test.go -package=execution -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/execution CatalogPolicy,ProjectDirResolver,Driver,CheckoutInspector

//go:generate go tool mockgen -destination=handle_mock_test.go -package=execution -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/execution AgentHandle

//go:generate go tool mockgen -destination=publisher_mock_test.go -package=execution -build_constraint=!integration . LivePublisher,WorkflowSupport,QuotaTurnNotifier,TitleNotifier,SuggestionInvalidator

// ManagedSteerer must verify the active attempt immediately before the native
// write and publish SteeringDelivered with the operation ID only on proof.
type ManagedSteerer interface {
	Steer(context.Context, chat.Action, []chat.ImageInput) error
}

// ManagedCommander handles advertised standalone commands without ordinary turn context.
type ManagedCommander interface {
	Command(context.Context, chat.Action) error
}

// ManagedSelector updates an idle session. Publish the confirmed capability
// snapshot before returning, including any clamped effective pair.
type ManagedSelector interface {
	SelectSettings(context.Context, chat.Selection) error
}

// ManagedCompactor compacts a live session without submitting an ordinary turn.
type ManagedCompactor interface {
	Compact(context.Context) error
}

// BindingIssuer supplies launch-scoped bridge proofs and caller identity lookups for execution.
type BindingIssuer interface {
	IssueBinding() ManagedProof
	ResolveManagedRoot(ctx context.Context, ownerID string) (projectKey string, excluded bool, err error)
	IdentifyForDiscovery(ctx context.Context, sessionID mo.Option[string]) (delegation.Identity, error)
}

// ManagedProof stays with the handle. Persist only Verifier; retire on every exit path.
type ManagedProof struct {
	Proof, Verifier      string                                  // Raw bridge proof and persisted verifier.
	RetryProof           func() (string, bool)                   // Rotates the bridge proof for a retry open.
	SetWaitLimit         func(mo.Option[time.Duration])          // Sets the live bridge wait ceiling.
	SetAutomaticDelivery func(bool)                              // Sets the live bridge delivery capability.
	Ready                <-chan struct{}                         // Closed after the first bound tool listing.
	ListedTools          func(context.Context) ([]string, error) // Lists tools on the bound MCP connection.
	Retire               func()                                  // Invalidates the proof on open error or exit.
}

// LivePublisher receives observations after execution decisions and journal writes.
type LivePublisher interface {
	ExecutionCommitted(id string)
	// OutputCommitted announces durable output that leaves execution metadata unchanged.
	OutputCommitted(id string, hasRootText bool)
	NotifyWorkspaceChanged()
	PublishFault(view delegation.View)
}

// QuotaTurnNotifier receives a settled turn's frozen launch identity after durable commit.
type QuotaTurnNotifier interface {
	// NotifyTurnSettled schedules a quota refresh for the subscription identified by a committed turn's launch snapshot.
	NotifyTurnSettled(driverKind driver.Kind, launchSnapshot []byte)
}

// ProjectDirResolver validates working directories and identifies shared Git repositories.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(path string) (string, error)
	ResolveGitCommonDir(ctx context.Context, cwd string) (mo.Option[string], error)
}

// CheckoutInspector provides the live checkout identity for comparison with a managed task's binding.
type CheckoutInspector interface {
	InspectCheckout(context.Context, string) (workspace.CheckoutInfo, error)
}

// ViewReader resolves delegated sessions and reviewed operations for command decisions.
type ViewReader interface {
	ReadReceipt(ctx context.Context, id string) (chat.Intent, chat.Receipt, error)
	ReadSessions(ctx context.Context, owner, localID string) ([]delegation.View, error)
}

// SessionRepository owns durable session reservations and ordered turn state.
type SessionRepository interface {
	CreateSession(ctx context.Context, data NewSession) (delegation.View, error)
	AdmitAttempt(ctx context.Context, state execution.State, promptNumber int64, callID mo.Option[string]) error
	CommitTurn(ctx context.Context, update TurnUpdate, following ...TurnUpdate) (lastSeq int64, err error)
	UpdateSessionMetrics(
		ctx context.Context,
		sessionID string,
		contextUsage mo.Option[execution.ContextUsage],
		sessionUsage mo.Option[execution.SessionUsage],
	) error
	ConsumeDelivery(ctx context.Context, sessionID string, attemptID int64, at time.Time) error
	ReadLaunch(ctx context.Context, id string) (SavedLaunch, error)
	ReadRecovery(ctx context.Context) ([]RecoveryRecord, error)
	ReadSavedAgentReferences(ctx context.Context, kind driver.Kind) ([]driver.AgentReference, error)
}

// WorkflowSupport supplies task guidance and records failures of bound starts.
type WorkflowSupport interface {
	ReportWorkflowFailure(
		ctx context.Context,
		operation string,
		origin delegation.Origin,
		sessionID mo.Option[string],
		runID string,
		cause error,
	)
	Guidance(context.Context, string, delegation.Origin, mo.Option[workflow.Run]) (string, error)
}

// CatalogPolicy selects launches against the active configuration.
type CatalogPolicy interface {
	SelectLaunch(actor delegation.Identity, agent string) (LaunchSettings, mo.Option[workflow.Definition], error)
}

// RecoveryRecord combines the last committed turn with the facts needed for startup disposition.
type RecoveryRecord struct {
	PendingRunID mo.Option[string] // Workflow run ID awaiting settlement, if any.
	View         delegation.View   // Last committed session view.
	Saved        SavedLaunch       // Immutable launch record saved for continuation.

	StartedAt time.Time // Timestamp when the active turn started.

	LaunchError error // Earlier validation or load error carried into recovery disposition.
}
