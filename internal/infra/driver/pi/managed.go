package pi

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/submission"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// managedHandle adds the qualified controls without changing delegated submission or steering.
type managedHandle struct {
	*handle                      // Embedded base RPC handle.
	extension launch.Extension   // Private bootstrap files and provisional session ID.
	cancel    context.CancelFunc // Stops the protocol reader goroutine on close.
}

// managedHandle implements the qualified session controls.
var (
	_ uc.AgentHandle      = (*managedHandle)(nil)
	_ uc.ManagedSteerer   = (*managedHandle)(nil)
	_ uc.ManagedSelector  = (*managedHandle)(nil)
	_ uc.ManagedCommander = (*managedHandle)(nil)
	_ uc.ManagedCompactor = (*managedHandle)(nil)
)

// OpenManaged waits for both the bound SDK inventory and the extension's active tools before Send.
func (s *Service) OpenManaged(ctx context.Context, prepared uc.PreparedLaunch, open uc.ManagedOpen,
	events chan<- uc.DriverEvent,
) (uc.AgentHandle, error) {
	ops, err := s.compatibility.ResolveBinding(prepared.HandlerID, prepared.InstalledVersion)
	if err != nil {
		return nil, err
	}
	snapshot, err := launch.DecodeSnapshot(prepared.Snapshot)
	if err != nil {
		return nil, err
	}
	if argErr := ops.validateExtraArgs(snapshot.ExtraArgs); argErr != nil {
		return nil, argErr
	}
	p, extension, err := launch.StartManaged(ctx, snapshot, open, events, ops.buildArgs)
	if p == nil {
		return nil, err
	}
	readerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	transport := submission.NewTransport(p, done, open.Request.Epoch, open.Request.BackendID != "", events)
	transport.Attach(extension, open.Proof, ops.managedSteering)
	h := &managedHandle{
		handle: &handle{
			process:    p,
			readerDone: done,
			transport:  transport,
			ops:        ops,
		},
		extension: extension,
		cancel:    cancel,
	}
	go h.readProtocol(readerCtx)
	if err == nil {
		err = transport.Qualify(ctx, snapshot, open)
	}
	if err != nil {
		return nil, errors.Join(err, h.Close())
	}
	return h, nil
}

// ConfirmResume verifies the same ID already checked against Pi's on-disk and loaded history.
func (h *managedHandle) ConfirmResume(ctx context.Context, req uc.LaunchRequest) error {
	if req.BackendID != h.extension.ID {
		return uc.ErrStaleHandle
	}
	return ctx.Err()
}

// Submit never converts an ordinary input to steering, even on a reused handle.
func (h *managedHandle) Submit(ctx context.Context, input uc.Input, _ bool) error {
	return h.transport.SubmitManaged(ctx, input)
}

// Steer targets the acknowledged attempt without submitting a new prompt.
func (h *managedHandle) Steer(ctx context.Context, action chat.Action, images []chat.ImageInput) error {
	return h.transport.Steer(ctx, action, images)
}

// SelectSettings updates the live model and thinking selection through the transport.
func (h *managedHandle) SelectSettings(ctx context.Context, choice chat.Selection) error {
	return h.transport.SelectSettings(ctx, choice)
}

// Command invokes a live advertised extension command through the transport.
func (h *managedHandle) Command(ctx context.Context, action chat.Action) error {
	return h.transport.Command(ctx, action)
}

// Compact invokes the native context rewrite on the managed conversation.
func (h *managedHandle) Compact(ctx context.Context) error {
	return h.transport.Compact(ctx)
}

// Interrupt clears native queued input before the transport drains abort and its private wake reply.
// The managed actor retires the handle after the bounded drain, including on transport failure.
func (h *managedHandle) Interrupt(ctx context.Context) ([]uc.DriverEvent, error) {
	clearErr := h.transport.ClearQueue(ctx)
	drained, err := h.handle.Interrupt(ctx)
	return drained, errors.Join(clearErr, err)
}

// Close cancels the protocol reader, closes the base handle, and removes extension files.
func (h *managedHandle) Close() error {
	h.cancel()
	return errors.Join(h.handle.Close(), h.extension.Close())
}
