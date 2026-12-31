package execution

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// DriverEventKind discriminates messages on the actor's ordered driver stream.
type DriverEventKind uint8

// Driver event kinds for initial conversation acquisition and observation.
const (
	BackendSessionBound DriverEventKind = iota // BackendSessionBound reserves native conversation identity.
	LaunchBound                                // LaunchBound saves the selected continuation handler before spawn.
	RuntimeBound                               // RuntimeBound records the reserved target or its creation identity.
	CheckpointSaved                            // CheckpointSaved advances observation without new output.
	PrepareEffect                              // PrepareEffect checks eligibility before a launch or setup write.
	DispatchEffect                             // DispatchEffect rechecks a later step of a multi-write input.
	TurnEffect                                 // TurnEffect checks eligibility for an active instruction's side effect.
	RetryInput                                 // RetryInput records another dispatch of the same accepted instruction.
	StopInterruptIntent                        // StopInterruptIntent records an interrupt during explicit release.
	InputSent                                  // InputSent records intent to write plain input.
	GuidedInputSent                            // GuidedInputSent records intent to write input with task context.
	InterruptIntent                            // InterruptIntent records the current turn before a dependent interrupt.
	TurnAccepted                               // TurnAccepted records correlated native acknowledgment.
	SteeringQueued                             // SteeringQueued acknowledges insertion without transferring ownership.
	SteeringDelivered                          // SteeringDelivered confirms the queued prompt entered the active run.
	TurnConflict                               // TurnConflict reports ambiguous ownership without confirmed delivery.
	OverlappingStart                           // OverlappingStart confirms delivery but cannot attribute the two results.
	SubmissionRejected                         // SubmissionRejected orders an unsuccessful reply before subsequent output.
	Output                                     // Output carries normalized progress after acknowledgment.
	TurnSettled                                // TurnSettled carries the observed terminal result.
	ProcessExit                                // ProcessExit reports a reaped leader and its exit diagnostic.
	CapabilitiesChanged                        // CapabilitiesChanged replaces session options, never proving execution.
	ContextUsageUpdated                        // Handle-scoped snapshot or explicit invalidation.
	SessionUsageUpdated                        // Handle-scoped cumulative session token and cost snapshot.
	ObservationLost                            // ObservationLost reports a lost stream without proof of process exit.

	// BackgroundProgressChanged carries live attempt telemetry from an automatic delivery driver.
	BackgroundProgressChanged
	// StartupStatusChanged carries ephemeral progress text while a managed handle is starting.
	StartupStatusChanged
	// SteeringUncertain reports partial native delivery of an action identified by ItemID, with Cause.
	SteeringUncertain
	// SteeringRefused records a definitive refusal for the authorized operation identified by ItemID.
	SteeringRefused
	// TargetClosed fences new writes to the original native target while ordered observation drains.
	TargetClosed
	// BlockClosed closes the identified assistant block, optionally carrying its final replacement.
	BlockClosed
)

// ErrStaleHandle denies an effect or observation outside its eligible handle, attempt or phase.
var ErrStaleHandle = errors.New("stale session handle")

// DriverState carries opaque JSON updates; an explicitly empty runtime removes the retained resource.
type DriverState struct {
	Runtime     mo.Option[string] // Updated retained runtime identifier; empty Some clears it.
	Observation string            // Opaque driver observation checkpoint cursor.
}

// DriverEvent carries one variant and an optional durability barrier.
type DriverEvent struct {
	// BackgroundProgress supplies the authoritative snapshot for BackgroundProgressChanged.
	BackgroundProgress chat.BackgroundProgress
	// StartupStatus supplies the ephemeral live status text for StartupStatusChanged.
	StartupStatus string
	ContextUsage  mo.Option[execution.ContextUsage] // None clears a previously known snapshot.
	SessionUsage  mo.Option[execution.SessionUsage] // Cumulative backend-reported token and cost snapshot.
	// InterruptedAnswerID is set only for a provider-confirmed unfinished answer at settlement.
	InterruptedAnswerID mo.Option[string]
	Capabilities        chat.Capabilities // Updated session capabilities for CapabilitiesChanged events.
	// ItemID scopes normalized managed output to an attempt. A full snapshot replaces prior deltas.
	ItemID        string
	Delta         bool                            // True when Progress carries an incremental chunk.
	Kind          DriverEventKind                 // Event variant on the actor stream.
	HandleEpoch   uint64                          // Generation epoch of the publishing handle.
	AttemptID     int64                           // Required for candidate and active barriers, not observations.
	Ack           chan error                      // Optional barrier awaited by Publish.
	BackendID     mo.Option[string]               // Native backend conversation identifier when bound.
	Binding       PreparedLaunch                  // Driver binding saved on LaunchBound events.
	Progress      mo.Option[execution.Progress]   // Normalized Output or optional final replacement on BlockClosed.
	ProgressBatch []execution.Progress            // ProgressBatch shares the checkpoint or outcome of one observation.
	PriorTurns    int64                           // PriorTurns attributes delayed output to an earlier prompt.
	Result        mo.Option[execution.Settlement] // Terminal outcome payload for TurnSettled events.
	Cause         error                           // Underlying error for rejections, exits, or lost streams.
	DriverState   DriverState                     // Opaque runtime or observation update committed with the event.
	PaneScreen    string                          // Operator-only terminal snapshot captured on failure.
}

