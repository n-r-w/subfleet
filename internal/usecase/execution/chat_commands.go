package execution

import (
	"context"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// capabilitiesField identifies the capability snapshot in command conflicts.
const capabilitiesField = "capabilities"

// rejected returns a conflict error carrying the current state and offending field.
func rejected(v chat.State, field string, cause error) (ManagedChange, error) {
	return ManagedChange{}, workbench.ConflictError{
		Cause:   cause,
		Field:   field,
		Current: mo.Some(v),
	}
}

// requiresActor reports whether a command requires a live actor matching the durable epoch.
func requiresActor(kind, status string) bool {
	switch kind {
	case chat.Edit, chat.CancelEdit, chat.Withdraw, chat.Pause:
		return false
	case chat.Send, chat.Resume, chat.Settings, chat.Workflow, chat.Compact:
		return status != chat.Released
	default:
		return true
	}
}

// admit validates a managed chat command against faults, actor liveness, images, and lifecycle state.
func (m *managedRuntime) admit(
	r ManagedRecord,
	a *chatActor,
	i chat.Intent,
	req chat.Request,
	proof *ManagedProof,
) (ManagedChange, error) {
	if state, ok := m.services.Signals.ChatFaults()[r.State.ID].Overlay(r.State); ok {
		return rejected(state, "task", errors.New(state.Diagnostic))
	}
	v := r.State
	if i.Kind == chat.Send && !v.CanSend() {
		return ManagedChange{}, unavailable(v)
	}
	if requiresActor(i.Kind, v.Status) && (a == nil || a.epoch != v.Epoch) {
		return ManagedChange{}, unavailable(v)
	}
	switch i.Kind {
	case chat.SteerHold, chat.SteerSave, chat.SteerCancel, chat.SteerWithdraw:
		return mutateCorrection(r, i.Kind, req)
	}
	images, err := v.ResolveImages(i.Kind, req)
	if err != nil {
		return rejected(v, "images", err)
	}
	c, err := m.admitControl(r, i, req, images)
	if err == nil && v.Status == chat.Released && (c.Record.State.InFlight() || c.Record.State.Compaction.IsSome()) {
		c, *proof = m.openChat(c)
	}
	return c, err
}

// admitControl routes validated non-open chat intents to their state-transition helpers.
func (m *managedRuntime) admitControl(
	r ManagedRecord,
	i chat.Intent,
	req chat.Request,
	images []chat.Image,
) (ManagedChange, error) {
	if !r.State.BindPrompt(i.Kind, &req) {
		return rejected(r.State, "binding", chat.ErrStalePrompt)
	}
	switch i.Kind {
	case chat.Send:
		msg := r.State.NewMessage(req.Text, images)
		started := begin(r, []chat.Message{msg}, false)
		if r.State.Status == chat.Starting {
			started.State.Status = chat.Starting
		}
		return change(started), nil
	case chat.Queue, chat.Withdraw, chat.Edit, chat.CancelEdit, chat.Pause, chat.Resume:
		return queueCommand(r, i, req, images)
	case chat.Settings:
		if !r.State.Select(req) {
			return rejected(r.State, "settings", errors.New("stale or unsupported model and thinking selection"))
		}
		c := change(r)
		c.SaveDefault = m.rememberedDefaultUpdate(r, req.Choice)
		return c, nil
	case chat.Compact:
		if !r.State.Current(req) || !r.State.CanCompact() {
			return rejected(r.State, capabilitiesField, chat.ErrUnavailable)
		}
		r.State.Compaction = mo.Some(i.ID)
		return change(r), nil
	case chat.Native, chat.Steer:
		return admitAction(r, i, req, images)
	case chat.Workflow:
		return m.selectWorkflow(r, req)
	default:
		return ManagedChange{}, unavailable(r.State)
	}
}

// selectWorkflow attaches a new workflow run or confirms replacement of the active run.
func (m *managedRuntime) selectWorkflow(r ManagedRecord, req chat.Request) (ManagedChange, error) {
	if !r.State.CanSelectWorkflow() {
		return ManagedChange{}, unavailable(r.State)
	}
	def, err := m.services.Catalog.ManagedDefinition(req.Workflow, req.CatalogRevision)
	if err != nil {
		return rejected(r.State, "workflow", err)
	}
	c := change(r)
	prior, ok := r.Run.Get()
	if ok {
		if prior.ID != req.RunID || prior.Revision != req.Revision {
			return rejected(
				r.State,
				"workflow",
				fmt.Errorf(
					"confirm replacement of active workflow %s (%s revision %d)",
					prior.Definition.ID,
					prior.ID,
					prior.Revision,
				),
			)
		}
		next, replaceErr := prior.Replace(def, mo.None[string]())
		if replaceErr != nil {
			return rejected(r.State, "workflow", replaceErr)
		}
		c.Workflow = mo.Some(next)
		c.Record.Run = mo.Some(prior)
	} else {
		if req.RunID != "" || req.Revision != 0 {
			return rejected(r.State, "workflow", workflow.ErrRunUnavailable)
		}
		c.Workflow = mo.Some(m.services.Workflows.PrepareWorkflow(def))
	}
	return c, nil
}

// begin advances the record into a new Preparing turn and freezes any pending settings override.
func begin(r ManagedRecord, msg []chat.Message, queued bool) ManagedRecord {
	v := &r.State
	v.Status = chat.Working
	v.Version.AttemptID++
	v.Delivery = execution.Preparing
	v.ClosedToCorrections = false
	v.Outcome = mo.None[execution.Outcome]()
	v.StoppedBy = mo.None[string]()
	v.Diagnostic = ""
	r.Messages = msg
	r.Queued = queued
	// Readback during reapplication is not proof that this turn used the override.
	if v.Controls.Pending() {
		v.Controls.UsedRevision = 0
	}
	r.Selection = NextSettings{
		Choice:   v.Controls.Desired,
		Revision: v.Controls.SettingsRevision,
	}
	r.Evidence = false
	return r
}

// wake signals the actor loop without blocking if a wake-up is already pending.
func (a *chatActor) wake() {
	select {
	case a.input <- struct{}{}:
	default:
	}
}

// abandonAction closes the standalone command slot on session loss; the writer expires corrections separately.
func abandonAction(c *ManagedChange) {
	if c.Record.State.Active.OrEmpty().Kind == chat.Native {
		c.ActionResult = chat.Uncertain
		c.ActionError = "lost session before native delivery was confirmed"
	}
	c.Record.State.Active = mo.None[chat.Action]()
	c.Record.HeadCorrection = mo.None[chat.Correction]()
}

// finishAction clears the active action with its disposition and emits TurnSteered on delivered steers.
func finishAction(r ManagedRecord, disposition, diagnostic string) ManagedChange {
	c := change(r)
	action := r.State.Active.OrEmpty()
	c.Record.State.Active = mo.None[chat.Action]()
	c.ActionResult = disposition
	c.ActionError = diagnostic
	switch action.Kind {
	case chat.Native:
		// A completed edit may have released the queue while the command occupied the handle.
		if disposition != chat.Done {
			c.Record.State.Hold(nil)
		} else if group, ok := c.Record.State.Claim(false); ok {
			c.Record = begin(c.Record, group, true)
		}
	case chat.Steer:
		c.Record.HeadCorrection = mo.None[chat.Correction]()
		if disposition == chat.Done {
			c.Event = execution.TurnSteered
			c.Item.AttemptID = action.AttemptID
			c.Item.ID = action.ID
		}
	}
	return c
}

// runAction executes a standalone native command against the live handle.
func (a *chatActor) runAction(ctx context.Context, r ManagedRecord, h AgentHandle, action chat.Action) error {
	if _, err := a.manager.chatCheckout(ctx, r); err != nil {
		return err
	}
	if action.CapabilityRevision != r.State.Controls.Capabilities.Revision {
		return RefusalError{Cause: ErrStaleHandle}
	}
	if native, ok := h.(ManagedCommander); ok {
		return native.Command(ctx, action)
	}
	return RefusalError{Cause: errors.New("native operation unavailable")}
}

// settleAction records the outcome of a completed or failed standalone native command.
func (a *chatActor) settleAction(ctx context.Context, id string, err error) {
	var prepared bool
	commitErr := a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
		action, ok := r.State.Active.Get()
		if !ok || action.ID != id || action.Kind != chat.Native {
			return ManagedChange{}, nil
		}
		if err == nil {
			c := finishAction(r, chat.Done, "")
			prepared = c.Record.State.Delivery == execution.Preparing
			return c, nil
		}
		_, refused := errors.AsType[RefusalError](err)
		// During Stop only a definitive command refusal settles independently of the drain.
		if r.State.Stopping && !refused {
			return ManagedChange{}, nil
		}
		if refused {
			return finishAction(r, chat.Failed, err.Error()), nil
		}
		return finishAction(r, chat.Uncertain, err.Error()), nil
	})
	if commitErr == nil && prepared {
		a.wake()
	}
}

