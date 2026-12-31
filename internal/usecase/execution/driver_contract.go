package execution

import (
	"context"
	"fmt"

	"github.com/samber/mo"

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
	Launch  PreparedLaunch // Saved driver binding owning the resource.
	Runtime string         // Opaque persisted resource identifier.
}

// RecoveryRequest carries the authorized operation and the native evidence needed to perform it.
type RecoveryRequest struct {
	Resource   RetainedResource  // Persisted driver binding and runtime identity to inspect.
	Operation  RecoveryOperation // Authorized recovery mode for this resource.
	Epoch      uint64            // Fresh actor fence epoch stamped onto emitted events.
	BackendID  string            // Native conversation identifier recorded before restart.
	Checkpoint string            // Last persisted observation cursor.
}

// RecoveredHandle identifies a verified resource even when startup can only release it.
type RecoveredHandle struct {
	Handle           AgentHandle           // Live handle returned for reattachment or cleanup.
	Activate         func(context.Context) // Activate starts local observations only after successful startup.
	Observations     []DriverEvent         // Observations are the read-only drain of an interrupted turn.
	LossProgress     []execution.Progress  // LossProgress precedes the disposition without advancing the cursor.
	InspectionFailed bool                  // InspectionFailed distinguishes an I/O failure from missing identity.
	Gone             bool                  // True when the driver verified the retained resource no longer exists.
	PaneScreen       string                // Operator-only terminal snapshot captured during recovery.
	Exited           bool                  // True when the retained process exited before recovery.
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
	Initiator      string         // Operator or parent agent identity authorizing the launch.
	Agent          string         // Configured delegated agent name.
	Depth          uint64         // Delegation nesting depth of the new session.
	IdleTTLSeconds int            // Idle handle lifetime in seconds; zero disables eviction.
	Role           config.Agent   // Agent role configuration frozen for launch.
	Backend        config.Backend // Backend configuration selected for the role.
	ServerSettings []byte         // Encoded driver-specific server settings snapshot.
	ManagedAgent   string         // Managed agent identifier referenced by this launch, if any.
}

// PreparedLaunch identifies the selected executable and its immutable driver configuration.
type PreparedLaunch struct {
	Driver           driver.Kind // Driver implementation owning this launch binding.
	HandlerID        string      // Selected driver handler identifier.
	InstalledVersion string      // Detected CLI version recorded at preparation time.
	Snapshot         []byte      // Opaque immutable driver configuration payload.
	ManagedAgent     string      // Managed agent definition bound by the launch, if any.
}

// LaunchRequest identifies the handle and the candidate acquiring it. Warm input has its own attempt.
type LaunchRequest struct {
	ID           string                            // Durable session or managed task ID.
	PhysicalCWD  string                            // Canonical working directory path for the process.
	Agent        string                            // Configured delegated agent name.
	Depth        uint64                            // Delegation nesting depth.
	Epoch        uint64                            // Handle generation epoch fencing driver events.
	AttemptID    int64                             // Attempt identifier acquiring or launching the handle.
	BackendID    string                            // Native conversation ID when resuming an existing session.
	Observation  string                            // Last persisted observation cursor for continuation.
	SessionUsage mo.Option[execution.SessionUsage] // Last persisted cumulative usage baseline for resuming drivers.
}

// Prompt associates one message body with its ordered attachments.
type Prompt struct {
	Text   string            // Operator text, possibly empty.
	Images []chat.ImageInput // Only this message's images.
}

// OverflowError guarantees a native size rejection before dispatch.
type OverflowError struct {
	Cause error // Original encoder diagnostic.
}

// Error exposes the native diagnostic.
func (e OverflowError) Error() string { return e.Cause.Error() }

// Unwrap retains the original error chain.
func (e OverflowError) Unwrap() error { return e.Cause }

// Input keeps task context separate until the backend recognizes native commands.
type Input struct {
	Trailing  []Prompt          // Remaining messages after Text and Images, in FIFO order.
	Images    []chat.ImageInput // Image attachments resolved for managed inputs.
	AttemptID int64             // Attempt identifier for correlating driver barriers.
	Text      string            // User or caller prompt body.
	Context   string            // Workflow guidance prepended for non-command prompts.
}

// Prompts marks grouped boundaries even where the following member has no text.
func (in Input) Prompts() []Prompt {
	const label = "Message %d:\n%s"
	group := make([]Prompt, 1, len(in.Trailing)+1)
	group[0] = Prompt{
		Text:   in.Text,
		Images: in.Images,
	}
	group = append(group, in.Trailing...)
	if len(group) > 1 {
		for i := range group {
			group[i].Text = fmt.Sprintf(label, i+1, group[i].Text)
		}
	}
	return group
}

// Message pairs the wire text with the input barrier that records whether it includes task context.
func (in Input) Message(command bool) (string, DriverEventKind) {
	if command || in.Context == "" {
		return in.Text, InputSent
	}
	return in.Context + in.Text, GuidedInputSent
}
