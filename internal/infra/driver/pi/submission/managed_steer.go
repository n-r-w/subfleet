package submission

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// commandSteer queues guidance without starting a turn even if the active run just ended.
const commandSteer = "steer"

// Steer keeps command ownership through native consumption or cleanup, not just insertion.
func (t *Transport) Steer(ctx context.Context, action chat.Action, images []chat.ImageInput) error {
	if t.managed.privateWake(action.Text) {
		return uc.RefusalError{Cause: errPrivateWakeCommand}
	}
	call, err := t.prepareSteer(ctx, action, images)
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
		if clearErr := t.clearSteerSlot(cleanup, action, err); clearErr != nil {
			err = errors.Join(err, clearErr)
		} else {
			return err
		}
	}
	// Retire the handle rather than letting an unbounded late write target another prompt.
	safeErr := t.managed.startup.redactError(err)
	_ = uc.NewObservationLostEvent(t.epoch, safeErr).Publish(ctx, t.events)
	return safeErr
}

// clearSteerSlot reports uncertainty only when Pi acknowledges clearing a still-live native slot.
func (t *Transport) clearSteerSlot(ctx context.Context, action chat.Action, cause error) error {
	call, err := newRPCCall(clearQueue, "", "", "")
	if err != nil {
		return err
	}
	event := uc.NewBarrierEvent(uc.SteeringUncertain, t.epoch).ForAttempt(action.AttemptID)
	event.ItemID, event.Cause = action.ID, cause
	call.cleanupEvidence = mo.Some(event)
	return t.request(ctx, call)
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
	catalog, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	skill, err := t.steeringSkill(catalog, action)
	cancel()
	if err != nil {
		return nil, err
	}
	state, err := t.waitSteerState(ctx, caps.Effective.OrEmpty())
	if err != nil {
		return nil, err
	}
	call, err := newRPCCall(commandSteer, action.Text, "", "")
	if err != nil {
		return nil, err
	}
	if attachErr := call.attach(images, caps, state.Model); attachErr != nil {
		return nil, attachErr
	}
	dimensions := make([]imageDimensions, len(images))
	for i, part := range images {
		dimensions[i] = imageDimensions{
			Width:  int(part.Width),
			Height: int(part.Height),
		}
	}
	call.steer = &managedSteer{
		ackSeen:    false,
		dimensions: dimensions,
		omission:   nil,
		operation:  action.ID,
		skill:      skill,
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

// waitSteerState rechecks only temporary native contention for the actor's current correction job.
func (t *Transport) waitSteerState(ctx context.Context, effective chat.Selection) (nativeState, error) {
	const firstDelay, maxDelay = 50 * time.Millisecond, 500 * time.Millisecond
	delays := backoff.NewExponentialBackOff()
	delays.InitialInterval, delays.MaxInterval, delays.RandomizationFactor = firstDelay, maxDelay, 0
	for {
		var state nativeState
		read, cancel := context.WithTimeout(ctx, framing.AckTimeout)
		err := t.query(read, framing.CommandGetState, &state)
		cancel()
		if err != nil {
			return nativeState{}, err
		}
		if state.ID != t.managed.extension.ID || !state.Streaming || state.selection() != effective {
			return nativeState{}, errors.New("backend Pi no longer reports the original active session and selection")
		}
		if !state.Compacting && state.Pending == 0 {
			return state, nil
		}

		// The query released RPC ownership. The actor cancels this job on closure, Stop or revision changes.
		timer := time.NewTimer(delays.NextBackOff())
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nativeState{}, ctx.Err()
		case <-t.readerDone:
			timer.Stop()
			return nativeState{}, errors.New("backend Pi closed during steering readiness checks")
		}
	}
}

// managedSteer joins the ordered queue evidence and RPC disposition without changing turn ownership.
type managedSteer struct {
	ackSeen    bool              // Whether the first correlated response has been routed.
	dimensions []imageDimensions // Original dimensions in wire image order.
	omission   error             // Exact notices from a partially consumed steer.
	skill      nativeCommand     // Only a verified skill may change text on insertion.
	operation  string            // Durable action to complete; cleared after resolution.
	delivery   steeringDelivery  // Single insertion and removal observed by the reader.
	done       chan error        // One result after the ACK, consumed by the command worker.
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
		if r.Type == framing.EventMessageStart {
			matched, omission := matchesSteer(r, d.text, call.command.Images, m.dimensions)
			if omission != "" {
				d.phase, m.omission = queueOmitted, errors.New(omission)
			} else if matched {
				d.phase = queueDelivered
			}
		}
	}
	m.resolve(ctx, t, s)
}

