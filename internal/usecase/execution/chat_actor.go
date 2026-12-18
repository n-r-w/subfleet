package execution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

type chatActor struct {
	manager     *Service
	id          string
	epoch       int64
	proof       ManagedProof
	events      chan DriverEvent
	input, done chan struct{}
	record      ManagedRecord
	handle      AgentHandle
	fault       error
	jobs        chan chatJob
	busy        bool
}

type chatJob struct {
	handle AgentHandle
	err    error
}

// apply reads current tool evidence in the same writer decision as the
// transition. Signal readers only after commit, never from a driver goroutine.
func (a *chatActor) apply(ctx context.Context, decide ChatDecision) error {
	var committed bool
	var committedRecord ManagedRecord
	_, _, err := a.manager.managed.services.Store.ChangeChat(
		ctx,
		a.id,
		mo.None[chat.Intent](),
		func(r ManagedRecord) (ManagedChange, error) {
			if r.State.Epoch != a.epoch {
				return ManagedChange{}, ErrStaleHandle
			}
			a.record = r
			c, e := decide(r)
			if e == nil && c.Record.State.ID != "" {
				committed = true
				committedRecord = c.Record
				committedRecord.State.Version.Revision++
			}
			return c, e
		},
	)
	if err != nil && !errors.Is(err, ErrStaleHandle) && !errors.Is(err, errRetryDenied) {
		a.storageFault(ctx, err)
	}
	if err == nil && committed {
		a.record = committedRecord
		a.manager.live.ExecutionCommitted(a.id)
	}
	return err
}

func observeChat(ManagedRecord) (ManagedChange, error) { return ManagedChange{}, nil }

func (a *chatActor) run(ctx context.Context) {
	if err := a.apply(ctx, observeChat); err != nil {
		a.proof.Retire()
		return
	}
	lifetime, cancel := context.WithCancel(ctx)
	wake, release := a.manager.managed.services.Signals.SubscribeHistory(a.id)
	defer release()
	a.busy = true
	go func(r ManagedRecord) {
		h, err := a.open(lifetime, r)
		a.jobs <- chatJob{
			handle: h,
			err:    err,
		}
	}(a.record)
	defer func() { cancel(); a.release(ctx) }()
	const readinessTimeout = 60 * time.Second
	timer := time.NewTimer(readinessTimeout)
	defer timer.Stop()
	listing := a.proof.Ready
	for a.fault == nil && a.record.State.Status != chat.Failed {
		if err := a.checkReady(ctx, listing); err != nil {
			return
		}
		var input <-chan struct{}
		if !a.busy {
			input = a.input
		}
		select {
		case <-a.manager.shutdown:
			_ = a.apply(ctx, shutdownChat)
			return
		case <-a.deadline(timer):
			if a.expire(ctx) {
				return
			}
		case <-listing:
			listing = nil
		case <-input:
			a.dispatch(lifetime)
		case job := <-a.jobs:
			a.finishJob(ctx, job)
		case <-wake:
			a.observeEvidence(ctx)
		case event := <-a.events:
			a.respond(ctx, event)
		}
	}
}

func (a *chatActor) checkReady(ctx context.Context, listing <-chan struct{}) error {
	if a.busy || listing != nil || a.record.State.Status != chat.Starting {
		return nil
	}
	if err := a.apply(ctx, readyChat); err != nil {
		return err
	}
	if a.record.State.Status == chat.Working {
		a.input <- struct{}{}
	}
	return nil
}

func (a *chatActor) observeEvidence(ctx context.Context) {
	if a.record.State.Status == chat.Working && a.record.State.Delivery == execution.Dispatching {
		_ = a.apply(ctx, evidenceChat)
	}
}

func (a *chatActor) respond(ctx context.Context, event DriverEvent) {
	err := a.event(ctx, event)
	if event.Ack != nil {
		event.Ack <- err
	}
}

func (a *chatActor) dispatch(ctx context.Context) {
	if err := a.apply(ctx, observeChat); err != nil {
		return
	}
	if a.record.State.Status != chat.Working || a.record.State.Delivery != execution.Preparing {
		return
	}
	a.busy = true
	go func(r ManagedRecord, h AgentHandle) {
		a.jobs <- chatJob{
			handle: nil,
			err:    a.submit(ctx, r, h),
		}
	}(a.record, a.handle)
}

func (a *chatActor) finishJob(ctx context.Context, job chatJob) {
	a.busy = false
	if job.handle != nil {
		a.handle = job.handle
	}
	if job.err != nil {
		a.fail(ctx, job.err, false)
	}
}

func (a *chatActor) release(ctx context.Context) {
	a.proof.Retire()
	if a.busy {
		if last := <-a.jobs; last.handle != nil {
			a.handle = last.handle
		}
	}
	if a.handle == nil {
		return
	}
	if err := a.handle.Close(); err != nil {
		slog.ErrorContext(ctx, "close managed handle", "task", a.id, "error", err)
		if a.fault == nil {
			a.fail(ctx, err, true)
		}
	}
}

