package submission

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// SettlementResult carries the calculated turn outcome from the selected settlement algorithm.
type SettlementResult struct {
	Settlement execution.Settlement // Normalized terminal settlement payload.
	Aborted    bool                 // Whether the turn ended via an explicit abort.
	HasFailure bool                 // Whether an assistant error occurred independent of abort.
}

// SettlementCallbacks decouples RPC stream dispatch from the selected settlement implementation.
type SettlementCallbacks struct {
	// Reset clears turn state on acceptance of a fresh native run.
	Reset func()
	// AdvanceTurn clears delegated turn-local state while retaining background commands.
	AdvanceTurn func()
	// Observe normalizes a wire record and reports how far back its owning turn is.
	Observe func(record framing.Envelope, managed bool) (progress []execution.Progress, priorTurns int64)
	// Settle computes the final turn outcome.
	Settle func(aborted *bool) SettlementResult
}

// Stream owns observation state and orders acknowledgments before progress.
type Stream struct {
	turn          managedTurn         // Item coordinate state for the active managed turn.
	active        bool                // True while an accepted turn is in progress.
	lastAck       string              // Most recently processed command acknowledgment ID.
	diagnosticID  string              // Command ID matching diagnostic.
	diagnostic    string              // Latest extension error text for the pending command.
	abort         *rpcCall            // In-flight abort call receiving drained events.
	abortAcked    bool                // True once Pi acknowledged the abort command.
	steering      steeringDelivery    // Correlation state for a pending steering insertion.
	queueOccupied bool                // Whether the last queue_update reported pending items.
	settlement    SettlementCallbacks // Per-handle settlement observation callbacks.
}

// NewStream constructs an RPC stream dispatcher wired to the selected settlement callbacks.
func NewStream(settlement SettlementCallbacks) *Stream {
	return &Stream{
		turn:          managedTurn{},
		active:        false,
		lastAck:       "",
		diagnosticID:  "",
		diagnostic:    "",
		abort:         nil,
		abortAcked:    false,
		steering:      steeringDelivery{},
		queueOccupied: false,
		settlement:    settlement,
	}
}

// Consume routes command replies and records only output owned by an accepted turn.
func (s *Stream) Consume(
	ctx context.Context,
	t *Transport,
	line []byte,
	record framing.Envelope,
	observeRecord func(context.Context, *Stream, framing.Envelope) error,
) error {
	err := s.consume(ctx, t, line, record, observeRecord)
	if err != nil && t.managed != nil {
		return t.routeLoss(ctx, executionuc.NewObservationLostEvent(t.epoch, err))
	}
	return err
}

// consume routes a record in reader order; its caller retains any terminal reader cause.
func (s *Stream) consume(ctx context.Context, t *Transport, line []byte, record framing.Envelope,
	observeRecord func(context.Context, *Stream, framing.Envelope) error,
) error {
	if t.managed != nil && managedUI(record) {
		if handled, err := s.observeBackground(ctx, t, record); handled {
			return err
		}
		return t.managed.observeUI(ctx, record)
	}
	call := t.pending.Load()
	if call != nil && call.command.Type == framing.CommandAbort {
		s.abort = call
		if call.wake != nil && call.wake.route(record, line) {
			return nil
		}
	}
	var steer *rpcCall
	if t.managed != nil {
		steer = t.managed.steer.Load()
	}
	if steer != nil {
		steer.steer.observe(ctx, t, s, steer, record)
	} else if err := s.trackSteering(ctx, t, call, record); err != nil {
		return err
	}
	if record.Type == framing.EventResponse {
		s.acknowledge(ctx, t, record.ID, line, call, steer)
		return nil
	}
	if call != nil && call.failedCommand(record) {
		s.diagnosticID, s.diagnostic = call.command.ID, record.Error
	}
	return s.observeNotification(ctx, t, record, steer, observeRecord)
}