// unavailableCompaction diagnoses loss of native support on the current handle.
const unavailableCompaction = "native context compaction is unavailable on this session"

// runCompaction uses only the native capability of the current handle.
func (a *chatActor) runCompaction(ctx context.Context, r ManagedRecord, h AgentHandle) error {
	if _, err := a.manager.chatCheckout(ctx, r); err != nil {
		return err
	}
	if compactor, ok := h.(ManagedCompactor); ok && r.State.Controls.Capabilities.Compact {
		return compactor.Compact(ctx)
	}
	return RefusalError{Cause: errors.New(unavailableCompaction)}
}

// settleCompaction records native completion under the same writer fence as any resulting queue claim.
func (a *chatActor) settleCompaction(ctx context.Context, id string, result error) {
	var wake bool
	if err := a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
		if r.State.Compaction.OrEmpty() != id {
			return ManagedChange{}, nil
		}
		c := change(r)
		if result == nil {
			finishCompaction(&c, chat.Done, "", false)
			if group, ok := c.Record.State.Claim(false); ok {
				c.Record = begin(c.Record, group, true)
			}
			state := c.Record.State
			wake = state.InFlight() || (state.ReadyIdle() && state.Controls.Pending())
		} else if _, refused := errors.AsType[RefusalError](result); refused {
			finishCompaction(&c, chat.Failed, result.Error(), true)
		} else if r.State.Stopping {
			// Cancellation can make the native outcome indeterminate; Stop owns this settlement.
			return ManagedChange{}, nil
		} else {
			finishCompaction(&c, chat.Uncertain, result.Error(), true)
		}
		return c, nil
	}); err == nil && wake {
		a.wake()
	}
}

