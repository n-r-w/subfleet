// Package submission implements Pi's correlated RPC prompt submission, steering, interruption, and stream dispatch.
package submission

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

const (
	extensionCommandPrefix = "command:" // extensionCommandPrefix scopes the native error to its command.
	roleUser               = "user"     // roleUser identifies the input delivery event in Pi's stream.
	blockText              = "text"     // blockText is a model or user text block.
)

var (
	// errSteeringQueued separates acknowledgement of insertion from the start of a run.
	errSteeringQueued = errors.New("backend Pi acknowledged queue insertion")
	// errSteeringAmbiguous explains why untagged output cannot safely move to the candidate.
	errSteeringAmbiguous = errors.New("backend Pi steering delivery could not be correlated with the queued input")
)

// rpcCall shares one outstanding command with the ordered reader.
type rpcCall struct {
	wake             *interruptWake                     // Private companion for a qualified managed abort.
	promptSkill      nativeCommand                      // Verified skill for a managed image prompt, if any.
	steer            *managedSteer                      // Reader-owned delivery tracker for a managed steer only.
	attemptID        int64                              // Caller attempt associated with the command.
	command          framing.Command                    // Wire command sent to Pi.
	reply            chan error                         // Buffered reply channel signaled once on completion.
	source           string                             // Extension command scope when invoking a slash command.
	mu               sync.Mutex                         // Guards drained and unconfirmedAbort during abort drains.
	drained          []executionuc.DriverEvent          // Events buffered while an abort is in flight.
	unconfirmedAbort *executionuc.DriverEvent           // Deferred settlement if abort finishes unconfirmed.
	body             jsontext.Value                     // Raw JSON acknowledgment frame for non-prompt RPCs.
	cleanupEvidence  mo.Option[executionuc.DriverEvent] // Uncertain delivery to publish once the native slot is clear.
}

// Transport owns correlated RPC command writes and loss classification for one Pi process.
type Transport struct {
	process       *proc.Process
	readerDone    <-chan struct{}         // Closed when the protocol reader goroutine exits.
	rpc           sync.Mutex              // Serializes command ownership across managed and delegated RPC calls.
	pending       atomic.Pointer[rpcCall] // Currently outstanding RPC command, if any.
	window        atomic.Int64            // Active model capacity shared between RPC queries and the event reader.
	totalsMu      sync.Mutex              // Serializes cumulative usage updates between stats and stream events.
	baselineKnown bool                    // Reports whether totals has an established session baseline.
	totals        execution.SessionUsage  // Cumulative session token and cost totals synchronized with Pi.
	epoch         uint64                  // Handle epoch attached to emitted driver events.
	events        chan<- executionuc.DriverEvent
	managed       *managedSession // Managed session state when opened via OpenManaged.
}

// Transport implements the managed controls.
var (
	_ executionuc.ManagedSteerer   = (*Transport)(nil)
	_ executionuc.ManagedSelector  = (*Transport)(nil)
	_ executionuc.ManagedCommander = (*Transport)(nil)
	_ executionuc.ManagedCompactor = (*Transport)(nil)
)

// NewTransport constructs an RPC transport for a launched Pi process.
func NewTransport(
	process *proc.Process,
	readerDone <-chan struct{},
	epoch uint64,
	resumed bool,
	events chan<- executionuc.DriverEvent,
) *Transport {
	return &Transport{
		process:       process,
		readerDone:    readerDone,
		rpc:           sync.Mutex{},
		pending:       atomic.Pointer[rpcCall]{},
		window:        atomic.Int64{},
		totalsMu:      sync.Mutex{},
		baselineKnown: !resumed,
		totals:        execution.SessionUsage{},
		epoch:         epoch,
		events:        events,
		managed:       nil,
	}
}

// PublishLoss routes a process exit or stream fault to an active abort drain or the session event channel.
func (t *Transport) PublishLoss(ctx context.Context, scanErr error) {
	_ = t.routeLoss(ctx, t.classifyLoss(t.process.ExitCause(ctx, scanErr)))
}

// routeLoss delivers reader failure independently of acknowledgments during managed Stop.
func (t *Transport) routeLoss(ctx context.Context, loss executionuc.DriverEvent) error {
	if t.managed != nil {
		var suppress bool
		suppress, loss.Cause = t.managed.startup.recordLoss(loss.Cause)
		if suppress {
			return loss.Cause
		}
	}
	if call := t.pending.Load(); call != nil && call.command.Type == framing.CommandAbort {
		failure := &readerLossError{event: loss}
		if call.wake != nil {
			call.wake.lose(failure)
			return loss.Cause
		}
		// This reader may already own the ordered interrupt drain.
		select {
		case call.reply <- failure:
		default:
		}
		return loss.Cause
	}
	_ = loss.Publish(ctx, t.events)
	return loss.Cause
}

