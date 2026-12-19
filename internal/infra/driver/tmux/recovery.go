package tmux

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// savedTarget matches the random tmux target allocated for one owned launch.
var savedTarget = regexp.MustCompile(`^sf-[a-z2-7]{26}$`)

// ValidateSaved checks the terminal snapshot and the saved native handler without a CLI probe.
func (s *Service) ValidateSaved(saved executionuc.PreparedLaunch) error {
	snapshot, managed, err := decodeLaunch(saved)
	if err != nil {
		return err
	}
	reg, ok := s.profiles[snapshot.Profile]
	if !ok {
		return fmt.Errorf("unknown saved terminal profile %q", snapshot.Profile)
	}
	profile, bindErr := reg.Compatibility.ResolveBinding(saved.HandlerID, saved.InstalledVersion)
	if bindErr != nil {
		return bindErr
	}
	if dirErr := validateManagedDir(profile, snapshot, managed); dirErr != nil {
		return dirErr
	}
	return profile.ValidateLaunch(snapshot.launchContext(""))
}

// Recover checks the original pane, then resolves the saved profile before restoring observation.
func (s *Service) Recover(
	ctx context.Context, request executionuc.RecoveryRequest, events chan<- executionuc.DriverEvent,
) (executionuc.RecoveredHandle, error) {
	saved, err := s.savedHandle(request.Resource)
	if err != nil {
		return executionuc.RecoveredHandle{}, err
	}
	h := saved.handle
	p, err := h.terminal.readPane(ctx)
	if err != nil {
		gone := missingTarget(err) || errors.Is(err, errOwnedPaneChanged)
		return executionuc.RecoveredHandle{
			Handle:           nil,
			Activate:         nil,
			Observations:     nil,
			LossProgress:     nil,
			InspectionFailed: !gone,
			Gone:             gone,
			PaneScreen:       "",
			Exited:           false,
		}, err
	}
	result := executionuc.RecoveredHandle{
		Handle:           h,
		Activate:         nil,
		Observations:     nil,
		LossProgress:     nil,
		InspectionFailed: false,
		Gone:             false,
		PaneScreen:       "",
		Exited:           p.dead,
	}
	if p.dead {
		exit := h.terminal.exitCause(ctx, p)
		var captureErr error
		result.PaneScreen, captureErr = h.terminal.capture(ctx)
		return result, errors.Join(exit, captureErr)
	}
	if request.Operation == executionuc.InspectRetained {
		return result, nil
	}
	if saved.inputPending {
		return result, errors.New("saved terminal input is pending without a matching committed acknowledgment")
	}
	reg, ok := s.profiles[saved.snapshot.Profile]
	if !ok {
		return result, fmt.Errorf("unknown saved terminal profile %q", saved.snapshot.Profile)
	}
	profile, bindErr := reg.Compatibility.ResolveBinding(
		request.Resource.Launch.HandlerID,
		request.Resource.Launch.InstalledVersion,
	)
	if bindErr != nil {
		return result, bindErr
	}
	sess, restoreErr := profile.RestoreSession(
		h.terminal.name, saved.snapshot.launchContext(request.BackendID), saved.profileState,
	)
	if restoreErr != nil {
		return result, restoreErr
	}
	h.session = sess
	h.epoch, h.events, h.id, h.checkpoint = request.Epoch, events, request.BackendID, request.Checkpoint
	if observeErr := h.restoreObservation(ctx, p, request.Operation != executionuc.ReattachSettled); observeErr != nil {
		return result, observeErr
	}
	if request.Operation == executionuc.DrainInterrupted {
		return h.observeInterrupted(ctx, result)
	}
	result.Activate = h.watchRecovered
	return result, nil
}

// observeInterrupted drains terminal evidence without repeating a potentially delivered interrupt key.
func (h *handle) observeInterrupted(
	ctx context.Context, result executionuc.RecoveredHandle,
) (executionuc.RecoveredHandle, error) {
	collect := func(_ context.Context, events []executionuc.DriverEvent) error {
		for i := range events {
			event := &events[i]
			if event.Kind == executionuc.ObservationLost || event.Kind == executionuc.ProcessExit {
				result.LossProgress = event.ProgressBatch
				result.PaneScreen = event.PaneScreen
				result.Exited = event.Kind == executionuc.ProcessExit
				continue
			}
			result.Observations = append(result.Observations, *event)
		}
		return nil
	}
	for {
		if _, err := h.terminal.livePane(ctx); err != nil {
			loss := h.lossEvent(ctx, nil, err)
			result.PaneScreen, result.Exited = loss.PaneScreen, loss.Kind == executionuc.ProcessExit
			return result, loss.Cause
		}
		idle, err := h.sample(ctx, false, false, collect)
		if err != nil || h.active == nil {
			return result, err
		}
		if idle {
			return result, errors.New("unconfirmed interruption: terminal became idle without a terminal result")
		}
		if waitErr := pause(ctx, pollInterval); waitErr != nil {
			return result, fmt.Errorf("unconfirmed interruption: %w", waitErr)
		}
	}
}