// observeNotification routes unsolicited events without tying handle metadata to an active prompt.
func (s *Stream) observeNotification(ctx context.Context, t *Transport, record framing.Envelope, steer *rpcCall,
	observeRecord func(context.Context, *Stream, framing.Envelope) error,
) error {
	// Compaction may occur outside a turn. Only a committed rewrite invalidates the last footprint,
	// and any attached summarization usage applies once to cumulative session totals.
	if record.Type == framing.EventCompactionEnd && record.Aborted != nil &&
		!*record.Aborted && record.Result.Kind() == jsontext.KindBeginObject {
		if err := s.emit(
			ctx,
			t,
			executionuc.NewContextUsageEvent(t.epoch, mo.None[execution.ContextUsage]()),
		); err != nil {
			return err
		}
		return s.emitSessionUsageDelta(ctx, t, decodeCompactionUsage(record.Result))
	}
	// Billable session entries (usage, branch_summary, compaction) may commit during or outside a turn.
	if record.Type == framing.EventEntryAppended {
		if err := s.emitSessionUsageDelta(ctx, t, decodeEntryUsage(record.Entry)); err != nil {
			return err
		}
	}
	if !s.active {
		return nil
	}
	err := s.observeActive(ctx, record, observeRecord)
	// Let settlement fail any pending action before releasing the worker to clean the queue.
	if record.Type == framing.EventSettled && steer != nil {
		steer.steer.delivery.phase = queueAmbiguous
		steer.steer.resolve(ctx, t, s)
	}
	return err
}

// failedCommand reports whether a record is an extension error attributable to this command call.
func (c *rpcCall) failedCommand(record framing.Envelope) bool {
	return c.source != "" && record.Type == framing.EventExtensionError &&
		record.Event == framing.ExtensionCommandEvent && record.ExtensionPath == c.source && record.Error != ""
}

// observeActive dispatches active-turn records or settles an ambiguous steering turn without attribution.
func (s *Stream) observeActive(
	ctx context.Context,
	record framing.Envelope,
	observeRecord func(context.Context, *Stream, framing.Envelope) error,
) error {
	if s.steering.phase != queueAmbiguous {
		return observeRecord(ctx, s, record)
	}
	if record.Type == framing.EventSettled {
		// Use the idle boundary for abort without crediting its unassignable outcome.
		s.active = false
		if s.abortAcked {
			s.abort.reply <- nil
		}
	}
	return nil
}

// ObserveRecord delivers progress and exactly one terminal result for the current run.
func (s *Stream) ObserveRecord(ctx context.Context, t *Transport, record framing.Envelope) error {
	if t.managed != nil && record.Type != framing.EventSettled {
		return s.observeManaged(ctx, t, record)
	}
	switch record.Type {
	case framing.EventToolStart, framing.EventMessageEnd, framing.EventToolEnd, framing.EventEntryAppended:
		outputs, priorTurns := s.settlement.Observe(record, false)
		for i := range outputs {
			event := executionuc.NewOutputEvent(t.epoch, outputs[i])
			event.PriorTurns = priorTurns
			if err := s.emit(ctx, t, event); err != nil {
				return err
			}
		}
		if record.Type == framing.EventMessageEnd {
			return s.emitMessageUsage(ctx, t, record.Message)
		}
	case framing.EventSettled:
		return s.settle(ctx, t, record)
	}
	return nil
}

// emitMessageUsage publishes derived context and cumulative session usage from a message_end record.
func (s *Stream) emitMessageUsage(ctx context.Context, t *Transport, raw jsontext.Value) error {
	contextUsage, sessionDelta := decodeMessageUsage(raw, t.window.Load())
	if contextUsage.IsSome() {
		if err := s.emit(ctx, t, executionuc.NewContextUsageEvent(t.epoch, contextUsage)); err != nil {
			return err
		}
	}
	return s.emitSessionUsageDelta(ctx, t, sessionDelta)
}

// emitSessionUsageDelta applies an optional positive delta to transport totals and emits SessionUsageUpdated.
func (s *Stream) emitSessionUsageDelta(
	ctx context.Context, t *Transport, delta mo.Option[execution.SessionUsage],
) error {
	d, ok := delta.Get()
	if !ok {
		return nil
	}
	cumulative, valid := t.applyUsageDelta(d).Get()
	if !valid {
		return nil
	}
	return s.emit(ctx, t, executionuc.NewSessionUsageEvent(t.epoch, cumulative))
}