func shutdownChat(r ManagedRecord) (ManagedChange, error) {
	if r.State.Status == chat.Ready {
		return releaseChat(r), nil
	}
	if r.State.Status == chat.Starting || r.State.Delivery == execution.Preparing {
		c := change(r)
		c.Revoke = true
		return c, nil
	}
	return failChat(r, errClosing, false), nil
}

func (a *chatActor) deadline(timer *time.Timer) <-chan time.Time {
	if a.record.State.Status == chat.Starting {
		return timer.C
	}
	timer.Stop()
	if a.record.State.Status != chat.Ready || a.record.Settings.IdleTTLSeconds <= 0 {
		return nil
	}
	timer.Reset(time.Duration(a.record.Settings.IdleTTLSeconds) * time.Second)
	return timer.C
}

func (a *chatActor) expire(ctx context.Context) bool {
	if a.record.State.Status == chat.Starting {
		a.fail(ctx, errors.New("managed session or bound tool listing did not become ready"), false)
		return true
	}
	return a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
		if r.State.Status != chat.Ready {
			return ManagedChange{}, ErrStaleHandle
		}
		return releaseChat(r), nil
	}) == nil
}

func readyChat(r ManagedRecord) (ManagedChange, error) {
	c := change(r)
	c.Record.State.Status = chat.Ready
	if r.State.Delivery == execution.Preparing {
		c.Record.State.Status = chat.Working
	}
	c.FinishOpen = chat.Done
	return c, nil
}

func (a *chatActor) fail(ctx context.Context, cause error, blocked bool) {
	_ = a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) { return failChat(r, cause, blocked), nil })
}

const managedInstructions = "Use the bound Subfleet tools for permitted work. " +
	"Use init to discover grants and the managed token; " +
	"use workflow_find and workflow_inspect to restore active guidance.\n"

func (a *chatActor) guidance(ctx context.Context) (string, error) {
	guidance, err := a.manager.managed.services.Workflows.ManagedGuidance(ctx, a.id)
	if err != nil {
		return "", err
	}
	return managedInstructions + guidance, nil
}

func (a *chatActor) open(ctx context.Context, r ManagedRecord) (AgentHandle, error) {
	d := a.manager.managed.drivers[r.Settings.Backend.Driver]
	if d == nil {
		return nil, fmt.Errorf("managed launch is not supported for backend %q", r.Settings.Choice.Backend)
	}
	physical, err := a.manager.dirs.ResolveWorkingDirectory(r.CWD)
	if err != nil {
		return nil, err
	}
	if physical != r.CWD {
		return nil, errors.New("saved workspace target changed")
	}
	guidance, err := a.guidance(ctx)
	if err != nil {
		return nil, err
	}
	prepared, err := prepareManaged(ctx, d, r)
	if err != nil {
		return nil, err
	}
	if a.epoch <= 0 {
		return nil, ErrStaleHandle
	}
	req := LaunchRequest{
		ID:          a.id,
		PhysicalCWD: physical,
		Agent:       "",
		Depth:       0,
		Epoch:       uint64(a.epoch),
		AttemptID:   r.State.Version.AttemptID,
		BackendID:   r.NativeID,
		Observation: "",
	}
	if bindErr := NewLaunchBoundEvent(req.Epoch, prepared).Publish(ctx, a.events); bindErr != nil {
		return nil, bindErr
	}
	h, err := d.OpenManaged(ctx, prepared, ManagedOpen{
		Request:     req,
		Proof:       a.proof.Proof,
		ListedTools: a.proof.ListedTools,
		Guidance:    openGuidance(r.Settings, guidance),
		DaemonURL:   a.manager.managed.services.DaemonURL,
	}, a.events)
	if err == nil && h == nil {
		return nil, errors.New("driver returned no managed session")
	}
	if err == nil && r.NativeID != "" {
		err = h.ConfirmResume(ctx, req)
	}
	return h, err
}

func openGuidance(settings ManagedSettings, guidance string) string {
	if instructions := settings.Choice.Instructions; instructions != "" {
		return instructions + "\n\n" + guidance
	}
	return guidance
}

func prepareManaged(ctx context.Context, d ManagedDriver, r ManagedRecord) (PreparedLaunch, error) {
	if r.Prepared.HandlerID != "" {
		if err := d.ValidateSaved(r.Prepared); err != nil {
			return PreparedLaunch{}, err
		}
	}
	switch {
	case r.NativeID != "":
		return d.PrepareResume(ctx, r.Prepared, r.CWD)
	case r.State.Delivery != "" && r.State.Delivery != execution.Preparing:
		return PreparedLaunch{}, errors.New(noContinuation)
	case r.Prepared.HandlerID == "":
		return d.PrepareManaged(ctx, r.Settings, r.CWD)
	default:
		return r.Prepared, nil
	}
}

func (a *chatActor) submit(ctx context.Context, r ManagedRecord, h AgentHandle) error {
	guidance, err := a.guidance(ctx)
	if err != nil {
		return err
	}
	return h.Submit(ctx, Input{
		AttemptID: r.State.Version.AttemptID,
		Text:      r.Prompt,
		Context:   guidance,
	}, false)
}
