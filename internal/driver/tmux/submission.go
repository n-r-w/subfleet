package tmux

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// Submit accepts only a native transcript acknowledgment beyond the pre-input boundary.
func (h *handle) Submit(ctx context.Context, prompt string, followUp bool) (failure error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	defer func() { failure = h.captureSubmissionExit(ctx, failure) }()
	if err := h.profile.ValidatePrompt(prompt); err != nil {
		return session.RefusalError{Cause: err}
	}
	if followUp {
		if err := h.prepareFollowUp(ctx); err != nil {
			return err
		}
	}
	if h.id == "" {
		if jitter := seconds(h.settings.PromptJitter); jitter > 0 {
			//nolint:gosec // Prompt jitter does not require unpredictable randomness.
			if waitErr := pause(ctx, rand.N(jitter)); waitErr != nil {
				return waitErr
			}
		}
	}
	p, err := h.waitReady(ctx)
	if err != nil {
		return err
	}
	id, err := h.profile.Identity(ctx, h.settings.DataDir, p.pid)
	if err != nil {
		return err
	}
	if h.id != "" && id != h.id {
		return fmt.Errorf("pane no longer identifies conversation %q (observed %q)", h.id, id)
	}
	observer, err := h.profile.Begin(ctx, ObservationContext{
		DataDir:        h.settings.DataDir,
		ConversationID: id,
		LogPath:        h.log,
	}, h.checkpoint)
	if err != nil {
		return err
	}
	if intentErr := h.publishRuntime(ctx, session.InputSent, true); intentErr != nil {
		return intentErr
	}
	h.uncertain = true
	if submitErr := h.terminal.submit(ctx, prompt); submitErr != nil {
		return submitErr
	}
	id, checkpoint, err := h.awaitInput(ctx, observer, id)
	if err != nil {
		return err
	}
	return h.acceptInput(ctx, observer, id, checkpoint)
}

// waitReady verifies both startup evidence and a usable native prompt before typing.
func (h *handle) waitReady(ctx context.Context) (pane, error) {
	ctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	log := h.log
	if h.ready {
		log = ""
	}
	var waiting string
	for {
		p, err := h.terminal.livePane(ctx)
		if err != nil {
			if waiting != "" {
				return pane{}, fmt.Errorf("%w (%s)", err, waiting)
			}
			return pane{}, err
		}
		screen, err := h.terminal.capture(ctx)
		if err != nil {
			return pane{}, err
		}
		ready, err := h.profile.Ready(screen, log)
		if err != nil {
			return pane{}, err
		}
		if ready.Ready {
			h.ready = true
			return p, nil
		}
		waiting = ready.WaitingFor
		if waitErr := pause(ctx, pollInterval); waitErr != nil {
			return pane{}, fmt.Errorf("terminal did not become ready (%s): %w", waiting, waitErr)
		}
	}
}

// awaitInput waits for a complete explicit record and discovers new identity from only this pane.
func (h *handle) awaitInput(ctx context.Context, observer Observer, id string) (nativeID, saved string, cause error) {
	ctx, cancel := context.WithTimeout(ctx, seconds(h.settings.AcknowledgmentTimeout))
	defer cancel()
	for {
		if id != "" {
			checkpoint, err := observer.Acknowledge(ctx, id)
			if err != nil || checkpoint != "" {
				return id, checkpoint, err
			}
		}
		p, err := h.terminal.livePane(ctx)
		if err != nil {
			if p.dead && id != "" {
				checkpoint, ackErr := observer.Acknowledge(ctx, id)
				if ackErr == nil && checkpoint != "" {
					return id, checkpoint, nil
				}
				err = errors.Join(err, ackErr)
			}
			return "", "", err
		}
		if id == "" {
			id, err = h.profile.Identity(ctx, h.settings.DataDir, p.pid)
			if err != nil {
				return "", "", err
			}
			if id != "" {
				continue
			}
		}
		if waitErr := pause(ctx, pollInterval); waitErr != nil {
			return "", "", fmt.Errorf(
				"no %s input acknowledgment for conversation %q: %w",
				h.diagnosticLabel(),
				id,
				waitErr,
			)
		}
	}
}

// diagnosticLabel returns the configured profile display label or the generic terminal fallback.
func (h *handle) diagnosticLabel() string {
	if h.terminal.label != "" {
		return h.terminal.label
	}
	return defaultProfileLabel
}

// captureSubmissionExit keeps an available dead pane snapshot separate from the failure text.
func (h *handle) captureSubmissionExit(ctx context.Context, cause error) error {
	if _, ok := errors.AsType[paneExitError](cause); !ok {
		return cause
	}
	screen, err := h.terminal.capture(context.WithoutCancel(ctx))
	return session.SubmissionExitError{
		Cause:      errors.Join(cause, err),
		PaneScreen: screen,
	}
}

// acceptInput transfers ownership only after identity, checkpoint and cleared intent commit together.
func (h *handle) acceptInput(ctx context.Context, observer Observer, id, checkpoint string) error {
	event, err := h.runtimeEvent(session.TurnAccepted, false)
	if err != nil {
		return err
	}
	event.BackendID = mo.Some(id)
	event.DriverState.Observation = checkpoint
	if commitErr := event.Publish(ctx, h.events); commitErr != nil {
		return commitErr
	}
	h.id, h.checkpoint, h.active, h.uncertain = id, checkpoint, observer, false
	if h.watchStart != nil {
		close(h.watchStart)
		h.watchStart = nil
	}
	return nil
}

// seconds converts validated profile timing to the daemon's clock unit.
func seconds(value float64) time.Duration { return time.Duration(value * float64(time.Second)) }
