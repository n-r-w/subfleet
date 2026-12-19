package execution

import (
	"context"
	"errors"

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
	RetryProof  func() (string, bool)                   // Rotate the attempt bridge proof before another native open.
	ListedTools func(context.Context) ([]string, error) // First SDK inventory for this binding.
	Guidance    string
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
	Choice         config.ManagedOrchestrator
	Backend        config.Backend
	ServerSettings []byte
	IdleTTLSeconds int
}

// ManagedCatalog selects one reviewed launch and optional permitted definition.
type ManagedCatalog interface {
	ManagedDefinition(string, string) (workflow.Definition, error)
	ManagedLaunch(string, string, string) (ManagedSettings, mo.Option[workflow.Definition], error)
}

// ManagedWorkflow prepares an initial standalone run and reloads current guidance.
type ManagedWorkflow interface {
	PrepareWorkflow(workflow.Definition) workflow.Run
	ManagedGuidance(context.Context, string) (string, error)
}

// ManagedRetainable reports whether a managed handle remains reusable after a clean Interrupt.
type ManagedRetainable interface {
	RetainAfterStop() bool
}

// ManagedRecord is read on the writer at decision time, including tool effects.
type ManagedRecord struct {
	State         chat.State
	CWD, NativeID string
	ProvisionalID mo.Option[string] // Input target, not a resume target until execution is proven.
	Message       chat.Message
	Queued        bool
	Selection     NextSettings
	Run           mo.Option[workflow.Run]
	GitCommonDir  mo.Option[string]
	Settings      ManagedSettings
	Prepared      PreparedLaunch
	Evidence      bool
}

// NextSettings freezes the desired pair at the claim boundary.
type NextSettings struct {
	Revision int64
	Choice   mo.Option[chat.Selection]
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
	Uploads                   []chat.ImageInput
	Record                    ManagedRecord
	Bind, Title               string
	Revoke                    bool
	Event                     execution.EventKind
	Item                      chat.Item
	FinishOpen, FinishInput   string
	Following                 mo.Option[ManagedRecord]
	Pending                   mo.Option[chat.Message]
	Remove                    bool
	ActionResult, ActionError string
	Workflow                  mo.Option[workflow.Run]
}
type (

	// ChatDecision runs against the current writer snapshot without external I/O.
	ChatDecision func(ManagedRecord) (ManagedChange, error)

	// ManagedRepository serializes chat changes with receipt and activity writes.
	ManagedRepository interface {
		ReserveChat(context.Context, chat.Intent, Reservation, string) (chat.Receipt, bool, error)
		ChangeChat(context.Context, string, mo.Option[chat.Intent], ChatDecision) (chat.Receipt, bool, error)
		ReadImage(context.Context, string, string) ([]byte, error)
		ActiveChats(context.Context) ([]string, error)
	}
)

// ManagedServices groups the ports needed for managed admission and recovery.
type ManagedServices struct {
	Stops     StopRepository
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
	ChatFaults() map[string]chat.State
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