// SubmitPrompt implements Pi's prompt and steering RPC submission.
func SubmitPrompt(ctx context.Context, t *Transport, input executionuc.Input, followUp bool) error {
	ctx, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	defer cancel()
	var steering, source string
	if followUp {
		steering = framing.BehaviorSteer
	}

	if slash, ok := strings.CutPrefix(input.Text, "/"); ok {
		name, _, _ := strings.Cut(slash, " ")
		known, err := t.hasCommand(ctx, name)
		if err != nil {
			return executionuc.RefusalError{Cause: err}
		}
		if known {
			source = extensionCommandPrefix + name
		}
	}
	message, barrier := input.Message(source != "")
	call, err := newRPCCall(framing.CommandPrompt, message, steering, source)
	if err != nil {
		return err
	}
	call.attemptID = input.AttemptID
	intent := executionuc.NewBarrierEvent(barrier, t.epoch).ForAttempt(call.attemptID)
	if barrierErr := intent.Publish(ctx, t.events); barrierErr != nil {
		return barrierErr
	}
	if !t.hasUsageBaseline() || t.window.Load() == 0 {
		t.refreshUsage(ctx)
	}
	return t.request(ctx, call)
}

// hasCommand asks the live registry before altering a possible command or its arguments.
func (t *Transport) hasCommand(ctx context.Context, name string) (bool, error) {
	call, err := newRPCCall(framing.CommandGetCommands, "", "", "")
	if err != nil {
		return false, err
	}
	if err = t.request(ctx, call); err != nil {
		return false, fmt.Errorf("query Pi commands: %w", err)
	}
	var reply struct {
		Data struct {
			Commands []struct {
				Name string `json:"name"`
			} `json:"commands"`
		} `json:"data"`
	}
	if err = json.Unmarshal(call.body, &reply); err != nil {
		return false, fmt.Errorf("decode Pi commands: %w", err)
	}
	if reply.Data.Commands == nil {
		return false, errors.New("backend Pi did not report its commands")
	}
	for _, cmd := range reply.Data.Commands {
		if cmd.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// InterruptTurn implements Pi's RPC abort drain.
func InterruptTurn(ctx context.Context, t *Transport) ([]executionuc.DriverEvent, error) {
	call, err := newRPCCall(framing.CommandAbort, "", "", "")
	if err != nil {
		return nil, err
	}
	err = t.request(ctx, call)
	call.mu.Lock()
	defer call.mu.Unlock()
	drained := slices.Clone(call.drained)
	if loss, received := errors.AsType[*readerLossError](err); received {
		return append(drained, loss.event), err
	}
	if _, reaped := errors.AsType[proc.ProcessExitError](err); reaped {
		drained = append(drained, t.classifyLoss(err))
	} else if err != nil && call.unconfirmedAbort != nil {
		drained = append(drained, *call.unconfirmedAbort)
	}
	return drained, err
}

// turnAttributionError reports acknowledged input whose wire events cannot be attributed.
type turnAttributionError struct {
	kind  executionuc.DriverEventKind // Barrier event kind emitted for the conflict.
	cause error                       // Original attribution failure cause.
}

// Error returns the preserved explanation of the attribution failure.
func (e turnAttributionError) Error() string { return e.cause.Error() }

// Unwrap exposes the original attribution failure.
func (e turnAttributionError) Unwrap() error { return e.cause }

// readerLossError carries a classified stream failure through the pending abort reply channel.
type readerLossError struct {
	event executionuc.DriverEvent // Classified exit or observation-loss event.
}

// Error returns the original stream diagnostic.
func (r *readerLossError) Error() string { return r.event.Cause.Error() }

// Unwrap exposes the original stream cause.
func (r *readerLossError) Unwrap() error { return r.event.Cause }

// newRPCCall allocates an ID that cannot match a late reply from another operation.
func newRPCCall(kind, message, steering, source string) (*rpcCall, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("allocate Pi %s ID: %w", kind, err)
	}
	var text *string
	if kind == framing.CommandPrompt || kind == commandSteer {
		text = &message
	}
	return &rpcCall{
		wake:        nil,
		steer:       nil,
		promptSkill: nativeCommand{},
		attemptID:   0,
		command: framing.Command{
			Type:              kind,
			ID:                id.String(),
			Message:           text,
			Images:            nil,
			Provider:          "",
			ModelID:           "",
			Level:             "",
			StreamingBehavior: steering,
		},
		reply:            make(chan error, 1),
		source:           source,
		mu:               sync.Mutex{},
		drained:          nil,
		unconfirmedAbort: nil,
		body:             nil,
		cleanupEvidence:  mo.None[executionuc.DriverEvent](),
	}, nil
}

// request publishes the correlation before writing and waits for its bounded reply.
func (t *Transport) request(ctx context.Context, call *rpcCall) error {
	t.rpc.Lock()
	defer t.rpc.Unlock()
	if call.steer != nil {
		return t.requestSteer(ctx, call)
	}
	defer t.pending.CompareAndSwap(call, nil)
	if t.managed != nil && call.command.Type == framing.CommandAbort {
		if !t.managed.wakeVerified.Load() || t.managed.extension.WakeCommand == "" {
			return errors.Join(t.exchange(ctx, call), errors.New("managed Pi wake command is not verified"))
		}
		var err error
		call.wake, err = newInterruptWake(t.managed.extension.WakeCommand)
		if err != nil {
			return errors.Join(err, t.exchange(ctx, call))
		}
	}
	return t.exchange(ctx, call)
}

// requestSteer leaves a possibly written correction observable during Stop's separate abort drain.
func (t *Transport) requestSteer(ctx context.Context, call *rpcCall) error {
	defer func() {
		// Only retirement can cancel a granted job. Keep its wire ID until the reader stops.
		if ctx.Err() == nil {
			t.managed.steer.CompareAndSwap(call, nil)
		}
	}()
	// A long-running tool may postpone consumption well beyond the RPC ACK timeout.
	ack, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	defer cancel()
	if err := t.exchange(ack, call); err != nil {
		return err
	}
	select {
	case err := <-call.steer.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-t.readerDone:
		return errors.New("backend Pi closed before steering delivery")
	}
}

// exchange registers a single command and waits for its correlated response.
func (t *Transport) exchange(ctx context.Context, call *rpcCall) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(call.command)
	if err != nil {
		return fmt.Errorf("encode Pi %s: %w", call.command.Type, err)
	}
	data = append(data, '\n')
	if call.wake != nil {
		companion, encodeErr := json.Marshal(call.wake.command)
		if encodeErr != nil {
			return fmt.Errorf("encode private Pi wake command: %w", encodeErr)
		}
		data = append(append(data, companion...), '\n')
	}
	// Encode large images before taking the final durable attempt and action fence.
	if call.steer != nil {
		intent := executionuc.NewBarrierEvent(executionuc.TurnEffect, t.epoch).ForAttempt(call.steer.delivery.attemptID)
		intent.ItemID = call.steer.operation
		if publishErr := intent.Publish(ctx, t.events); publishErr != nil {
			return executionuc.RefusalError{Cause: publishErr}
		}
	}
	until, _ := ctx.Deadline()
	if deadlineErr := t.process.Input.SetWriteDeadline(until); deadlineErr != nil {
		return fmt.Errorf("set Pi %s write deadline: %w", call.command.Type, deadlineErr)
	}
	if call.steer != nil {
		t.managed.steer.Store(call)
	} else {
		t.pending.Store(call)
	}
	if writeErr := t.writeCommand(ctx, call.command.Type, data); writeErr != nil {
		return t.commandWriteFailure(ctx, call, writeErr)
	}
	if call.wake != nil {
		return call.wake.await(ctx, call.reply)
	}
	select {
	case replyErr := <-call.reply:
		return replyErr
	case <-ctx.Done():
		return fmt.Errorf("wait for Pi %s acknowledgment or drain: %w", call.command.Type, ctx.Err())
	}
}

