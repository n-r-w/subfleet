package pi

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
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	rpcPrompt              = "prompt"          // rpcPrompt submits a turn or steers a streaming one.
	rpcState               = "get_state"       // rpcState queries the loaded conversation without sending input.
	rpcAbort               = "abort"           // rpcAbort interrupts the current Pi run.
	rpcSteer               = "steer"           // rpcSteer lets Pi queue a follow-up at its steering boundary.
	rpcResponse            = "response"        // rpcResponse acknowledges a command by ID.
	rpcQueueUpdate         = "queue_update"    // rpcQueueUpdate tracks the native steering and follow-up queues.
	rpcMessageStart        = "message_start"   // rpcMessageStart identifies the delivery boundary.
	rpcMessageEnd          = "message_end"     // rpcMessageEnd exposes a complete assistant or tool message.
	rpcExtensionError      = "extension_error" // rpcExtensionError reports an extension failure.
	extensionCommandEvent  = "command"         // extensionCommandEvent identifies a command handler failure.
	extensionCommandPrefix = "command:"        // extensionCommandPrefix scopes the native error to its command.
	rpcSettled             = "agent_settled"   // rpcSettled denotes the terminal outcome.
	dispositionStarted     = "started"         // dispositionStarted denotes a newly started native run.
	dispositionQueued      = "queued"          // dispositionQueued means Pi queued input on an existing run.
	dispositionHandled     = "handled"         // dispositionHandled means Pi did not start or queue work.
	ackTimeout             = 30 * time.Second  // ackTimeout bounds writes and acknowledgment waits.
	maxRPCFrame            = 16 * 1024 * 1024  // maxRPCFrame bounds memory for one incoming JSONL record.
)

// rpcCommand is one correlated JSONL request sent to Pi.
type rpcCommand struct {
	Type              string `json:"type"`
	ID                string `json:"id"`
	Message           string `json:"message,omitempty"`
	StreamingBehavior string `json:"streamingBehavior,omitempty"`
}

// envelope selects a single protocol record without decoding unrelated payloads.
type envelope struct {
	Type          string         `json:"type"`
	ID            string         `json:"id"`
	Message       jsontext.Value `json:"message"`
	Aborted       *bool          `json:"aborted"`
	ExtensionPath string         `json:"extensionPath"`
	Event         string         `json:"event"`
	Error         string         `json:"error"`
	Steering      []string       `json:"steering"`
	FollowUp      []string       `json:"followUp"`
}

// errSteeringQueued separates acknowledgement of insertion from the start of a run.
var errSteeringQueued = errors.New("backend Pi acknowledged queue insertion")

// turnAttributionError reports acknowledged input whose wire events cannot be attributed.
type turnAttributionError struct{ cause error }

// Error returns the preserved explanation of the attribution failure.
func (e turnAttributionError) Error() string { return e.cause.Error() }

// Unwrap exposes the original attribution failure.
func (e turnAttributionError) Unwrap() error { return e.cause }

// acknowledgment keeps missing success distinct from an explicit refusal.
type acknowledgment struct {
	Command *string      `json:"command"`
	Success *bool        `json:"success"`
	Error   string       `json:"error"`
	Data    responseData `json:"data"`
}

// responseData holds Pi's reported delivery disposition.
type responseData struct {
	Disposition string `json:"disposition"`
}

// rpcCall shares one outstanding command with the ordered reader.
type rpcCall struct {
	command          rpcCommand
	reply            chan error
	source           string
	mu               sync.Mutex
	drained          []session.DriverEvent
	unconfirmedAbort *session.DriverEvent
	body             jsontext.Value
}

// Submit sends one prompt after the actor commits the input attempt.
func (h *handle) Submit(ctx context.Context, prompt string, followUp bool) error {
	ctx, cancel := context.WithTimeout(ctx, ackTimeout)
	defer cancel()
	var steering, source string
	if followUp {
		steering = rpcSteer
	}
	if slash, ok := strings.CutPrefix(prompt, "/"); ok {
		name, _, _ := strings.Cut(slash, " ")
		source = extensionCommandPrefix + name
	}
	call, err := newRPCCall(rpcPrompt, prompt, steering, source)
	if err != nil {
		return err
	}
	if barrierErr := session.NewBarrierEvent(session.InputSent, h.epoch).Publish(ctx, h.events); barrierErr != nil {
		return barrierErr
	}
	return h.request(ctx, call)
}

// readerLossError carries a classified stream failure through the pending abort reply channel.
type readerLossError struct{ event session.DriverEvent }

// Error returns the original stream diagnostic.
func (r *readerLossError) Error() string { return r.event.Cause.Error() }

// Unwrap exposes the original stream cause.
func (r *readerLossError) Unwrap() error { return r.event.Cause }

