package submission

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// piGroup references one-based positions because Pi accepts only a flat images array.
func piGroup(input uc.Input) (string, []chat.ImageInput) {
	const imageRange = "\n[Attached images %d-%d]"
	var body strings.Builder
	var images []chat.ImageInput
	for i, m := range input.Prompts() {
		if i > 0 {
			body.WriteString("\n\n")
		}
		body.WriteString(m.Text)
		if len(input.Trailing) > 0 && len(m.Images) > 0 {
			fmt.Fprintf(&body, imageRange, len(images)+1, len(images)+len(m.Images))
		}
		images = append(images, m.Images...)
	}
	return body.String(), images
}

// SubmitManaged never sets streamingBehavior. A queued acknowledgement cannot
// identify a new turn and must not be used to accept or replay a task.
func (t *Transport) SubmitManaged(ctx context.Context, input uc.Input) error {
	if t.managed.privateWake(input.Text) {
		return uc.RefusalError{Cause: errPrivateWakeCommand}
	}
	for _, prompt := range input.Trailing {
		if t.managed.privateWake(prompt.Text) {
			return uc.RefusalError{Cause: errPrivateWakeCommand}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	defer cancel()
	state, err := t.idle(ctx)
	if err != nil {
		return err
	}
	if preflightErr := t.preflight(ctx, state, input); preflightErr != nil {
		return preflightErr
	}
	body, images := piGroup(input)
	call, err := newRPCCall(framing.CommandPrompt, body, "", "")
	if err != nil {
		return err
	}
	call.attemptID = input.AttemptID
	if attachErr := call.attach(images, t.managed.caps, state.Model); attachErr != nil {
		return attachErr
	}
	intent := uc.NewBarrierEvent(uc.GuidedInputSent, t.epoch).ForAttempt(input.AttemptID)
	intent.BackendID = mo.Some(state.ID)
	if publishErr := intent.Publish(ctx, t.events); publishErr != nil {
		return publishErr
	}
	err = t.request(ctx, call)
	if _, queued := errors.AsType[uc.QueuedInputError](err); queued {
		return errors.Join(err, t.ClearQueue(ctx))
	}
	return err
}

// preflight refreshes capabilities, rejects implicit slash commands, and updates guidance before dispatch.
func (t *Transport) preflight(ctx context.Context, state nativeState, input uc.Input) error {
	previous := t.managed.caps
	if err := t.discover(ctx, state); err != nil {
		return err
	}
	if previous.Effective != t.managed.caps.Effective {
		return errors.New("effective Pi selection changed before dispatch")
	}
	if strings.HasPrefix(input.Text, skillPrefix) && previous.Revision != t.managed.caps.Revision {
		return chat.ErrStalePrompt
	}
	if err := t.managed.registry.checkManagedCommands(input); err != nil {
		return err
	}
	return t.managed.extension.Refresh(input.Context)
}

// attach validates and encodes image attachments onto the RPC command against model and byte limits.
func (call *rpcCall) attach(images []chat.ImageInput, caps chat.Capabilities, model nativeModel) error {
	if len(images) > 0 {
		if limit := model.imageCount(); limit == 0 {
			return fmt.Errorf("selected Pi model %s does not accept images", model.name())
		} else if len(images) > limit {
			return fmt.Errorf("selected Pi model %s accepts at most %d images", model.name(), limit)
		}
		parts := make([]chat.Image, 0, len(images))
		for _, part := range images {
			parts = append(parts, part.Image)
			call.command.Images = append(call.command.Images, framing.Image{
				Type: imageBlock,
				MIME: part.MediaType,
				Data: part.Data,
			})
		}
		if err := caps.ImageBudget(caps.Effective.OrEmpty(), call.command.Type == commandSteer).
			Check(parts); err != nil {
			return err
		}
	}
	limit := framing.MaxFrameBytes - 1
	if model.Limits.RequestBytes > 0 {
		limit = min(limit, model.Limits.RequestBytes)
	}
	data, encodeErr := json.Marshal(call.command)
	if encodeErr != nil {
		return encodeErr
	}
	if len(data) > limit {
		return uc.OverflowError{Cause: fmt.Errorf("request for Pi model %s exceeds %d bytes", model.name(), limit)}
	}
	return nil
}

// Command runs only live, advertised extension commands.
func (t *Transport) Command(ctx context.Context, action chat.Action) error {
	if t.managed.privateWake(action.Text) {
		return uc.RefusalError{Cause: errPrivateWakeCommand}
	}
	ctx, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	defer cancel()
	state, err := t.idle(ctx)
	if err != nil {
		return uc.RefusalError{Cause: err}
	}
	if err = t.discover(ctx, state); err != nil {
		return uc.RefusalError{Cause: err}
	}
	name, _, _ := strings.Cut(action.Text, " ")
	caps := t.managed.caps
	if action.CapabilityRevision != caps.Revision || !caps.Advertises(action.Text, name) ||
		len(action.Images) > 0 {
		return uc.RefusalError{Cause: errors.New("unsupported Pi command or arguments")}
	}
	command := strings.TrimPrefix(name, "/")
	call, err := newRPCCall(framing.CommandPrompt, action.Text, "", extensionCommandPrefix+command)
	if err != nil {
		return err
	}
	if err = t.request(ctx, call); err == nil {
		t.refreshUsage(ctx)
	}
	return err
}

// Compact rewrites the loaded session's context without submitting input.
func (t *Transport) Compact(ctx context.Context) error {
	idleCtx, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	_, err := t.idle(idleCtx)
	cancel()
	if err != nil {
		return uc.RefusalError{Cause: err}
	}
	call, err := newRPCCall(framing.CommandCompact, "", "", "")
	if err != nil {
		return err
	}
	// The native ACK includes the result of summarization, not just admission.
	if requestErr := t.request(ctx, call); requestErr != nil {
		return requestErr
	}
	t.refreshUsage(ctx)
	return nil
}

// ClearQueue removes native pending input before interrupting the active run.
func (t *Transport) ClearQueue(ctx context.Context) error {
	return t.query(ctx, clearQueue, nil)
}

// managedReply accepts only the disposition that corresponds to the requested operation.
func (s *Stream) managedReply(
	ctx context.Context, t *Transport, call *rpcCall, line []byte, diagnostic string, err error,
) error {
	if _, handled := errors.AsType[uc.HandledInputError](err); handled {
		if call.source != "" && diagnostic == "" {
			return nil
		}
		return uc.RefusalError{Cause: err}
	}
	if err != nil {
		return err
	}
	var ack framing.Acknowledgment
	if decodeErr := json.Unmarshal(line, &ack); decodeErr != nil {
		return decodeErr
	}
	if call.source != "" || ack.Data.Disposition != framing.DispositionStarted {
		err = fmt.Errorf("unexpected Pi prompt disposition %q", ack.Data.Disposition)
		if call.source != "" {
			_ = uc.NewObservationLostEvent(t.epoch, err).Publish(ctx, t.events)
		}
		return err
	}
	s.turn = managedTurn{
		attempt: call.attemptID,
		message: 0,
		answer:  "",
	}
	return s.applyPromptReply(ctx, t, call.attemptID, nil)
}