// watchRecovered begins polling a verified pane only after the startup decision succeeds.
func (h *handle) watchRecovered(ctx context.Context) {
	h.startWatcher(ctx)
	close(h.watchStart)
	h.watchStart = nil
}

// ReleaseResource closes a verified retained pane without attaching a watcher or sending keys.
func (s *Service) ReleaseResource(ctx context.Context, resource executionuc.RetainedResource) error {
	saved, err := s.savedHandle(resource)
	if err != nil {
		return err
	}
	return errors.Join(saved.handle.terminal.close(ctx), saved.handle.closeProfileRuntime())
}

// recoveredTarget holds a decoded retained handle and its persisted runtime metadata.
type recoveredTarget struct {
	handle       *handle        // handle wraps the verified tmux target and release hook.
	inputPending bool           // inputPending reports whether input was sent without a committed ack.
	profileState []byte         // profileState carries opaque persisted profile runtime state.
	snapshot     launchSnapshot // snapshot holds the immutable launch configuration for this target.
}

// savedHandle decodes the original target without using the currently configured terminal socket.
func (s *Service) savedHandle(resource executionuc.RetainedResource) (recoveredTarget, error) {
	snapshot, _, err := decodeLaunch(resource.Launch)
	if err != nil {
		return recoveredTarget{}, err
	}
	var runtime retainedRuntime
	if decodeErr := json.Unmarshal([]byte(resource.Runtime), &runtime); decodeErr != nil {
		return recoveredTarget{}, fmt.Errorf("decode saved terminal resource: %w", decodeErr)
	}
	if !savedTarget.MatchString(runtime.Target) {
		return recoveredTarget{}, fmt.Errorf(
			"invalid saved terminal resource for target %q", runtime.Target,
		)
	}
	releaseRuntime, err := s.validateAndBindRelease(snapshot.Profile, resource.Launch, runtime)
	if err != nil {
		return recoveredTarget{}, err
	}
	identity, err := parsePaneIdentity(runtime.PaneIdentity, runtime.Target)
	if err != nil {
		// A reservation committed before spawn is not proof of any created pane.
		return recoveredTarget{}, err
	}
	if endpointErr := validateEndpoint(runtime.SocketPath, snapshot.Socket); endpointErr != nil {
		return recoveredTarget{}, endpointErr
	}
	h := newHandle(
		snapshot,
		s.profileLabel(snapshot.Profile),
		releaseRuntime,
		runtime.Target,
		executionuc.LaunchRequest{},
		nil,
	)
	h.terminal.owned, h.terminal.endpoint = identity, runtime.SocketPath
	return recoveredTarget{
		handle:       h,
		inputPending: runtime.InputPending,
		profileState: runtime.ProfileState,
		snapshot:     snapshot,
	}, nil
}

// validateAndBindRelease resolves the saved compatibility route (falling back to default for removed handlers),
// validates persisted profile runtime state, and builds its release cleanup hook.
func (s *Service) validateAndBindRelease(
	kind driver.ProfileKind, launch executionuc.PreparedLaunch, runtime retainedRuntime,
) (func() error, error) {
	noop := func() error { return nil }
	reg, ok := s.profiles[kind]
	if !ok {
		return noop, nil
	}
	routeProfile, err := reg.Compatibility.ResolveBinding(launch.HandlerID, launch.InstalledVersion)
	if err != nil {
		var hasDefault bool
		routeProfile, hasDefault = reg.Compatibility.Default()
		if !hasDefault {
			return noop, nil
		}
	}
	if valErr := routeProfile.ValidateRuntime(runtime.Target, runtime.ProfileState); valErr != nil {
		return nil, valErr
	}
	target := runtime.Target
	stateCopy := runtime.ProfileState
	return func() error {
		return routeProfile.ReleaseRuntime(target, stateCopy)
	}, nil
}

// restoreObservation binds a saved checkpoint only to the same native conversation.
func (h *handle) restoreObservation(ctx context.Context, p pane, active bool) error {
	id, err := h.session.Identity(ctx, p.pid)
	if err != nil {
		return err
	}
	if id == "" || id != h.id {
		return fmt.Errorf("saved terminal conversation %q does not match owned pane conversation %q", h.id, id)
	}
	h.active, err = h.session.Restore(ctx, id, h.checkpoint, active)
	if err != nil {
		return err
	}
	// The accepted native conversation already passed startup readiness; skip initial startup checks.
	h.ready = true
	return nil
}
