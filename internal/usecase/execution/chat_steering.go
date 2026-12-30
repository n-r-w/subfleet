package execution

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// steeringJob freezes the identity and revisions validated by the single active worker.
type steeringJob struct {
	operationID        string // Admitted correction selected for preflight.
	epoch              int64  // Live handle generation at launch.
	attemptID          int64  // Original ordinary reply at launch.
	editRevision       int64  // Saved body and hold revision at launch.
	capabilityRevision int64  // Effective model and catalog snapshot used for validation.
}

// matches identifies the same saved correction regardless of subsequent capability publications.
func (j steeringJob) matches(r ManagedRecord, c chat.Correction) bool {
	return c.ID == j.operationID && r.State.Epoch == j.epoch && r.State.Version.AttemptID == j.attemptID &&
		c.AttemptID == j.attemptID && c.EditRevision == j.editRevision
}

// startSteering preflights the selected revision without advancing the native write fence.
func (a *chatActor) startSteering(ctx context.Context, head chat.Correction) {
	r, h := a.record, a.handle
	a.steering = steeringJob{
		operationID:        head.ID,
		epoch:              r.State.Epoch,
		attemptID:          head.AttemptID,
		editRevision:       head.EditRevision,
		capabilityRevision: r.State.Controls.Capabilities.Revision,
	}
	head.CapabilityRevision = a.steering.capabilityRevision
	a.busy = true
	go func() {
		a.jobs <- chatJob{
			model:    "",
			compact:  "",
			action:   head.ID,
			attempt:  0,
			settings: 0,
			handle:   nil,
			err:      a.runSteering(ctx, r, h, head),
		}
	}()
}

// runSteering validates the frozen body and delegates to the provider only on a live supported target.
func (a *chatActor) runSteering(ctx context.Context, r ManagedRecord, h AgentHandle, correction chat.Correction) error {
	if _, err := a.manager.chatCheckout(ctx, r); err != nil {
		return RefusalError{Cause: err}
	}
	if err := correction.Validate(r.State); err != nil {
		return RefusalError{Cause: err}
	}
	steer, supported := h.(ManagedSteerer)
	if !supported || !r.State.CanSteer() {
		return RefusalError{Cause: chat.ErrUnavailable}
	}
	images, err := a.loadImages(ctx, correction.Images)
	if err != nil {
		return RefusalError{Cause: err}
	}
	return steer.Steer(ctx, correction.Action, images)
}

// grantSteering authorizes one native effect only for the current unheld head and the running job.
func (a *chatActor) grantSteering(r ManagedRecord, event DriverEvent) (ManagedChange, error) {
	head, ok := r.HeadCorrection.Get()
	job := a.steering
	if !ok || event.ItemID != job.operationID || event.AttemptID != job.attemptID || !job.matches(r, head) ||
		!head.CanPreflight(
			r.State,
		) || !r.State.CanSteer() || job.capabilityRevision != r.State.Controls.Capabilities.Revision {
		return ManagedChange{}, ErrStaleHandle
	}
	c := change(r)
	c.AuthorizeCorrection = head.ID
	head.WriteAuthorized = true
	c.Record.HeadCorrection = mo.Some(head)
	return c, nil
}

// refreshSteering cancels a stale ungranted preflight without interrupting an authorized write.
func (a *chatActor) refreshSteering(ctx context.Context) {
	job := a.steering
	if job.operationID == "" || a.cancelWork == nil {
		return
	}
	if err := a.applyTarget(ctx, mo.Some(job.operationID), observeChat); err != nil {
		return
	}
	// The job may still be using the native slot after its correction leaves the admitted head.
	if a.record.TargetCorrection.OrEmpty().WriteAuthorized {
		return
	}
	head, ok := a.record.HeadCorrection.Get()
	if !ok || !job.matches(a.record, head) || !head.CanPreflight(a.record.State) ||
		job.capabilityRevision != a.record.State.Controls.Capabilities.Revision {
		a.cancelWork()
		a.cancelWork = nil
	}
}

// settleSteeringJob refuses a failed current preflight, leaving possible writes to ordered native evidence.
func (a *chatActor) settleSteeringJob(ctx context.Context, job steeringJob, err error) {
	if err == nil {
		return
	}
	_ = a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
		head, ok := r.HeadCorrection.Get()
		if !ok || !job.matches(r, head) || !head.CanPreflight(r.State) ||
			job.capabilityRevision != r.State.Controls.Capabilities.Revision {
			return ManagedChange{}, nil
		}
		c := finishAction(r, chat.Failed, err.Error())
		c.PlaceCorrections = len(a.openBlocks) == 0
		return c, nil
	})
}
