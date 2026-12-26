package submission

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// commandSteer queues guidance without starting a turn even if the active run just ended.
const commandSteer = "steer"

// maxSteerDimension is Pi's default resize boundary on either axis. Resizing
// changes both the image bytes and the text needed to prove delivery.
const maxSteerDimension = 2000

// Steer keeps command ownership through native consumption or cleanup, not just insertion.
func (t *Transport) Steer(ctx context.Context, action chat.Action, images []chat.ImageInput) error {
	if t.managed.privateWake(action.Text) {
		return uc.RefusalError{Cause: errPrivateWakeCommand}
	}
	preflight, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	defer cancel()
	call, err := t.prepareSteer(preflight, action, images)
	if err != nil {
		return uc.RefusalError{Cause: err}
	}
	err = t.request(ctx, call)
	if err == nil || ctx.Err() != nil {
		return err
	}
	if _, refused := errors.AsType[uc.RefusalError](err); refused {
		return err
	}

	// A steer can finish inserting after agent_settled. Clear only after its response;
	// without an ACK even a successful clear could race a still-running input handler.
	if errors.Is(err, errSteeringAmbiguous) {
		cleanup, stop := context.WithTimeout(ctx, framing.AckTimeout)
		defer stop()
		if clearErr := t.ClearQueue(cleanup); clearErr != nil {
			err = errors.Join(err, clearErr)
		} else {
			return err
		}
	}
	// Retire the handle rather than letting an unbounded late write target another prompt.
	_ = uc.NewObservationLostEvent(t.epoch, err).Publish(ctx, t.events)
	return err
}

// steeringSkill refreshes command sources without requiring an idle model.
func (t *Transport) steeringSkill(ctx context.Context, action chat.Action) (nativeCommand, error) {
	if !strings.HasPrefix(action.Text, "/") {
		return nativeCommand{}, nil
	}
	var registry nativeRegistry
	if err := t.discoverCommands(ctx, &registry); err != nil {
		return nativeCommand{}, err
	}
	skill, err := registry.checkPrompt(action.Text, false)
	if err != nil {
		return nativeCommand{}, err
	}
	if skill.skill() != action.Binding.IsSome() ||
		skill.skill() && !slices.Contains(t.managed.registry.Commands, skill) {
		return nativeCommand{}, chat.ErrStalePrompt
	}
	return skill, nil
}

// prepareSteer checks native activity and the live image limits before the action barrier.
func (t *Transport) prepareSteer(ctx context.Context, action chat.Action, images []chat.ImageInput) (*rpcCall, error) {
	caps := t.managed.caps
	if !caps.Steer || action.ID == "" || action.AttemptID <= 0 || action.CapabilityRevision != caps.Revision {
		return nil, uc.ErrStaleHandle
	}
	if slices.ContainsFunc(images, func(part chat.ImageInput) bool {
		return max(part.Width, part.Height) > maxSteerDimension
	}) {
		return nil, fmt.Errorf("image exceeds Pi's %d px steering limit; resize it or use Queue", maxSteerDimension)
	}
	skill, err := t.steeringSkill(ctx, action)
	if err != nil {
		return nil, err
	}
	var state nativeState
	if stateErr := t.query(ctx, framing.CommandGetState, &state); stateErr != nil {
		return nil, stateErr
	}
	if state.ID != t.managed.extension.ID || !state.Streaming || state.Compacting || state.Pending != 0 ||
		state.selection() != caps.Effective.OrEmpty() {
		return nil, errors.New("backend Pi steering requires the active session and an empty queue")
	}
	call, err := newRPCCall(commandSteer, action.Text, "", "")
	if err != nil {
		return nil, err
	}
	if attachErr := call.attach(images, caps, state.Model); attachErr != nil {
		return nil, attachErr
	}
	call.steer = &managedSteer{
		operation: action.ID,
		skill:     skill,
		delivery: steeringDelivery{
			id:           call.command.ID,
			attemptID:    action.AttemptID,
			text:         "",
			phase:        queueAwaitingInsertion,
			acknowledged: false,
		},
		done: make(chan error, 1),
	}
	return call, nil
}

