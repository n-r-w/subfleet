package execution

import (
	"context"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Driver prepares and launches an initial or saved conversation.
type Driver interface {
	PrepareLaunch(ctx context.Context, settings LaunchSettings, physicalCWD string) (PreparedLaunch, error)
	PrepareResume(ctx context.Context, saved PreparedLaunch, physicalCWD string) (PreparedLaunch, error)
	ValidateSaved(saved PreparedLaunch) error
	Launch(
		ctx context.Context,
		prepared PreparedLaunch,
		req LaunchRequest,
		events chan<- DriverEvent,
	) (AgentHandle, error)
}

// RetainedDriver recovers only a persisted resource, without launching or sending input.
type RetainedDriver interface {
	Recover(ctx context.Context, request RecoveryRequest, events chan<- DriverEvent) (RecoveredHandle, error)
	ReleaseResource(ctx context.Context, resource RetainedResource) error
}

// RecoveryOperation is the observation the session manager authorizes for a retained resource.
type RecoveryOperation uint8

// Recovery operations distinguish ownership checks from observation of a conversation.
const (
	InspectRetained  RecoveryOperation = iota // InspectRetained checks resource ownership for cleanup only.
	ReattachSettled                           // ReattachSettled attaches without observing a finished turn.
	ObserveAccepted                           // ObserveAccepted resumes observation of an accepted turn.
	DrainInterrupted                          // DrainInterrupted reads terminal evidence without repeating input.
)

// RetainedResource carries the saved driver data needed to identify the original resource.
type RetainedResource struct {
	Launch  PreparedLaunch
	Runtime string
}

// RecoveryRequest carries the authorized operation and the native evidence needed to perform it.
type RecoveryRequest struct {
	Resource   RetainedResource
	Operation  RecoveryOperation
	Epoch      uint64
	BackendID  string
	Checkpoint string
}

// RecoveredHandle identifies a verified resource even when startup can only release it.
type RecoveredHandle struct {
	Handle           AgentHandle
	Activate         func(context.Context) // Activate starts local observations only after successful startup.
	Observations     []DriverEvent         // Observations are the read-only drain of an interrupted turn.
	LossProgress     []execution.Progress  // LossProgress precedes the disposition without advancing the cursor.
	InspectionFailed bool                  // InspectionFailed distinguishes an I/O failure from missing identity.
	Gone             bool
	PaneScreen       string
	Exited           bool
}

// AgentHandle submits input, drains explicit interruption and releases its owned process.
type AgentHandle interface {
	ConfirmResume(ctx context.Context, req LaunchRequest) error
	Submit(ctx context.Context, input Input, followUp bool) error
	Interrupt(ctx context.Context) ([]DriverEvent, error)
	Close() error
}

// AttachableHandle exposes a verified live terminal target while the handle owns it.
type AttachableHandle interface {
	AttachHint() execution.AttachHint
}

// LaunchSettings contains the authorized role and installation settings.
type LaunchSettings struct {
	Initiator      string
	Agent          string
	Depth          uint64
	IdleTTLSeconds int
	Role           config.Agent
	Backend        config.Backend
	ServerSettings []byte
	ManagedAgent   string
}

// PreparedLaunch identifies the selected executable and its immutable driver configuration.
type PreparedLaunch struct {
	Driver           driver.Kind
	HandlerID        string
	InstalledVersion string
	Snapshot         []byte
	ManagedAgent     string
}

// LaunchRequest identifies the handle and the candidate acquiring it. Warm input has its own attempt.
type LaunchRequest struct {
	ID          string
	PhysicalCWD string
	Agent       string
	Depth       uint64
	Epoch       uint64
	AttemptID   int64
	BackendID   string
	Observation string
}

// Input keeps task context separate until the backend recognizes native commands.
type Input struct {
	Images    []chat.ImageInput
	AttemptID int64
	Text      string
	Context   string
}

// Message pairs the wire text with the input barrier that records whether it includes task context.
func (in Input) Message(command bool) (string, DriverEventKind) {
	if command || in.Context == "" {
		return in.Text, InputSent
	}
	return in.Context + in.Text, GuidedInputSent
}
