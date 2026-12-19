package tmux

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Lifecycle timing bounds for tmux startup, identity discovery, polling, and cleanup.
const (
	startupTimeout  = 30 * time.Second       // startupTimeout bounds native screen initialization.
	identityTimeout = 10 * time.Second       // identityTimeout bounds lock discovery for a resumed conversation.
	followUpTimeout = 5 * time.Second        // followUpTimeout bounds interruption before warm input.
	pollInterval    = 100 * time.Millisecond // pollInterval spaces synchronous terminal and native reads.
	closeTimeout    = 2 * time.Second        // closeTimeout bounds cleanup independently of the canceled handle.
)

// handle serializes its terminal and native observations across the worker and poller.
type handle struct {
	mu             sync.Mutex                     // mu guards mutable turn and observation state.
	cancel         context.CancelFunc             // cancel stops the background observation watcher.
	terminal       terminal                       // terminal addresses the owned tmux pane and socket.
	session        Session                        // session owns profile runtime state for this launch.
	releaseRuntime func() error                   // releaseRuntime cleans up persisted profile state without a session.
	settings       backendSettings                // settings holds decoded tmux options for this launch.
	epoch          uint64                         // epoch identifies the actor ownership epoch for emitted events.
	events         chan<- executionuc.DriverEvent // events receives ordered barrier, progress, and loss events.
	id             string                         // id holds the confirmed native conversation identifier.
	ready          bool                           // ready tracks whether startup readiness has been observed.
	active         Observer                       // active tracks native evidence for the in-flight submission.
	watchStart     chan struct{}                  // watchStart releases the watcher after first turn acceptance.
	watchDone      chan struct{}                  // watchDone closes when the background watcher exits.
	uncertain      bool                           // uncertain marks terminal input awaiting native acknowledgment.
	interruptSent  bool                           // interruptSent records that an interrupt key may have been sent.
	draining       bool                           // draining stops background polling during explicit interruption.
	checkpoint     string                         // checkpoint stores the latest committed observation cursor.
}

// handle implements the execution handle and attach hint contracts.
var (
	_ executionuc.AgentHandle      = (*handle)(nil)
	_ executionuc.AttachableHandle = (*handle)(nil)
)

// AttachHint identifies the pane verified at launch or recovery.
func (h *handle) AttachHint() execution.AttachHint {
	return execution.AttachHint{
		SocketPath: h.terminal.endpoint,
		PaneID:     h.terminal.owned.id,
	}
}

// retainedRuntime names a resource from before spawn through prompt acknowledgment and release.
type retainedRuntime struct {
	Target       string `json:"target"`                  // Target names the owned tmux session target.
	ProfileState []byte `json:"profile_state,omitempty"` // ProfileState holds opaque serialized profile runtime state.
	PaneIdentity string `json:"pane_identity,omitempty"` // PaneIdentity records the creation-time pane identity string.
	SocketPath   string `json:"socket_path,omitempty"`   // SocketPath records the absolute tmux server socket path.
	InputPending bool   `json:"input_pending"`           // InputPending marks input dispatched without committed ack.
}

// newHandle constructs the owner before any process or pane is created.
func newHandle(
	saved launchSnapshot,
	label string,
	releaseRuntime func() error,
	target string,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
) *handle {
	return &handle{
		mu:     sync.Mutex{},
		cancel: nil,
		terminal: terminal{
			bin:             saved.Terminal,
			socket:          saved.Socket,
			name:            target,
			path:            saved.Env[pathEnv],
			label:           label,
			endpoint:        "",
			reservationOnly: false,
			owned:           paneIdentity{},
		},
		session:        nil,
		releaseRuntime: releaseRuntime,
		settings:       saved.Backend,
		epoch:          req.Epoch,
		events:         events,
		id:             req.BackendID,
		ready:          false,
		active:         nil,
		watchStart:     nil,
		watchDone:      nil,
		uncertain:      false,
		interruptSent:  false,
		draining:       false,
		checkpoint:     req.Observation,
	}
}

// authorizeEffect checks the current attempt immediately before a non-journaled write.
func (h *handle) authorizeEffect(ctx context.Context, kind executionuc.DriverEventKind, attemptID int64) error {
	event := executionuc.NewBarrierEvent(kind, h.epoch).ForAttempt(attemptID)
	if err := event.Publish(ctx, h.events); err != nil {
		return err
	}
	return ctx.Err()
}

// runtimeEvent attaches the exact target, opaque profile state, and current input phase to a commit barrier.
func (h *handle) runtimeEvent(kind executionuc.DriverEventKind, attemptID int64) (executionuc.DriverEvent, error) {
	var profileState []byte
	if h.session != nil {
		var err error
		profileState, err = h.session.State()
		if err != nil {
			return executionuc.DriverEvent{}, err
		}
	}
	data, err := json.Marshal(retainedRuntime{
		Target:       h.terminal.name,
		ProfileState: profileState,
		PaneIdentity: h.terminal.owned.match,
		SocketPath:   h.terminal.endpoint,
		InputPending: kind == executionuc.InputSent || kind == executionuc.GuidedInputSent,
	})
	if err != nil {
		return executionuc.DriverEvent{}, err
	}
	ev := executionuc.NewBarrierEvent(kind, h.epoch).ForAttempt(attemptID)
	ev.DriverState.Runtime = mo.Some(string(data))
	return ev, nil
}

// publishRuntime waits until the actor has committed the resource phase.
func (h *handle) publishRuntime(ctx context.Context, kind executionuc.DriverEventKind, attemptID int64) error {
	event, err := h.runtimeEvent(kind, attemptID)
	if err != nil {
		return err
	}
	if commitErr := event.Publish(ctx, h.events); commitErr != nil {
		return commitErr
	}
	return ctx.Err()
}

// ConfirmResume verifies the restored pane acquired the saved native conversation before terminal input.
func (h *handle) ConfirmResume(ctx context.Context, req executionuc.LaunchRequest) (failure error) {
	defer func() { failure = h.captureSubmissionExit(ctx, failure) }()
	if _, err := h.waitReady(ctx); err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, identityTimeout)
	defer cancel()
	for {
		p, err := h.terminal.livePane(limit)
		if err != nil {
			return err
		}
		id, err := h.session.Identity(limit, p.pid)
		if err != nil {
			return err
		}
		if id == req.BackendID && id != "" {
			return h.waitIdle(limit)
		}
		if id != "" {
			return fmt.Errorf("terminal resumed conversation %q instead of %q", id, req.BackendID)
		}
		if waitErr := pause(limit, pollInterval); waitErr != nil {
			return fmt.Errorf("terminal did not identify saved conversation %q: %w", req.BackendID, waitErr)
		}
	}
}

// Close stops the observer and destroys only this handle's resources without typing into its editor.
func (h *handle) Close() error {
	if h.cancel != nil {
		h.cancel()
		<-h.watchDone
	}
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	return errors.Join(h.terminal.close(ctx), h.closeProfileRuntime())
}

// closeProfileRuntime releases the profile's per-launch runtime artifacts through the active session or saved hook.
func (h *handle) closeProfileRuntime() error {
	if h.session != nil {
		return h.session.Close()
	}
	if h.releaseRuntime != nil {
		return h.releaseRuntime()
	}
	return nil
}

// pause waits for the next poll or for ownership or command cancellation.
func pause(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
