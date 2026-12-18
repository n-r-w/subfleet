package tmux

import (
	"context"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// prepareFollowUp settles or interrupts the previous turn before accepting a new prompt.
func (h *handle) prepareFollowUp(ctx context.Context, attemptID int64) error {
	ctx, cancel := context.WithTimeout(ctx, followUpTimeout)
	defer cancel()
	intent := executionuc.NewBarrierEvent(executionuc.InterruptIntent, h.epoch).ForAttempt(attemptID)
	if err := h.interruptActive(ctx, h.publishObservation, intent); err != nil {
		return err
	}
	return h.waitIdle(ctx)
}

// Interrupt drains attributable observations while the actor fences new input.
func (h *handle) Interrupt(ctx context.Context) ([]executionuc.DriverEvent, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.draining = true
	if h.uncertain {
		return nil, errors.New("cannot interrupt a pane with unconfirmed terminal input")
	}
	var events []executionuc.DriverEvent
	collect := func(ctx context.Context, sample []executionuc.DriverEvent) error {
		events = append(events, sample...)
		return ctx.Err()
	}
	intent := executionuc.NewBarrierEvent(executionuc.StopInterruptIntent, h.epoch)
	if err := h.interruptActive(ctx, collect, intent); err != nil {
		if _, reported := errors.AsType[reportedLossError](err); !reported && ctx.Err() == nil {
			_, paneErr := h.terminal.livePane(ctx)
			event := h.lossEvent(ctx, err, paneErr)
			events = append(events, event)
			return events, event.Cause
		}
		return events, err
	}
	return events, nil
}

// interruptActive drains a natural result first, then waits for idle evidence after sending an interrupt key.
func (h *handle) interruptActive(ctx context.Context, sink observationSink, intent executionuc.DriverEvent) error {
	if !h.interruptSent {
		if _, err := h.sample(ctx, false, false, sink); err != nil || h.active == nil {
			return err
		}
		if err := h.sendInterrupt(ctx, intent); err != nil {
			return err
		}
	}
	if h.active == nil {
		return nil
	}
	for {
		idle, sampleErr := h.sample(ctx, true, false, sink)
		if sampleErr != nil {
			return sampleErr
		}
		if h.active == nil {
			return nil
		}
		if _, err := h.terminal.livePane(ctx); err != nil {
			return err
		}
		if idle {
			if _, err := h.waitReady(ctx); err != nil {
				return err
			}
			event := executionuc.NewSettlementEvent(h.epoch, execution.Settlement{
				Response:     "",
				Failure:      nil,
				Stopped:      true,
				NonResumable: false,
			})
			if err := sink(ctx, []executionuc.DriverEvent{event}); err != nil {
				return err
			}
			h.active, h.interruptSent = nil, false
			return nil
		}
		if err := pause(ctx, pollInterval); err != nil {
			return fmt.Errorf("terminal interruption did not reach native idle: %w", err)
		}
	}
}

// sendInterrupt persists turn ownership before sending an interrupt key whose delivery could be uncertain.
func (h *handle) sendInterrupt(ctx context.Context, intent executionuc.DriverEvent) error {
	key := h.session.InterruptKey()
	if key == "" {
		return errors.New("terminal profile returned an empty interrupt key")
	}
	if _, err := h.terminal.livePane(ctx); err != nil {
		return err
	}
	if err := intent.Publish(ctx, h.events); err != nil {
		return err
	}
	// Once attempted, a canceled command cannot prove that the interrupt key did not reach the pane.
	h.interruptSent = true
	return h.terminal.key(ctx, key)
}

// waitIdle confirms the identified conversation and terminal editor are idle before adding a follow-up.
func (h *handle) waitIdle(ctx context.Context) error {
	for {
		if _, err := h.terminal.livePane(ctx); err != nil {
			return err
		}
		idle, err := h.session.Idle(ctx, h.id)
		if err != nil {
			return err
		}
		if idle {
			ready, readyErr := h.paneReady(ctx)
			if readyErr != nil || ready {
				return readyErr
			}
		}
		if waitErr := pause(ctx, pollInterval); waitErr != nil {
			return fmt.Errorf("conversation %q did not become idle before terminal input: %w", h.id, waitErr)
		}
	}
}