// queuePhase tracks the only unambiguous single-item queue sequence supported by the adapter.
type queuePhase uint8

const (
	queueAwaitingInsertion queuePhase = iota // queueAwaitingInsertion has not seen the pending command affect the queue.
	queueInserted                            // queueInserted has seen one steering item added to an empty queue.
	queueRemoved                             // queueRemoved awaits the user message after removal.
	queueDelivered                           // queueDelivered has seen matching native user input after removal.
	queueOmitted                             // queueOmitted has seen partial delivery with Pi's omission notices.
	queueAmbiguous                           // queueAmbiguous means native records are insufficient to identify delivery.
)

// steeringDelivery tracks the native-expanded text from the queue, not the original RPC prompt.
type steeringDelivery struct {
	attemptID    int64      // Attempt ID of the queued steering input.
	id           string     // RPC command ID associated with the steer.
	text         string     // Native-expanded text observed when inserted into the queue.
	phase        queuePhase // Current correlation phase for queue insertion and delivery.
	acknowledged bool       // True once Pi acknowledged the steering command.
}

// userMessage carries the role and content blocks used to correlate steering and prompt omission echoes.
type userMessage struct {
	Role    string      `json:"role"`    // Sender role expected to be "user".
	Content []userBlock `json:"content"` // Message content blocks checked for expanded text.
}

// userBlock decodes one content element of a steering user message.
type userBlock struct {
	Type string `json:"type"` // Content block kind ("text").
	Text string `json:"text"` // Block text compared against the queued steering entry.
}

// acknowledge routes a matching response to its native command or outstanding correction.
func (s *Stream) acknowledge(ctx context.Context, t *Transport, id string, line []byte, call, steer *rpcCall) {
	if steer != nil && id == steer.command.ID {
		s.acknowledgeManagedSteer(ctx, t, steer, line)
		return
	}
	if call == nil || id != call.command.ID || id == s.lastAck {
		return
	}
	s.lastAck = id
	var diagnostic string
	if s.diagnosticID == id {
		diagnostic = s.diagnostic
	}
	steering := s.active && call.command.StreamingBehavior == framing.BehaviorSteer
	err := decodeAcknowledgment(line, diagnostic, call.command.Type, steering)
	switch call.command.Type {
	case framing.CommandAbort:
		s.acknowledgeAbort(call, err)
	case framing.CommandPrompt:
		switch {
		case t.managed != nil:
			call.reply <- s.managedReply(ctx, t, call, line, diagnostic, err)
		case errors.Is(err, errSteeringQueued):
			call.reply <- s.acknowledgeQueue(ctx, t, call)
		default:
			s.steering = steeringDelivery{}
			call.reply <- s.applyPromptReply(ctx, t, call.attemptID, err)
		}
	case clearQueue:
		call.reply <- s.acknowledgeQueueClear(ctx, t, call, err)
	default:
		call.body = append(jsontext.Value(nil), line...)
		call.reply <- err
	}
}

// acknowledgeQueueClear resolves ambiguous delivery only while the same reply remains eligible.
func (s *Stream) acknowledgeQueueClear(ctx context.Context, t *Transport, call *rpcCall, err error) error {
	if event, ok := call.cleanupEvidence.Get(); ok && err == nil && s.active && s.turn.attempt == event.AttemptID {
		return s.emit(ctx, t, event)
	}
	return err
}

// acknowledgeAbort releases the native abort only after rejection or the end of the active turn.
func (s *Stream) acknowledgeAbort(call *rpcCall, err error) {
	if call.wake != nil {
		call.wake.record(err)
	}
	s.abortAcked = err == nil
	if s.abortAcked {
		call.mu.Lock()
		call.unconfirmedAbort = nil
		call.mu.Unlock()
	}
	if err != nil || !s.active {
		call.reply <- err
	}
}