// commandWriteFailure retains reader evidence without replaying a possibly partial write.
func (t *Transport) commandWriteFailure(ctx context.Context, call *rpcCall, err error) error {
	brokenPipe := errors.Is(err, syscall.EPIPE)
	if w := call.wake; w != nil {
		if brokenPipe {
			select {
			case <-w.lost:
			case <-t.readerDone:
			case <-ctx.Done():
			}
		}
		return errors.Join(w.cause(), err)
	}
	if call.command.Type == framing.CommandAbort && brokenPipe {
		return t.abortWriteFailure(ctx, call, err)
	}
	return err
}

// abortWriteFailure retains a pending stdout diagnostic alongside the abort write error.
func (t *Transport) abortWriteFailure(ctx context.Context, call *rpcCall, writeErr error) error {
	// Let the reader publish stdout through EOF before abandoning the command pipe fault.
	select {
	case readErr := <-call.reply:
		return errors.Join(readErr, writeErr)
	case <-t.readerDone:
	case <-ctx.Done():
	}
	select {
	case readErr := <-call.reply:
		return errors.Join(readErr, writeErr)
	default:
		return writeErr
	}
}

// writeCommand unblocks a pending pipe write on cancellation and retains an early process exit.
func (t *Transport) writeCommand(ctx context.Context, kind string, data []byte) error {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = t.process.Input.SetWriteDeadline(time.Now())
		close(done)
	})
	defer func() {
		if !stop() {
			<-done
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := t.process.Input.Write(data); err != nil {
		cause := fmt.Errorf("write Pi %s: %w", kind, err)
		if errors.Is(err, syscall.EPIPE) {
			return errors.Join(cause, t.process.WaitForExit(ctx))
		}
		return errors.Join(cause, ctx.Err())
	}
	return nil
}

// classifyLoss distinguishes a reaped leader from a stream fault on either observation path.
func (t *Transport) classifyLoss(cause error) executionuc.DriverEvent {
	if _, reaped := errors.AsType[proc.ProcessExitError](cause); reaped {
		return executionuc.NewExitEvent(t.epoch, cause)
	}
	return executionuc.NewObservationLostEvent(t.epoch, cause)
}

// decodeAcknowledgment distinguishes known refusal from an invalid correlated response.
func decodeAcknowledgment(line []byte, diagnostic, kind string, steering bool) error {
	var ack framing.Acknowledgment
	if err := json.Unmarshal(line, &ack); err != nil {
		cause := fmt.Errorf("invalid Pi %s acknowledgment: %w", kind, err)
		var detail struct {
			Error string `json:"error"`
		}
		if decodeErr := json.Unmarshal(line, &detail); decodeErr == nil && detail.Error != "" {
			return errors.Join(cause, errors.New(detail.Error))
		}
		return cause
	}
	if ack.Success == nil || (ack.Command != nil && *ack.Command != kind) {
		cause := fmt.Errorf("invalid Pi acknowledgment: expected %s command and a boolean success", kind)
		return joinDiagnostic(cause, ack.Error)
	}
	if !*ack.Success {
		return executionuc.RefusalError{
			Cause: errors.New(cmp.Or(ack.Error, fmt.Sprintf("Pi rejected the %s without an error message", kind))),
		}
	}
	if kind != framing.CommandPrompt {
		return nil
	}
	return promptDisposition(ack, diagnostic, steering)
}

// promptDisposition distinguishes independent runs, queued input and prompts handled outside a turn.
func promptDisposition(ack framing.Acknowledgment, diagnostic string, steering bool) error {
	switch ack.Data.Disposition {
	case framing.DispositionQueued:
		if !steering {
			cause := errors.New("backend Pi queued the prompt without starting a managed turn")
			return executionuc.QueuedInputError{Cause: joinDiagnostic(cause, ack.Error)}
		}
		return errSteeringQueued
	case framing.DispositionStarted:
		if steering {
			cause := errors.New(
				"backend Pi started the follow-up before the prior turn settled; " +
					"outcomes cannot be attributed and the follow-up may have run",
			)
			return turnAttributionError{
				kind:  executionuc.OverlappingStart,
				cause: joinDiagnostic(cause, ack.Error),
			}
		}
	case framing.DispositionHandled:
		cause := errors.New("backend Pi handled the prompt without starting or queuing a turn")
		cause = joinDiagnostic(cause, ack.Error)
		if diagnostic != ack.Error {
			cause = joinDiagnostic(cause, diagnostic)
		}
		return executionuc.HandledInputError{Cause: cause}
	default:
		if steering {
			cause := fmt.Errorf(
				"backend Pi did not identify delivery for a busy prompt: disposition %q",
				ack.Data.Disposition,
			)
			return turnAttributionError{
				kind:  executionuc.TurnConflict,
				cause: joinDiagnostic(cause, ack.Error),
			}
		}
	}
	return nil
}

// joinDiagnostic retains a nonempty protocol diagnostic alongside its context.
func joinDiagnostic(cause error, diagnostic string) error {
	if diagnostic == "" {
		return cause
	}
	return errors.Join(cause, errors.New(diagnostic))
}
