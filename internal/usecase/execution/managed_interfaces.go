package execution

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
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

// ManagedOpen supplies the proof only to the scoped bridge, never to the prompt.
// Guidance includes the frozen instructions and current workflow, ready for native setup.
type ManagedOpen struct {
	DaemonURL   string // Current loopback origin for subfleet mcp --url, including on cold resume.
	Request     LaunchRequest
	Proof       string
	ListedTools func(context.Context) ([]string, error) // First SDK inventory for this binding.
	Guidance    string
}

// ManagedSettings freezes the role-independent launch intent before any process work.
type ManagedSettings struct {
	Choice         config.ManagedOrchestrator
	Backend        config.Backend
	ServerSettings []byte
	IdleTTLSeconds int
}

// ManagedCatalog selects one reviewed launch and optional permitted definition.
type ManagedCatalog interface {
	ManagedLaunch(string, string, string) (ManagedSettings, mo.Option[workflow.Definition], error)
}

// ManagedWorkflow prepares an initial standalone run and reloads current guidance.
type ManagedWorkflow interface {
	PrepareWorkflow(workflow.Definition) workflow.Run
	ManagedGuidance(context.Context, string) (string, error)
}

// ManagedRecord is read on the writer at decision time, including tool effects.
type ManagedRecord struct {
	State                 chat.State
	CWD, NativeID, Prompt string
	Settings              ManagedSettings
	Prepared              PreparedLaunch
	Evidence              bool
}

// Reservation combines everything required by the creation commit.
type Reservation struct {
	Configuration, GitError string
	Origin                  delegation.Origin
	Settings                ManagedSettings
	Run                     mo.Option[workflow.Run]
}

// ManagedChange describes one ordered execution commit. Mutating a borrowed
// record without returning a successful change cannot advance durable state.
type ManagedChange struct {
	Record                  ManagedRecord
	Bind, Title             string
	Revoke                  bool
	Event                   execution.EventKind
	Item                    chat.Item
	FinishOpen, FinishInput string
}
type (

	// ChatDecision runs against the current writer snapshot without external I/O.
	ChatDecision func(ManagedRecord) (ManagedChange, error)

	// ManagedRepository serializes chat changes with receipt and activity writes.
	ManagedRepository interface {
		ReserveChat(context.Context, chat.Intent, Reservation, string) (chat.Receipt, bool, error)
		ChangeChat(context.Context, string, mo.Option[chat.Intent], ChatDecision) (chat.Receipt, bool, error)
		ActiveChats(context.Context) ([]string, error)
	}
)

// ManagedServices groups the ports needed for managed admission and recovery.
type ManagedServices struct {
	DaemonURL string
	Signals   ChatSignals
	Bindings  BindingIssuer
	Store     ManagedRepository
	Catalog   ManagedCatalog
	Workflows ManagedWorkflow
}

// ChatSignals wakes observers and exposes failed durability barriers.
type ChatSignals interface {
	CallCommitted(string)
	PublishChatFault(chat.State)
	SubscribeHistory(string) (<-chan struct{}, func())
}

// unavailable supplies current state with a conflict, not a synthetic admission.
func unavailable(state chat.State) error {
	return workbench.ConflictError{
		Cause:   chat.ErrUnavailable,
		Field:   "task",
		Current: mo.Some(state),
	}
}
