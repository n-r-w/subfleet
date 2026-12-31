package pi

import (
	"context"
	"errors"
	"strings"

	"github.com/samber/mo"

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
	_ uc.ManagedRefresher = (*managedHandle)(nil)
)

// OpenManaged waits for both the bound SDK inventory and the extension's active tools before Send.
// When a fresh LaunchOverride without an inline API key causes Pi to exit before readiness with a
// model/provider resolution error, it cleans up and retries once without selector flags on argv.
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
	canRetryOverride := canRetryLaunchOverride(open, snapshot)
	h, spawned, readyReached, err, closeErr := openManagedAttempt(
		ctx, snapshot, open, events, ops, canRetryOverride,
	)
	if err == nil {
		return h, nil
	}
	if !canRetryOverride || !spawned || readyReached || closeErr != nil ||
		!isPreReadinessSelectorExit(ctx, err) {
		return nil, errors.Join(err, closeErr)
	}
	return retryManagedWithoutOverride(ctx, snapshot, open, events, ops, err)
}

// canRetryLaunchOverride reports whether a fresh open passed an argv LaunchOverride eligible for default retry.
func canRetryLaunchOverride(open uc.ManagedOpen, snapshot launch.Snapshot) bool {
	override, hasOverride := open.LaunchOverride.Get()
	return open.Request.BackendID == "" &&
		hasOverride && override.Model != "" &&
		!launch.HasInlineAPIKey(snapshot.ExtraArgs)
}

// retryManagedWithoutOverride rotates the bridge proof when configured and retries once without selector flags.
func retryManagedWithoutOverride(
	ctx context.Context,
	snapshot launch.Snapshot,
	open uc.ManagedOpen,
	events chan<- uc.DriverEvent,
	ops operations,
	initialErr error,
) (uc.AgentHandle, error) {
	retryOpen := open
	retryOpen.LaunchOverride = mo.None[chat.Selection]()
	if open.RetryProof != nil {
		nextProof, ok := open.RetryProof()
		if !ok {
			return nil, initialErr
		}
		retryOpen.Proof = nextProof
	}
	retrySnapshot := snapshot
	retrySnapshot.Model = ""
	retrySnapshot.Thinking = ""
	retrySnapshot.ExtraArgs = launch.StripSelectionArgs(snapshot.ExtraArgs)
	h, _, _, retryErr, retryCloseErr := openManagedAttempt(
		ctx, retrySnapshot, retryOpen, events, ops, false,
	)
	if retryErr != nil {
		return nil, errors.Join(retryErr, retryCloseErr)
	}
	return h, nil
}

// openManagedAttempt spawns one Pi RPC process, runs qualification, and closes the handle on failure.
func openManagedAttempt(
	ctx context.Context,
	snapshot launch.Snapshot,
	open uc.ManagedOpen,
	events chan<- uc.DriverEvent,
	ops operations,
	suppressPreReadyLoss bool,
) (h *managedHandle, spawned, readyReached bool, err, closeErr error) {
	p, extension, startErr := launch.StartManaged(ctx, snapshot, open, events, ops.buildArgs)
	if p == nil {
		return nil, false, false, startErr, nil
	}
	readerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	transport := submission.NewTransport(p, done, open.Request.Epoch, open.Request.BackendID != "", events)
	transport.Attach(extension, open.Proof, ops.managedSteering)
	transport.AttachRedaction(snapshot.Env, snapshot.ExtraArgs)
	if suppressPreReadyLoss {
		transport.SuppressPreReadinessLoss()
	}
	h = &managedHandle{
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
	err = startErr
	if err == nil {
		err = transport.Qualify(ctx, snapshot, open)
	}
	if err != nil {
		readyReached = transport.ReadinessReached()
		return nil, true, readyReached, err, h.Close()
	}
	return h, true, true, nil, nil
}

// isPreReadinessSelectorExit reports whether err is a pre-RPC model, provider, or thinking resolution failure.
func isPreReadinessSelectorExit(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	const (
		markerUnknown     = "unknown"
		markerInvalid     = "invalid"
		markerUnsupported = "unsupported"
	)
	text := strings.ToLower(err.Error())
	for _, excluded := range []string{
		"401", "403", "unauth", "authenticat", "forbidden", "permission",
		"credential", "api key", "api_key", "token", "login",
		"rate limit", "quota", "billing", "bridge", "extension", "subfleet",
		"wake command", "timeout", "deadline", "cancel",
		"no such file", "executable",
	} {
		if strings.Contains(text, excluded) {
			return false
		}
	}
	if strings.Contains(text, "unknown provider") {
		return true
	}
	if strings.Contains(text, "model") {
		for _, marker := range []string{
			"not found", markerUnknown, markerUnsupported, "ambiguous",
			markerInvalid, "unavailable", "does not exist", "no such",
		} {
			if strings.Contains(text, marker) {
				return true
			}
		}
	}
	if strings.Contains(text, "thinking") {
		for _, marker := range []string{markerInvalid, markerUnknown, markerUnsupported} {
			if strings.Contains(text, marker) {
				return true
			}
		}
	}
	return false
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

// SupportsLiveRefresh reports that live managed Pi handles can refresh capabilities on demand.
func (*managedHandle) SupportsLiveRefresh() bool { return true }

// RefreshCapabilities queries live idle capabilities and emits CapabilitiesChanged when changed.
func (h *managedHandle) RefreshCapabilities(ctx context.Context) error {
	return h.transport.RefreshCapabilities(ctx)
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