// Interrupt drains the abort acknowledgment and the active run's final events in stream order.
func (h *handle) Interrupt(ctx context.Context) ([]session.DriverEvent, error) {
	call, err := newRPCCall(rpcAbort, "", "", "")
	if err != nil {
		return nil, err
	}
	err = h.request(ctx, call)
	call.mu.Lock()
	defer call.mu.Unlock()
	drained := slices.Clone(call.drained)
	if loss, received := errors.AsType[*readerLossError](err); received {
		return append(drained, loss.event), err
	}
	if _, reaped := errors.AsType[common.ProcessExitError](err); reaped {
		drained = append(drained, h.classifyLoss(err))
	} else if err != nil && call.unconfirmedAbort != nil {
		drained = append(drained, *call.unconfirmedAbort)
	}
	return drained, err
}

// newRPCCall allocates an ID that cannot match a late reply from another operation.
func newRPCCall(kind, message, steering, source string) (*rpcCall, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("allocate Pi %s ID: %w", kind, err)
	}
	return &rpcCall{
		command: rpcCommand{
			Type:              kind,
			ID:                id.String(),
			Message:           message,
			StreamingBehavior: steering,
		},
		reply:            make(chan error, 1),
		source:           source,
		mu:               sync.Mutex{},
		drained:          nil,
		unconfirmedAbort: nil,
		body:             nil,
	}, nil
}

// request publishes the correlation before writing and waits for its bounded reply.
func (h *handle) request(ctx context.Context, call *rpcCall) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(call.command)
	if err != nil {
		return fmt.Errorf("encode Pi %s: %w", call.command.Type, err)
	}
	until, _ := ctx.Deadline()
	if deadlineErr := h.process.Input.SetWriteDeadline(until); deadlineErr != nil {
		return fmt.Errorf("set Pi %s write deadline: %w", call.command.Type, deadlineErr)
	}
	h.pending.Store(call)
	defer h.pending.Store(nil)
	if writeErr := h.writeCommand(ctx, call.command.Type, append(data, '\n')); writeErr != nil {
		if call.command.Type == rpcAbort && errors.Is(writeErr, syscall.EPIPE) {
			return h.abortWriteFailure(ctx, call, writeErr)
		}
		return writeErr
	}
	select {
	case replyErr := <-call.reply:
		return replyErr
	case <-ctx.Done():
		return fmt.Errorf("wait for Pi %s acknowledgment or drain: %w", call.command.Type, ctx.Err())
	}
}

// abortWriteFailure retains a pending stdout diagnostic alongside the abort write error.
func (h *handle) abortWriteFailure(ctx context.Context, call *rpcCall, writeErr error) error {
	// Let the reader publish stdout through EOF before abandoning the command pipe fault.
	select {
	case readErr := <-call.reply:
		return errors.Join(readErr, writeErr)
	case <-h.readerDone:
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
func (h *handle) writeCommand(ctx context.Context, kind string, data []byte) error {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = h.process.Input.SetWriteDeadline(time.Now())
		close(done)
	})
	defer func() {
		if !stop() {
			<-done
		}
	}()
	if _, err := h.process.Input.Write(data); err != nil {
		cause := fmt.Errorf("write Pi %s: %w", kind, err)
		if errors.Is(err, syscall.EPIPE) {
			return errors.Join(cause, h.process.WaitForExit(ctx))
		}
		return errors.Join(cause, ctx.Err())
	}
	return nil
}

// decodeAcknowledgment distinguishes known refusal from an invalid correlated response.
func decodeAcknowledgment(line []byte, diagnostic, kind string, steering bool) error {
	var ack acknowledgment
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
		return session.RefusalError{
			Cause: errors.New(cmp.Or(ack.Error, fmt.Sprintf("Pi rejected the %s without an error message", kind))),
		}
	}
	if kind != rpcPrompt {
		return nil
	}
	return ack.promptDisposition(diagnostic, steering)
}

// promptDisposition distinguishes independent runs, queued input and prompts handled outside a turn.
func (ack acknowledgment) promptDisposition(diagnostic string, steering bool) error {
	switch ack.Data.Disposition {
	case dispositionQueued:
		if !steering {
			cause := errors.New("backend Pi queued the prompt without starting a managed turn")
			return session.QueuedInputError{Cause: joinDiagnostic(cause, ack.Error)}
		}
		return errSteeringQueued
	case dispositionStarted:
		if steering {
			cause := errors.New(
				"backend Pi started the follow-up before the prior turn settled; " +
					"outcomes cannot be attributed and the follow-up may have run",
			)
			return turnAttributionError{cause: joinDiagnostic(cause, ack.Error)}
		}
	case dispositionHandled:
		cause := errors.New("backend Pi handled the prompt without starting or queuing a turn")
		cause = joinDiagnostic(cause, ack.Error)
		if diagnostic != ack.Error {
			cause = joinDiagnostic(cause, diagnostic)
		}
		return session.HandledInputError{Cause: cause}
	default:
		if steering {
			cause := fmt.Errorf(
				"backend Pi did not identify delivery for a busy prompt: disposition %q",
				ack.Data.Disposition,
			)
			return turnAttributionError{cause: joinDiagnostic(cause, ack.Error)}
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