// NewBarrierEvent constructs an ordered authorization or durability barrier.
// Bind candidate and active-turn barriers with ForAttempt before publishing.
func NewBarrierEvent(kind DriverEventKind, epoch uint64) DriverEvent {
	event := newObservation(kind, epoch)
	event.Ack = make(chan error, 1)
	return event
}

// newObservation creates an ordered, unacknowledged handle event.
func newObservation(kind DriverEventKind, epoch uint64) DriverEvent {
	return DriverEvent{
		BackgroundProgress:  chat.BackgroundProgress{},
		StartupStatus:       "",
		ContextUsage:        mo.None[execution.ContextUsage](),
		SessionUsage:        mo.None[execution.SessionUsage](),
		InterruptedAnswerID: mo.None[string](),
		ItemID:              "",
		Delta:               false,
		Kind:                kind,
		Capabilities:        chat.Capabilities{},
		HandleEpoch:         epoch,
		AttemptID:           0,
		Ack:                 nil,
		BackendID:           mo.None[string](),
		Binding:             PreparedLaunch{},
		Progress:            mo.None[execution.Progress](),
		ProgressBatch:       nil,
		PriorTurns:          0,
		Result:              mo.None[execution.Settlement](),
		Cause:               nil,
		DriverState:         DriverState{},
		PaneScreen:          "",
	}
}

// ForAttempt correlates a barrier with the launch or input that caused it.
func (ev DriverEvent) ForAttempt(id int64) DriverEvent {
	ev.AttemptID = id
	return ev
}

// NewBackgroundProgressEvent constructs a live snapshot for a managed input attempt.
func NewBackgroundProgressEvent(epoch uint64, attemptID int64, progress chat.BackgroundProgress) DriverEvent {
	event := newObservation(BackgroundProgressChanged, epoch).ForAttempt(attemptID)
	event.BackgroundProgress = progress
	return event
}

// NewStartupStatusEvent publishes ephemeral startup progress text for a starting managed handle.
func NewStartupStatusEvent(epoch uint64, status string) DriverEvent {
	event := newObservation(StartupStatusChanged, epoch)
	event.StartupStatus = status
	return event
}

// NewContextUsageEvent publishes telemetry without a durability barrier.
func NewContextUsageEvent(epoch uint64, usage mo.Option[execution.ContextUsage]) DriverEvent {
	event := newObservation(ContextUsageUpdated, epoch)
	event.ContextUsage = usage
	return event
}

// NewSessionUsageEvent publishes cumulative session telemetry without a durability barrier.
func NewSessionUsageEvent(epoch uint64, usage execution.SessionUsage) DriverEvent {
	event := newObservation(SessionUsageUpdated, epoch)
	event.SessionUsage = mo.Some(usage)
	return event
}

// NewBackendBoundEvent reserves the backend identity before spawn.
func NewBackendBoundEvent(epoch uint64, id string) DriverEvent {
	event := NewBarrierEvent(BackendSessionBound, epoch)
	event.BackendID = mo.Some(id)
	return event
}

// NewLaunchBoundEvent saves the binding before launching the continuation.
func NewLaunchBoundEvent(epoch uint64, binding PreparedLaunch) DriverEvent {
	event := NewBarrierEvent(LaunchBound, epoch)
	event.Binding = binding
	return event
}

// NewOutputEvent constructs normalized progress for the active turn.
func NewOutputEvent(epoch uint64, progress execution.Progress) DriverEvent {
	event := newObservation(Output, epoch)
	event.Progress = mo.Some(progress)
	return event
}

// NewBlockClosedEvent closes one assistant item after persisting any supplied final replacement.
func NewBlockClosedEvent(
	epoch uint64,
	attemptID int64,
	itemID string,
	final mo.Option[execution.Progress],
) DriverEvent {
	event := newObservation(BlockClosed, epoch).ForAttempt(attemptID)
	event.ItemID, event.Progress = itemID, final
	return event
}

// NewSettlementEvent reports a terminal observation after all preceding outputs.
func NewSettlementEvent(epoch uint64, result execution.Settlement) DriverEvent {
	event := newObservation(TurnSettled, epoch)
	event.Result = mo.Some(result)
	return event
}

// NewExitEvent reports the process's actual exit cause.
func NewExitEvent(epoch uint64, cause error) DriverEvent {
	return newDriverFailure(ProcessExit, epoch, cause)
}

// NewObservationLostEvent reports the original stream fault without assigning a process exit.
func NewObservationLostEvent(epoch uint64, cause error) DriverEvent {
	return newDriverFailure(ObservationLost, epoch, cause)
}

// newDriverFailure carries a driver-classified terminal observation.
func newDriverFailure(kind DriverEventKind, epoch uint64, cause error) DriverEvent {
	event := newObservation(kind, epoch)
	event.Cause = cause
	return event
}

// Publish sends an event and waits for its barrier, if present.
// A stop handoff acknowledges receipt before replay to let the driver finish closing.
func (ev DriverEvent) Publish(ctx context.Context, events chan<- DriverEvent) error {
	select {
	case events <- ev:
	case <-ctx.Done():
		return ctx.Err()
	}
	if ev.Ack == nil {
		return nil
	}
	select {
	case err := <-ev.Ack:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