// managedSteer joins the ordered queue evidence and RPC disposition without changing turn ownership.
type managedSteer struct {
	skill     nativeCommand    // Only a verified skill may change text on insertion.
	operation string           // Durable action to complete; cleared after resolution.
	delivery  steeringDelivery // Single insertion and removal observed by the reader.
	done      chan error       // One result after the ACK, consumed by the command worker.
}

// matchesInsertion accepts only a native expansion for a verified skill.
func (m *managedSteer) matchesInsertion(sent, queued string) bool {
	if m.skill.skill() {
		return matchesExpansion(sent, m.skill.SourceInfo.Path, queued)
	}
	return sent == queued
}

// observe rejects competing queue changes and any delivery outside the original turn.
func (m *managedSteer) observe(ctx context.Context, t *Transport, s *Stream, call *rpcCall, r framing.Envelope) {
	if r.Type == framing.EventEntryAppended {
		return
	}
	d := &m.delivery
	if !s.active || s.turn.attempt != d.attemptID {
		d.phase = queueAmbiguous
	}
	if r.Type == framing.EventQueueUpdate {
		d.updateQueue(r)
		if d.phase == queueInserted && !m.matchesInsertion(*call.command.Message, d.text) {
			d.phase = queueAmbiguous
		}
	}
	if d.phase == queueRemoved && (r.Type == framing.EventMessageStart || r.Type == framing.EventMessageEnd) {
		d.phase = queueAmbiguous
		if r.Type == framing.EventMessageStart && matchesSteer(r, d.text, call.command.Images) {
			d.phase = queueDelivered
		}
	}
	m.resolve(ctx, t)
}

// ack requires explicit insertion evidence in addition to the correlated queued disposition.
func (m *managedSteer) ack(ctx context.Context, t *Transport, call *rpcCall, line []byte, err error) error {
	if err != nil {
		return err
	}
	var ack framing.Acknowledgment
	if decodeErr := json.Unmarshal(line, &ack); decodeErr != nil {
		return decodeErr
	}
	switch ack.Data.Disposition {
	case framing.DispositionHandled:
		return uc.RefusalError{Cause: errors.New("backend Pi handled the steering input without queueing it")}
	case framing.DispositionQueued:
		if m.delivery.phase == queueAwaitingInsertion {
			m.delivery.phase = queueAmbiguous
		}
		m.delivery.acknowledged = true
		m.resolve(ctx, t)
		return nil
	default:
		return fmt.Errorf("unexpected Pi steering disposition %q for %s", ack.Data.Disposition, call.command.ID)
	}
}

// resolve publishes delivery on the reader before processing any subsequent settlement.
func (m *managedSteer) resolve(ctx context.Context, t *Transport) {
	if !m.delivery.acknowledged || m.operation == "" {
		return
	}
	switch m.delivery.phase {
	case queueDelivered:
		event := uc.NewBarrierEvent(uc.SteeringDelivered, t.epoch).ForAttempt(m.delivery.attemptID)
		event.ItemID = m.operation
		m.done <- event.Publish(ctx, t.events)
	case queueAmbiguous:
		m.done <- errSteeringAmbiguous
	case queueAwaitingInsertion, queueInserted, queueRemoved:
		return
	}
	m.operation = ""
}

// matchesSteer verifies the entire delivered user message, including image order and bytes.
// A transformed or resized attachment is not proof of the original payload.
func matchesSteer(record framing.Envelope, text string, images []framing.Image) bool {
	var message struct {
		Role    string     `json:"role"` // Native sender.
		Content []struct { // Pi always supplies a leading text block, even for image-only input.
			framing.Image
			Text string `json:"text"` // Queued user text.
		} `json:"content"`
	}
	if json.Unmarshal(record.Message, &message) != nil || message.Role != roleUser ||
		len(message.Content) != 1+len(images) ||
		message.Content[0].Type != blockText ||
		message.Content[0].Text != text {
		return false
	}
	for i, want := range images {
		got := message.Content[i+1]
		if got.Type != imageBlock || got.MIME != want.MIME || !bytes.Equal(got.Data, want.Data) {
			return false
		}
	}
	return true
}
