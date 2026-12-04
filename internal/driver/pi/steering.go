package pi

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const roleUser = "user" // roleUser identifies the input delivery event in Pi's stream.

// errSteeringAmbiguous explains why untagged output cannot safely move to the candidate.
var errSteeringAmbiguous = errors.New("backend Pi steering delivery could not be correlated with the queued input")

// queuePhase tracks the only unambiguous single-item queue sequence supported by the adapter.
type queuePhase uint8

const (
	queueAwaitingInsertion queuePhase = iota // queueAwaitingInsertion has not seen the pending command affect the queue.
	queueInserted                            // queueInserted has seen one steering item added to an empty queue.
	queueRemoved                             // queueRemoved awaits the user message after removal.
	queueDelivered                           // queueDelivered has seen matching native user input after removal.
	queueAmbiguous                           // queueAmbiguous means native records are insufficient to identify delivery.
)

// steeringDelivery tracks the native-expanded text from the queue, not the original RPC prompt.
type steeringDelivery struct {
	id           string
	text         string
	phase        queuePhase
	acknowledged bool
}

// trackSteering follows the native queue across the ACK and the user-message delivery boundary.
func (s *rpcStream) trackSteering(ctx context.Context, h *handle, call *rpcCall, record envelope) error {
	if s.steering.id == "" && s.active && call != nil && call.command.StreamingBehavior == rpcSteer &&
		call.command.ID != s.lastAck {
		s.steering.id = call.command.ID
		if s.queueOccupied {
			s.steering.phase = queueAmbiguous
		}
	}
	if record.Type == rpcQueueUpdate {
		s.queueOccupied = len(record.Steering)+len(record.FollowUp) != 0
		s.steering.updateQueue(record)
	}
	s.steering.observeBoundary(record)
	if s.steering.acknowledged {
		return s.applySteeringBoundary(ctx, h)
	}
	return nil
}

// updateQueue accepts a single insertion and removal; it cannot assign a command ID to other queue mutations.
func (d *steeringDelivery) updateQueue(record envelope) {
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
func (d *steeringDelivery) observeBoundary(record envelope) {
	if d.phase == queueRemoved && record.Type == rpcMessageStart {
		d.observeDelivery(record)
	}
	if record.Type == rpcMessageEnd && d.phase == queueRemoved {
		d.phase = queueAmbiguous
	}
	if (record.Type == rpcMessageEnd || record.Type == rpcSettled) && d.phase == queueDelivered && !d.acknowledged {
		m, ok := decodeMessage(record.Message)
		if !ok || m.Role != roleUser {
			// Subsequent assistant output before the correlated ACK cannot be assigned safely.
			d.phase = queueAmbiguous
		}
	}
}

// observeDelivery correlates Pi's next user input with a removal, even when Pi transformed the original prompt.
func (d *steeringDelivery) observeDelivery(record envelope) {
	m, ok := decodeMessage(record.Message)
	if ok && m.Role == roleUser && len(m.Content) != 0 && m.Content[0].Type == blockText &&
		m.Content[0].Text == d.text {
		d.phase = queueDelivered
		return
	}
	d.phase = queueAmbiguous
}

// acknowledgeQueue accepts insertion without attributing assistant progress to the candidate.
func (s *rpcStream) acknowledgeQueue(ctx context.Context, h *handle, id string) error {
	if s.steering.id != id || s.steering.phase == queueAwaitingInsertion || s.steering.phase == queueAmbiguous {
		return s.applyPromptReply(ctx, h, turnAttributionError{cause: errSteeringAmbiguous})
	}
	if err := session.NewBarrierEvent(session.SteeringQueued, h.epoch).Publish(ctx, h.events); err != nil {
		return err
	}
	s.steering.acknowledged = true
	return s.applySteeringBoundary(ctx, h)
}

// applySteeringBoundary transfers ownership or stops attributing untagged output when correlation is lost.
func (s *rpcStream) applySteeringBoundary(ctx context.Context, h *handle) error {
	switch s.steering.phase {
	case queueDelivered:
		s.steering = steeringDelivery{}
		s.turn = observation{}
		return s.emit(ctx, h, session.NewBarrierEvent(session.SteeringDelivered, h.epoch))
	case queueAmbiguous:
		s.steering = steeringDelivery{}
		s.active = false
		ev := session.NewBarrierEvent(session.TurnConflict, h.epoch)
		ev.Cause = errSteeringAmbiguous
		return s.emit(ctx, h, ev)
	case queueAwaitingInsertion, queueInserted, queueRemoved:
		return nil
	}
	return nil
}
