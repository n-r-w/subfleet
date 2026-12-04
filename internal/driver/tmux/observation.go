package tmux

import (
	"context"
	"errors"
	"time"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// startWatcher gives the observer the handle lifetime but gates it on the first committed acceptance.
func (h *handle) startWatcher(ctx context.Context) {
	ctx, h.cancel = context.WithCancel(ctx)
	h.watchStart, h.watchDone = make(chan struct{}), make(chan struct{})
	go h.watch(ctx, h.watchStart, h.watchDone)
}

// watch proceeds independently of MCP wait, serialized with terminal commands.
func (h *handle) watch(ctx context.Context, start <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	select {
	case <-start:
	case <-ctx.Done():
		return
	}
	const interval = 250 * time.Millisecond
	ticks := time.NewTicker(interval)
	defer ticks.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
			if !h.pollHandle(ctx) {
				return
			}
		}
	}
}

// pollHandle observes the old conversation before classifying process loss.
func (h *handle) pollHandle(ctx context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil || h.draining || h.uncertain {
		return false
	}
	_, err := h.sample(ctx, h.interruptSent, h.publishObservation)
	_, paneErr := h.terminal.livePane(ctx)
	if ctx.Err() != nil {
		return false
	}
	if err != nil || paneErr != nil {
		event := h.lossEvent(ctx, err, paneErr)
		_ = event.Publish(ctx, h.events)
		return false
	}
	return true
}

// lossEvent preserves both native and process evidence with a distinct classification for a confirmed exit.
func (h *handle) lossEvent(ctx context.Context, nativeErr, paneErr error) session.DriverEvent {
	cause := errors.Join(nativeErr, paneErr)
	if _, ok := errors.AsType[paneExitError](cause); ok {
		screen, captureErr := h.terminal.capture(ctx)
		event := session.NewExitEvent(h.epoch, errors.Join(cause, captureErr))
		event.PaneScreen = screen
		return event
	}
	return session.NewObservationLostEvent(h.epoch, cause)
}

// observationSink publishes observations in order or collects them for the actor's explicit stop drain.
type observationSink func(context.Context, []session.DriverEvent) error

// sample converts one native observation to ordered events before clearing the active turn.
func (h *handle) sample(ctx context.Context, interrupted bool, sink observationSink) (bool, error) {
	if h.active == nil {
		return false, nil
	}
	sample, observeErr := h.active.Observe(ctx, interrupted)
	result, settled := sample.Result.Get()
	events := make([]session.DriverEvent, 0, len(sample.Progress)+1)
	for _, progress := range sample.Progress {
		events = append(events, session.NewOutputEvent(h.epoch, progress))
	}
	if observeErr != nil {
		// Confirmed transcript progress remains evidence even when status can no longer be sampled.
		return false, errors.Join(observeErr, sink(ctx, events))
	}
	if settled {
		terminal := session.Settlement{Response: result.Response, Failure: result.Failure, Stopped: result.Stopped}
		events = append(events, session.NewSettlementEvent(h.epoch, terminal))
	}
	if sample.Checkpoint != h.checkpoint {
		if len(events) == 0 {
			events = append(events, session.NewBarrierEvent(session.CheckpointSaved, h.epoch))
		}
		events[len(events)-1].DriverState.Observation = sample.Checkpoint
	}
	if publishErr := sink(ctx, events); publishErr != nil {
		return false, publishErr
	}
	h.checkpoint = sample.Checkpoint
	if settled {
		h.active, h.interruptSent = nil, false
	}
	return sample.Idle, nil
}

// publishObservation waits for committed progress before advancing the turn checkpoint in memory.
func (h *handle) publishObservation(ctx context.Context, events []session.DriverEvent) error {
	for i := range events {
		event := &events[i]
		if event.Ack == nil {
			event.Ack = make(chan error, 1)
		}
		if err := event.Publish(ctx, h.events); err != nil {
			return err
		}
	}
	return nil
}