// acknowledgeManagedSteer records definitive refusal in reader order before releasing the worker.
func (s *Stream) acknowledgeManagedSteer(ctx context.Context, t *Transport, call *rpcCall, line []byte) {
	m := call.steer
	if m.ackSeen {
		return
	}
	m.ackSeen = true
	err := decodeAcknowledgment(line, "", commandSteer, false)
	ackErr := m.ack(ctx, t, s, call, line, err)
	if refusal, refused := errors.AsType[executionuc.RefusalError](ackErr); refused {
		event := executionuc.NewBarrierEvent(executionuc.SteeringRefused, t.epoch).ForAttempt(m.delivery.attemptID)
		event.ItemID, event.Cause = m.operation, refusal.Cause
		if publishErr := s.emit(ctx, t, event); publishErr != nil {
			ackErr = errors.Join(ackErr, publishErr)
		}
	}
	call.reply <- ackErr
}

// applyPromptReply orders a prompt response against the prior run before releasing the sender.
func (s *Stream) applyPromptReply(ctx context.Context, t *Transport, attemptID int64, err error) error {
	if err == nil {
		if commitErr := executionuc.NewBarrierEvent(executionuc.TurnAccepted, t.epoch).ForAttempt(attemptID).
			Publish(ctx, t.events); commitErr != nil {
			return commitErr
		}
		s.settlement.Reset()
		s.active = true
		return nil
	}
	if _, refused := errors.AsType[executionuc.RefusalError](err); !refused {
		// After ambiguous or non-turn input, subsequent untagged records cannot settle the prior run.
		s.active = false
	}
	kind := executionuc.SubmissionRejected
	if conflict, ok := errors.AsType[turnAttributionError](err); ok {
		kind = conflict.kind
	}
	event := executionuc.NewBarrierEvent(kind, t.epoch).ForAttempt(attemptID)
	event.Cause = err
	if commitErr := event.Publish(ctx, t.events); commitErr != nil {
		return commitErr
	}
	return err
}

// settle distinguishes a natural terminal result from an explicit abort's drain boundary.
func (s *Stream) settle(ctx context.Context, t *Transport, record framing.Envelope) error {
	s.active = false
	s.steering = steeringDelivery{}
	// Pi may resume from agent_end for coordinator work or queued guidance. Only agent_settled closes the target.
	if t.managed != nil {
		closed := executionuc.NewBarrierEvent(executionuc.TargetClosed, t.epoch).ForAttempt(s.turn.attempt)
		if err := s.emit(ctx, t, closed); err != nil {
			return err
		}
	}
	if err := s.emitSettlement(ctx, t, record.Aborted); err != nil {
		return err
	}
	if s.abortAcked {
		s.abort.reply <- nil
	}
	return nil
}

// emitSettlement retains independent failures and defers cancellation until abort is confirmed.
func (s *Stream) emitSettlement(ctx context.Context, t *Transport, flag *bool) error {
	outcome := s.settlement.Settle(flag)
	ev := executionuc.NewSettlementEvent(t.epoch, outcome.Settlement)
	if t.managed != nil {
		ev.AttemptID, ev.ItemID = s.turn.attempt, s.turn.answer
	}
	interrupted := outcome.Aborted || (flag == nil && s.abortAcked)
	if s.abort == nil || outcome.HasFailure || !interrupted {
		return s.emit(ctx, t, ev)
	}
	if !s.abortAcked {
		s.abort.mu.Lock()
		s.abort.unconfirmedAbort = &ev
		s.abort.mu.Unlock()
	}
	return nil
}

// emit transfers final observations to the interrupt worker once abort begins.
func (s *Stream) emit(ctx context.Context, t *Transport, ev executionuc.DriverEvent) error {
	if s.abort == nil {
		return ev.Publish(ctx, t.events)
	}
	s.abort.mu.Lock()
	s.abort.drained = append(s.abort.drained, ev)
	s.abort.mu.Unlock()
	return nil
}

// trackSteering follows the native queue across the ACK and the user-message delivery boundary.
func (s *Stream) trackSteering(ctx context.Context, t *Transport, call *rpcCall, record framing.Envelope) error {
	if s.steering.id == "" && s.active && call != nil && call.command.StreamingBehavior == framing.BehaviorSteer &&
		call.command.ID != s.lastAck {
		s.steering.id = call.command.ID
		s.steering.attemptID = call.attemptID
		if s.queueOccupied {
			s.steering.phase = queueAmbiguous
		}
	}
	if record.Type == framing.EventQueueUpdate {
		s.queueOccupied = len(record.Steering)+len(record.FollowUp) != 0
		s.steering.updateQueue(record)
	}
	s.steering.observeBoundary(record)
	if s.steering.acknowledged {
		return s.applySteeringBoundary(ctx, t)
	}
	return nil
}