// ack requires explicit insertion evidence in addition to the correlated queued disposition.
func (m *managedSteer) ack(ctx context.Context, t *Transport, s *Stream, call *rpcCall, line []byte, err error) error {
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
		m.resolve(ctx, t, s)
		return nil
	default:
		return fmt.Errorf("unexpected Pi steering disposition %q for %s", ack.Data.Disposition, call.command.ID)
	}
}

// resolve publishes delivery on the reader before processing any subsequent settlement.
func (m *managedSteer) resolve(ctx context.Context, t *Transport, s *Stream) {
	if !m.delivery.acknowledged || m.operation == "" {
		return
	}
	switch m.delivery.phase {
	case queueDelivered, queueOmitted:
		kind := uc.SteeringDelivered
		if m.delivery.phase == queueOmitted {
			kind = uc.SteeringUncertain
		}
		event := uc.NewBarrierEvent(kind, t.epoch).ForAttempt(m.delivery.attemptID)
		event.ItemID, event.Cause = m.operation, m.omission
		m.done <- s.emit(ctx, t, event)
	case queueAmbiguous:
		m.done <- errSteeringAmbiguous
	case queueAwaitingInsertion, queueInserted, queueRemoved:
		return
	}
	m.operation = ""
}

// steerBlock decodes a text or image block in the native user message.
type steerBlock struct {
	framing.Image        // Wire content kind, media type, and bytes.
	Text          string `json:"text"` // Queued user text.
}

// sameSteerImage checks the unmodified delivery of one wire image.
func sameSteerImage(got steerBlock, want framing.Image) bool {
	return got.MIME == want.MIME && bytes.Equal(got.Data, want.Data)
}

// matchesSteer identifies exact or explained delivery, or returns Pi's notices for partial delivery.
func matchesSteer(
	record framing.Envelope, text string, images []framing.Image, dimensions []imageDimensions,
) (matched bool, omission string) {
	var message struct {
		Role    string       `json:"role"`    // Native sender.
		Content []steerBlock `json:"content"` // Pi supplies a leading text block, even for image-only input.
	}
	if json.Unmarshal(record.Message, &message) != nil || message.Role != roleUser ||
		len(message.Content) == 0 || message.Content[0].Type != blockText {
		return false, ""
	}
	gotText, got := message.Content[0].Text, message.Content[1:]
	for _, block := range got {
		if block.Type != imageBlock {
			return false, ""
		}
	}
	if gotText == text {
		return slices.EqualFunc(got, images, sameSteerImage), ""
	}
	body, hints := splitImageNotes(gotText)
	if body != text || len(hints) == 0 {
		return false, ""
	}
	if len(got) < len(images) {
		return false, omissionText(hints)
	}
	if len(got) != len(images) || len(images) == 0 {
		return false, ""
	}
	return matchesNormalizedSteer(got, images, dimensions, hints), ""
}

// matchesNormalizedSteer consumes Pi's hints from right to left in image order.
func matchesNormalizedSteer(
	got []steerBlock, sent []framing.Image, dimensions []imageDimensions, hints []imageNote,
) bool {
	for i, want := range slices.Backward(sent) {
		if sameSteerImage(got[i], want) {
			continue
		}
		// Pi emits conversion then resize for one slot. Reverse matching lets a later
		// native image claim its resize before a preceding conversion can consume it.
		resized := len(hints) > 0 && hints[len(hints)-1].matchesResize(got[i].Image, dimensions[i])
		if resized {
			hints = hints[:len(hints)-1]
		}
		if nativeImageMIME(want.MIME) {
			if !resized {
				return false
			}
			continue
		}
		if len(hints) == 0 || !hints[len(hints)-1].matchesConversion(want.MIME, got[i].MIME) {
			return false
		}
		hints = hints[:len(hints)-1]
	}
	return len(hints) == 0
}
