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

// AgentHandle submits input, drains explicit interruption and releases its owned process.
type AgentHandle interface {
	ConfirmResume(ctx context.Context, req LaunchRequest) error
	Submit(ctx context.Context, input Input, followUp bool) error
	Interrupt(ctx context.Context) ([]DriverEvent, error)
	Close() error
}

// LaunchSettings contains the authorized role and installation settings.
type LaunchSettings struct {
	Initiator      string         // Operator or parent agent identity authorizing the launch.
	Agent          string         // Configured delegated agent name.
	Depth          uint64         // Delegation nesting depth of the new session.
	IdleTTLSeconds int            // Idle handle lifetime in seconds; zero disables eviction.
	Role           config.Agent   // Agent role configuration frozen for launch.
	Backend        config.Backend // Backend configuration selected for the role.

	ManagedAgent string // Managed agent identifier referenced by this launch, if any.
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
	ID          string // Durable session or managed task ID.
	PhysicalCWD string // Canonical working directory path for the process.
	Agent       string // Configured delegated agent name.
	Depth       uint64 // Delegation nesting depth.
	Epoch       uint64 // Handle generation epoch fencing driver events.
	AttemptID   int64  // Attempt identifier acquiring or launching the handle.
	BackendID   string // Native conversation ID when resuming an existing session.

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

// ComposeGuidance places frozen instructions before live guidance.
func ComposeGuidance(frozen, dynamic string) string {
	const separator = "\n\n"
	if frozen == "" {
		return dynamic
	}
	if dynamic == "" {
		return frozen
	}
	return frozen + separator + dynamic
}

// Input keeps task context separate until the backend recognizes native commands.
type Input struct {
	Trailing  []Prompt          // Remaining messages after Text and Images, in FIFO order.
	Images    []chat.ImageInput // Image attachments resolved for managed inputs.
	AttemptID int64             // Attempt identifier for correlating driver barriers.
	Text      string            // User or caller prompt body.
	Frozen    string            // Configured managed instructions, separate from dynamic context.
	Context   string            // Workflow guidance prepended for non-command prompts.
}

// CombinedGuidance supplies managed adapters with a single instruction channel.
func (in Input) CombinedGuidance() string { return ComposeGuidance(in.Frozen, in.Context) }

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