// acknowledgeQueue accepts insertion without attributing assistant progress to the candidate.
func (s *Stream) acknowledgeQueue(ctx context.Context, t *Transport, call *rpcCall) error {
	if s.steering.id != call.command.ID || s.steering.phase == queueAwaitingInsertion ||
		s.steering.phase == queueAmbiguous {
		return s.applyPromptReply(ctx, t, call.attemptID, turnAttributionError{
			kind:  executionuc.TurnConflict,
			cause: errSteeringAmbiguous,
		})
	}
	queued := executionuc.NewBarrierEvent(executionuc.SteeringQueued, t.epoch).ForAttempt(call.attemptID)
	if err := queued.Publish(ctx, t.events); err != nil {
		return err
	}
	s.steering.acknowledged = true
	return s.applySteeringBoundary(ctx, t)
}

// applySteeringBoundary transfers ownership or stops attributing untagged output when correlation is lost.
func (s *Stream) applySteeringBoundary(ctx context.Context, t *Transport) error {
	attemptID := s.steering.attemptID
	switch s.steering.phase {
	case queueDelivered:
		s.steering = steeringDelivery{}
		s.settlement.AdvanceTurn()
		return s.emit(ctx, t, executionuc.NewBarrierEvent(executionuc.SteeringDelivered, t.epoch).ForAttempt(attemptID))
	case queueAmbiguous:
		s.steering = steeringDelivery{}
		s.active = false
		ev := executionuc.NewBarrierEvent(executionuc.TurnConflict, t.epoch).ForAttempt(attemptID)
		ev.Cause = errSteeringAmbiguous
		return s.emit(ctx, t, ev)
	case queueAwaitingInsertion, queueInserted, queueRemoved, queueOmitted:
		return nil
	}
	return nil
}

// updateQueue accepts a single insertion and removal; it cannot assign a command ID to other queue mutations.
func (d *steeringDelivery) updateQueue(record framing.Envelope) {
	if d.id == "" || d.phase == queueAmbiguous {
		return
	}
	if d.phase == queueAwaitingInsertion && len(record.Steering) == 1 && len(record.FollowUp) == 0 {
		d.phase, d.text = queueInserted, record.Steering[0]
		return
	}
	if d.phase == queueInserted && record.Steering != nil && record.FollowUp != nil &&
		len(record.Steering)+len(record.FollowUp) == 0 {
		d.phase = queueRemoved
		return
	}
	d.phase = queueAmbiguous
}

// observeBoundary checks the first user delivery after removal without mistaking arbitrary user output for delivery.
func (d *steeringDelivery) observeBoundary(record framing.Envelope) {
	if d.phase == queueRemoved && record.Type == framing.EventMessageStart {
		d.observeDelivery(record)
	}
	if record.Type == framing.EventMessageEnd && d.phase == queueRemoved {
		d.phase = queueAmbiguous
	}
	if (record.Type == framing.EventMessageEnd || record.Type == framing.EventSettled) &&
		d.phase == queueDelivered && !d.acknowledged {
		m, ok := decodeUserMessage(record.Message)
		if !ok || m.Role != roleUser {
			// Subsequent assistant output before the correlated ACK cannot be assigned safely.
			d.phase = queueAmbiguous
		}
	}
}

// observeDelivery correlates Pi's next user input with a removal, even when Pi transformed the original prompt.
func (d *steeringDelivery) observeDelivery(record framing.Envelope) {
	m, ok := decodeUserMessage(record.Message)
	if ok && m.Role == roleUser && len(m.Content) != 0 && m.Content[0].Type == blockText &&
		m.Content[0].Text == d.text {
		d.phase = queueDelivered
		return
	}
	d.phase = queueAmbiguous
}

// decodeUserMessage parses the message payload for steering and prompt omission echo checks.
func decodeUserMessage(raw jsontext.Value) (userMessage, bool) {
	var m userMessage
	err := json.Unmarshal(raw, &m)
	return m, err == nil
}
