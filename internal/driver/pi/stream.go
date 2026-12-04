package pi

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// rpcStream owns observation state and orders acknowledgments before progress.
type rpcStream struct {
	active        bool
	turn          observation
	lastAck       string
	diagnosticID  string
	diagnostic    string
	abort         *rpcCall
	abortAcked    bool
	steering      steeringDelivery
	queueOccupied bool
}

// readProtocol keeps reading an idle handle for later commands or process exit.
func (h *handle) readProtocol(ctx context.Context) {
	defer close(h.readerDone)
	scanner := bufio.NewScanner(h.stdout)
	scanner.Buffer(nil, maxRPCFrame)
	var stream rpcStream
	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := scanner.Bytes()
		var record envelope
		if err := json.Unmarshal(line, &record); err != nil {
			continue
		}
		if stream.consume(ctx, h, line, record) != nil {
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	loss := h.classifyLoss(h.exitCause(ctx, scanner.Err()))
	if call := h.pending.Load(); call != nil && call.command.Type == rpcAbort {
		// This reader may already own the ordered interrupt drain.
		select {
		case call.reply <- &readerLossError{event: loss}:
		default:
		}
		return
	}
	_ = loss.Publish(ctx, h.events)
}

// consume routes command replies and records only output owned by an accepted turn.
func (s *rpcStream) consume(ctx context.Context, h *handle, line []byte, record envelope) error {
	call := h.pending.Load()
	if call != nil && call.command.Type == rpcAbort {
		s.abort = call
	}
	if err := s.trackSteering(ctx, h, call, record); err != nil {
		return err
	}
	if record.Type == rpcResponse {
		s.acknowledge(ctx, h, record.ID, line, call)
		return nil
	}
	if call != nil && call.source != "" && record.Type == rpcExtensionError &&
		record.Event == extensionCommandEvent && record.ExtensionPath == call.source && record.Error != "" {
		s.diagnosticID, s.diagnostic = call.command.ID, record.Error
	}
	if !s.active {
		return nil
	}
	if s.steering.phase != queueAmbiguous {
		return s.observeRecord(ctx, h, record)
	}
	if record.Type == rpcSettled {
		// Use the idle boundary for abort without crediting its unassignable outcome.
		s.active = false
		if s.abortAcked {
			s.abort.reply <- nil
		}
	}
	return nil
}

// acknowledge handles only the first matching response to the active command.
func (s *rpcStream) acknowledge(ctx context.Context, h *handle, id string, line []byte, call *rpcCall) {
	if call == nil || id != call.command.ID || id == s.lastAck {
		return
	}
	s.lastAck = id
	var diagnostic string
	if s.diagnosticID == id {
		diagnostic = s.diagnostic
	}
	steering := s.active && call.command.StreamingBehavior == rpcSteer
	err := decodeAcknowledgment(line, diagnostic, call.command.Type, steering)
	switch call.command.Type {
	case rpcAbort:
		s.abortAcked = err == nil
		if err != nil || !s.active {
			call.reply <- err
		}
	case rpcState:
		call.body = append(jsontext.Value(nil), line...)
		call.reply <- err
	case rpcPrompt:
		if errors.Is(err, errSteeringQueued) {
			call.reply <- s.acknowledgeQueue(ctx, h, id)
		} else {
			s.steering = steeringDelivery{}
			call.reply <- s.applyPromptReply(ctx, h, err)
		}
	}
}

// applyPromptReply orders a prompt response against the prior run before releasing the sender.
func (s *rpcStream) applyPromptReply(ctx context.Context, h *handle, err error) error {
	if err == nil {
		if commitErr := session.NewBarrierEvent(session.TurnAccepted, h.epoch).
			Publish(ctx, h.events); commitErr != nil {
			return commitErr
		}
		s.turn, s.active = observation{}, true
		return nil
	}
	if _, refused := errors.AsType[session.RefusalError](err); !refused {
		// After ambiguous or non-turn input, subsequent untagged records cannot settle the prior run.
		s.active = false
	}
	kind := session.SubmissionRejected
	if _, overlap := errors.AsType[turnAttributionError](err); overlap {
		kind = session.TurnConflict
	}
	event := session.NewBarrierEvent(kind, h.epoch)
	event.Cause = err
	if commitErr := event.Publish(ctx, h.events); commitErr != nil {
		return commitErr
	}
	return err
}

// observeRecord delivers progress and exactly one terminal result for the current run.
func (s *rpcStream) observeRecord(ctx context.Context, h *handle, record envelope) error {
	switch record.Type {
	case rpcMessageEnd:
		m, ok := decodeMessage(record.Message)
		if !ok {
			return nil
		}
		for _, progress := range s.turn.observe(m) {
			if err := s.emit(ctx, h, session.NewOutputEvent(h.epoch, progress)); err != nil {
				return err
			}
		}
	case rpcSettled:
		return s.settle(ctx, h, record)
	}
	return nil
}

// settle distinguishes a natural terminal result from an explicit abort's drain boundary.
func (s *rpcStream) settle(ctx context.Context, h *handle, record envelope) error {
	s.active = false
	s.steering = steeringDelivery{}
	if err := s.emitSettlement(ctx, h, record.Aborted); err != nil {
		return err
	}
	if s.abortAcked {
		s.abort.reply <- nil
	}
	return nil
}

// emitSettlement retains independent failures and defers cancellation until abort is confirmed.
func (s *rpcStream) emitSettlement(ctx context.Context, h *handle, flag *bool) error {
	aborted := flag != nil && *flag
	failure := s.turn.failure
	if failure == nil {
		failure = s.turn.cancellation
		if failure == nil && aborted {
			failure = errors.New("backend Pi reported an aborted turn")
		}
	}
	ev := session.NewSettlementEvent(h.epoch, session.Settlement{Response: s.turn.text, Failure: failure})
	interrupted := aborted || (flag == nil && s.abortAcked)
	if s.abort == nil || s.turn.failure != nil || !interrupted {
		return s.emit(ctx, h, ev)
	}
	if !s.abortAcked {
		s.abort.mu.Lock()
		s.abort.unconfirmedAbort = &ev
		s.abort.mu.Unlock()
	}
	return nil
}

// emit transfers final observations to the interrupt worker once abort begins.
func (s *rpcStream) emit(ctx context.Context, h *handle, ev session.DriverEvent) error {
	if s.abort == nil {
		return ev.Publish(ctx, h.events)
	}
	s.abort.mu.Lock()
	s.abort.drained = append(s.abort.drained, ev)
	s.abort.mu.Unlock()
	return nil
}

// decodeMessage accepts complete Pi messages, not unrelated or malformed records.
func decodeMessage(raw jsontext.Value) (message, bool) {
	var m message
	err := json.Unmarshal(raw, &m)
	return m, err == nil
}

// classifyLoss distinguishes a reaped leader from a stream fault on either observation path.
func (h *handle) classifyLoss(cause error) session.DriverEvent {
	if _, reaped := errors.AsType[processExitError](cause); reaped {
		return session.NewExitEvent(h.epoch, cause)
	}
	return session.NewObservationLostEvent(h.epoch, cause)
}

// exitCause reports an invalid pipe or a reaped process, including its diagnostics.
func (h *handle) exitCause(ctx context.Context, readErr error) error {
	if readErr != nil {
		cause := fmt.Errorf("read Pi RPC output: %w", readErr)
		select {
		case <-h.exited:
			return errors.Join(h.waitForExit(ctx), cause)
		default:
			return cause
		}
	}
	return h.waitForExit(ctx)
}

// waitForExit allows the process to report its original exit before treating a closed pipe as a fault.
func (h *handle) waitForExit(ctx context.Context) error {
	timer := time.NewTimer(exitDrain)
	defer timer.Stop()
	select {
	case <-h.exited:
		// The actual exit is known; collect the diagnostics reader's bounded drain.
	case <-timer.C:
		return errors.New("RPC pipe closed without a Pi exit status")
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-h.processDone:
		return processExitError{cause: h.exitErr}
	case <-ctx.Done():
		return ctx.Err()
	}
}
