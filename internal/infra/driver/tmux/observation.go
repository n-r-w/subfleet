package tmux

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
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
	p, paneErr := h.terminal.readPane(ctx)
	if paneErr == nil {
		if _, err := h.sample(ctx, h.interruptSent, p.dead, h.publishObservation); err != nil {
			return false
		}
		if p.dead {
			paneErr = h.terminal.exitCause(ctx, p)
		}
	}
	if paneErr == nil {
		return ctx.Err() == nil
	}
	if ctx.Err() == nil {
		event := h.lossEvent(ctx, nil, paneErr)
		_ = event.Publish(ctx, h.events)
	}
	return false
}

// lossEvent preserves both native and process evidence with a distinct classification for a confirmed exit.
func (h *handle) lossEvent(ctx context.Context, nativeErr, paneErr error) executionuc.DriverEvent {
	cause := errors.Join(nativeErr, paneErr)
	if _, ok := errors.AsType[paneExitError](cause); ok {
		screen, captureErr := h.terminal.capture(ctx)
		event := executionuc.NewExitEvent(h.epoch, errors.Join(cause, captureErr))
		event.PaneScreen = screen
		return event
	}
	return executionuc.NewObservationLostEvent(h.epoch, cause)
}

// observationSink publishes observations in order or collects them for the actor's explicit stop drain.
type observationSink func(context.Context, []executionuc.DriverEvent) error

// reportedLossError carries an observation failure already included in the observation stream.
type reportedLossError struct {
	cause error // cause combines the observation error and any sink publication error.
}

// Error returns the native and process diagnosis.
func (e reportedLossError) Error() string { return e.cause.Error() }

// Unwrap preserves the observation and process errors.
func (e reportedLossError) Unwrap() error { return e.cause }

// paneReady reports whether the visible terminal editor is currently ready to accept input.
func (h *handle) paneReady(ctx context.Context) (bool, error) {
	screen, err := h.terminal.capture(ctx)
	if err != nil {
		return false, err
	}
	ready, err := h.session.Ready(screen, false)
	if err != nil {
		return false, err
	}
	return ready.Ready, nil
}

// sample publishes one complete observation before advancing its checkpoint or clearing the active turn.
func (h *handle) sample(ctx context.Context, interrupted, paneDead bool, sink observationSink) (bool, error) {
	if h.active == nil {
		return false, nil
	}
	sample, observeErr := h.active.Observe(ctx, interrupted)
	result, settled := sample.Result.Get()
	if observeErr == nil && sample.Idle && !paneDead {
		ready, readyErr := h.paneReady(ctx)
		if readyErr != nil {
			observeErr = readyErr
		} else if !ready {
			sample.Idle = false
			settled = false
		}
	}
	if observeErr != nil {
		// Keep confirmed progress and observation loss together if a cursor cannot be saved.
		_, paneErr := h.terminal.livePane(ctx)
		event := h.lossEvent(ctx, observeErr, paneErr)
		event.ProgressBatch = sample.Progress
		return false, reportedLossError{cause: errors.Join(event.Cause, sink(ctx, []executionuc.DriverEvent{event}))}
	}
	if settled || sample.Checkpoint != h.checkpoint || len(sample.Progress) != 0 {
		event := executionuc.NewBarrierEvent(executionuc.CheckpointSaved, h.epoch)
		batch := sample.Progress
		if settled {
			terminal := execution.Settlement{
				Response:     result.Response,
				Failure:      result.Failure,
				Stopped:      result.Stopped,
				NonResumable: result.NonResumable,
			}
			event = executionuc.NewSettlementEvent(h.epoch, terminal)
			if len(result.Progress) != 0 {
				batch = append(slices.Clone(sample.Progress), result.Progress...)
			}
		}
		event.ProgressBatch = batch
		event.DriverState.Observation = sample.Checkpoint
		if publishErr := sink(ctx, []executionuc.DriverEvent{event}); publishErr != nil {
			return false, publishErr
		}
	}
	h.checkpoint = sample.Checkpoint
	if settled {
		h.active, h.interruptSent = nil, false
	}
	return sample.Idle, nil
}

// publishObservation waits for committed progress before advancing the turn checkpoint in memory.
func (h *handle) publishObservation(ctx context.Context, events []executionuc.DriverEvent) error {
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