// finishCompaction removes the admitted identity and records its terminal disposition.
func finishCompaction(c *ManagedChange, disposition, diagnostic string, hold bool) {
	c.Record.State.Compaction = mo.None[string]()
	c.CompactionResult, c.CompactionError = disposition, diagnostic
	if hold {
		c.Record.State.Hold(nil)
	}
}

// abandonCompaction distinguishes an unstarted compaction from uncertain native execution.
func abandonCompaction(c *ManagedChange, prev chat.State, hold bool) {
	if prev.Compaction.IsNone() {
		return
	}
	if prev.Status == chat.Starting || prev.InFlight() {
		finishCompaction(c, chat.Failed, "conversation stopped or failed before compaction started", hold)
	} else {
		finishCompaction(c, chat.Uncertain, "lost session before context compaction was confirmed", hold)
	}
}

// mutateCorrection validates a revision-fenced change to the selected saved correction.
func mutateCorrection(r ManagedRecord, kind string, req chat.Request) (ManagedChange, error) {
	prior, ok := r.TargetCorrection.Get()
	if !ok {
		return rejected(r.State, correctionField, chat.ErrCorrectionUnavailable)
	}
	next, err := prior.Mutate(r.State, kind, req)
	if err != nil {
		return rejected(r.State, correctionField, err)
	}
	c := change(r)
	c.UpdatedCorrection = mo.Some(next)
	return c, nil
}

// correctionField identifies the stale or unavailable mutation target.
const correctionField = "correction"

// admitAction validates and installs a steer or standalone native command on the current revision.
func admitAction(r ManagedRecord, i chat.Intent, req chat.Request, images []chat.Image) (ManagedChange, error) {
	c := change(r)
	v := &c.Record.State
	if !v.Current(req) {
		return rejected(*v, capabilitiesField, chat.ErrUnavailable)
	}
	if i.Kind == chat.Steer {
		if !v.CanSteer() || req.AttemptID != v.Version.AttemptID {
			return rejected(*v, "steer_attempt", chat.ErrUnavailable)
		}
	} else if !v.ReadyIdle() || !v.Controls.Capabilities.Advertises(req.Text, req.Command) {
		return rejected(*v, "command", chat.ErrUnavailable)
	}
	action := chat.Action{
		Binding:            req.Binding,
		ID:                 i.ID,
		Images:             images,
		Kind:               i.Kind,
		Text:               req.Text,
		AttemptID:          req.AttemptID,
		CapabilityRevision: req.CapabilityRevision,
	}
	if i.Kind == chat.Steer {
		c.NewCorrection = mo.Some(chat.Correction{
			Action:          action,
			EditOwner:       "",
			EditRevision:    0,
			WriteAuthorized: false,
			Disposition:     chat.Admitted,
			Diagnostic:      "",
		})
	} else {
		v.Active = mo.Some(action)
	}
	return c, nil
}

// queueCommand applies queue edits, pause, or resume against the pending message slot.
func queueCommand(r ManagedRecord, i chat.Intent, req chat.Request, images []chat.Image) (ManagedChange, error) {
	c := change(r)
	v := &c.Record.State
	switch i.Kind {
	case chat.Queue, chat.Withdraw, chat.Edit, chat.CancelEdit, chat.Pause:
		msg, ok := v.MutateQueue(i.Kind, req, images)
		if !ok {
			return rejected(*v, "queue", chat.ErrUnavailable)
		}
		c.Pending = mo.Some(msg.Item)
		if len(msg.Claimed) > 0 {
			c.Record = begin(c.Record, msg.Claimed, true)
		}
		c.Remove = i.Kind == chat.Withdraw
	case chat.Resume:
		if req.Revision != v.Controls.QueueRevision {
			return rejected(*v, "queue", chat.ErrUnavailable)
		}

		msg, ok := v.Claim(true)
		if !ok {
			return rejected(*v, "queue", chat.ErrUnavailable)
		}
		c.Record = begin(c.Record, msg, true)
	}
	return c, nil
}
