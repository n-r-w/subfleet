package tmux

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	startupTimeout  = 30 * time.Second       // startupTimeout bounds native screen initialization.
	identityTimeout = 10 * time.Second       // identityTimeout bounds lock discovery for a resumed conversation.
	followUpTimeout = 5 * time.Second        // followUpTimeout bounds interruption before warm input.
	pollInterval    = 100 * time.Millisecond // pollInterval spaces synchronous terminal and native reads.
	closeTimeout    = 2 * time.Second        // closeTimeout bounds cleanup independently of the canceled handle.
)

// handle serializes its terminal and native observations across the worker and poller.
type handle struct {
	mu            sync.Mutex
	cancel        context.CancelFunc
	terminal      terminal
	profile       Profile
	settings      backendSettings
	log           string
	epoch         uint64
	events        chan<- session.DriverEvent
	id            string
	ready         bool
	active        Observer
	watchStart    chan struct{}
	watchDone     chan struct{}
	uncertain     bool
	interruptSent bool
	draining      bool
	checkpoint    string
}

var (
	_ session.AgentHandle      = (*handle)(nil)
	_ session.AttachableHandle = (*handle)(nil)
)

// AttachHint identifies the pane verified at launch or recovery.
func (h *handle) AttachHint() state.AttachHint {
	return state.AttachHint{
		SocketPath: h.terminal.endpoint,
		PaneID:     h.terminal.owned.id,
	}
}

// retainedRuntime names a resource from before spawn through prompt acknowledgment and release.
type retainedRuntime struct {
	Target       string `json:"target"`
	LogPath      string `json:"log_path"`
	PaneIdentity string `json:"pane_identity,omitempty"`
	SocketPath   string `json:"socket_path,omitempty"`
	InputPending bool   `json:"input_pending"`
}

// newHandle constructs the owner before any process or pane is created.
func newHandle(
	saved launchSnapshot, label string, profile Profile, target, log string,
	req session.LaunchRequest, events chan<- session.DriverEvent,
) *handle {
	return &handle{
		mu:     sync.Mutex{},
		cancel: nil,
		terminal: terminal{
			bin:      saved.Terminal,
			socket:   saved.Socket,
			name:     target,
			path:     saved.Env[pathEnv],
			label:    label,
			endpoint: "",
			owned:    paneIdentity{},
			group:    0,
		},
		profile:       profile,
		settings:      saved.Backend,
		log:           log,
		epoch:         req.Epoch,
		events:        events,
		id:            req.BackendID,
		ready:         false,
		active:        nil,
		watchStart:    nil,
		watchDone:     nil,
		uncertain:     false,
		interruptSent: false,
		draining:      false,
		checkpoint:    req.Observation,
	}
}

// runtimeEvent attaches the exact target and current input phase to a commit barrier.
func (h *handle) runtimeEvent(kind session.DriverEventKind, pending bool) (session.DriverEvent, error) {
	data, err := json.Marshal(retainedRuntime{
		Target:       h.terminal.name,
		LogPath:      h.log,
		PaneIdentity: h.terminal.owned.match,
		SocketPath:   h.terminal.endpoint,
		InputPending: pending,
	})
	if err != nil {
		return session.DriverEvent{}, err
	}
	ev := session.NewBarrierEvent(kind, h.epoch)
	ev.DriverState.Runtime = mo.Some(string(data))
	return ev, nil
}

// publishRuntime waits until the actor has committed the resource phase.
func (h *handle) publishRuntime(ctx context.Context, kind session.DriverEventKind, pending bool) error {
	event, err := h.runtimeEvent(kind, pending)
	if err != nil {
		return err
	}
	return event.Publish(ctx, h.events)
}

// ConfirmResume verifies the restored pane acquired the saved native conversation before terminal input.
func (h *handle) ConfirmResume(ctx context.Context, req session.LaunchRequest) (failure error) {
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
		id, err := h.profile.Identity(limit, h.settings.DataDir, p.pid)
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
	return errors.Join(h.terminal.close(ctx), removeLaunchLog(h.log))
}

// removeLaunchLog removes the per-launch terminal log after diagnostics have been collected.
func removeLaunchLog(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove terminal launch log: %w", err)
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
