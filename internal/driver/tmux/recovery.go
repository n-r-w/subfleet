package tmux

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// savedTarget matches the random tmux target allocated for one owned launch.
var savedTarget = regexp.MustCompile(`^sf-[a-z2-7]{26}$`)

// ValidateSaved checks the terminal snapshot and the saved native handler without a CLI probe.
func (s *Service) ValidateSaved(saved session.PreparedLaunch) error {
	snapshot, _, err := decodeLaunch(saved)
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
	if argErr := profile.ValidateExtraArgs(snapshot.ExtraArgs, snapshot.Agent != ""); argErr != nil {
		return argErr
	}
	_, err = profile.Arguments(snapshot.nativeContext("", ""))
	return err
}

// Recover checks the original pane, then resolves the saved profile before restoring observation.
func (s *Service) Recover(
	ctx context.Context, request session.RecoveryRequest, events chan<- session.DriverEvent,
) (session.RecoveredHandle, error) {
	h, pending, snapshot, err := s.savedHandle(request.Resource)
	if err != nil {
		return session.RecoveredHandle{}, err
	}
	p, err := h.terminal.readPane(ctx)
	if err != nil {
		gone := missingTarget(err) || errors.Is(err, errOwnedPaneChanged)
		return session.RecoveredHandle{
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
	result := session.RecoveredHandle{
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
	if request.Operation == session.InspectRetained {
		return result, nil
	}
	if pending {
		return result, errors.New("saved terminal input is pending without a matching committed acknowledgment")
	}
	reg, ok := s.profiles[snapshot.Profile]
	if !ok {
		return result, fmt.Errorf("unknown saved terminal profile %q", snapshot.Profile)
	}
	profile, bindErr := reg.Compatibility.ResolveBinding(
		request.Resource.Launch.HandlerID,
		request.Resource.Launch.InstalledVersion,
	)
	if bindErr != nil {
		return result, bindErr
	}
	h.profile = profile
	h.epoch, h.events, h.id, h.checkpoint = request.Epoch, events, request.BackendID, request.Checkpoint
	if observeErr := h.restoreObservation(ctx, p, request.Operation != session.ReattachSettled); observeErr != nil {
		return result, observeErr
	}
	if request.Operation == session.DrainInterrupted {
		return h.observeInterrupted(ctx, result)
	}
	result.Activate = h.watchRecovered
	return result, nil
}

// observeInterrupted drains terminal evidence without repeating a potentially delivered interrupt key.
func (h *handle) observeInterrupted(
	ctx context.Context, result session.RecoveredHandle,
) (session.RecoveredHandle, error) {
	collect := func(_ context.Context, events []session.DriverEvent) error {
		for i := range events {
			event := &events[i]
			if event.Kind == session.ObservationLost || event.Kind == session.ProcessExit {
				result.LossProgress = event.ProgressBatch
				result.PaneScreen = event.PaneScreen
				result.Exited = event.Kind == session.ProcessExit
				continue
			}
			result.Observations = append(result.Observations, *event)
		}
		return nil
	}
	for {
		if _, err := h.terminal.livePane(ctx); err != nil {
			loss := h.lossEvent(ctx, nil, err)
			result.PaneScreen, result.Exited = loss.PaneScreen, loss.Kind == session.ProcessExit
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
func (s *Service) ReleaseResource(ctx context.Context, resource session.RetainedResource) error {
	h, _, _, err := s.savedHandle(resource)
	if err != nil {
		return err
	}
	return errors.Join(h.terminal.close(ctx), removeLaunchLog(h.log))
}

// savedHandle decodes the original target without using the currently configured terminal socket.
func (s *Service) savedHandle(resource session.RetainedResource) (*handle, bool, launchSnapshot, error) {
	snapshot, _, err := decodeLaunch(resource.Launch)
	if err != nil {
		return nil, false, launchSnapshot{}, err
	}
	var runtime retainedRuntime
	if decodeErr := json.Unmarshal([]byte(resource.Runtime), &runtime); decodeErr != nil {
		return nil, false, launchSnapshot{}, fmt.Errorf("decode saved terminal resource: %w", decodeErr)
	}
	if !savedTarget.MatchString(runtime.Target) || runtime.LogPath != filepath.Join(s.logsDir, runtime.Target+".log") {
		return nil, false, launchSnapshot{}, fmt.Errorf("invalid saved terminal resource for target %q", runtime.Target)
	}
	identity, err := parsePaneIdentity(runtime.PaneIdentity, runtime.Target)
	if err != nil {
		// A reservation committed before spawn is not proof of any created pane.
		return nil, false, launchSnapshot{}, err
	}
	if endpointErr := validateEndpoint(runtime.SocketPath, snapshot.Socket); endpointErr != nil {
		return nil, false, launchSnapshot{}, endpointErr
	}
	h := newHandle(
		snapshot,
		s.profileLabel(snapshot.Profile),
		nil,
		runtime.Target,
		runtime.LogPath,
		session.LaunchRequest{},
		nil,
	)
	h.terminal.owned, h.terminal.endpoint = identity, runtime.SocketPath
	return h, runtime.InputPending, snapshot, nil
}

// restoreObservation binds a saved checkpoint only to the same native conversation.
func (h *handle) restoreObservation(ctx context.Context, p pane, active bool) error {
	id, err := h.profile.Identity(ctx, h.settings.DataDir, p.pid)
	if err != nil {
		return err
	}
	if id == "" || id != h.id {
		return fmt.Errorf("saved terminal conversation %q does not match owned pane conversation %q", h.id, id)
	}
	h.active, err = h.profile.Restore(ctx, ObservationContext{
		DataDir:        h.settings.DataDir,
		ConversationID: id,
		LogPath:        h.log,
	}, h.checkpoint, active)
	if err != nil {
		return err
	}
	// The accepted native conversation already passed startup readiness; don't read its launch log again.
	h.ready = true
	return nil
}
