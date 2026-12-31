package execution

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// errRetryDenied rejects managed input replay when prior non-execution is unproven.
var errRetryDenied = errors.New("managed input replay requires proof of non-execution")

// Default history item identifiers for managed prompts and responses.
const (
	instructionItem = "instruction"
	responseItem    = "response"
)

// event fences every write and observation by durable handle and attempt.
// A replay is never authorized on silence or an empty progress buffer.
func (a *chatActor) event(ctx context.Context, e DriverEvent) error {
	if a.epoch <= 0 || e.HandleEpoch != uint64(a.epoch) {
		return ErrStaleHandle
	}
	if e.Kind == BackgroundProgressChanged {
		if !a.backgroundActive(e.AttemptID) {
			return ErrStaleHandle
		}
		a.manager.managed.services.Signals.PublishBackgroundProgress(a.id, a.epoch, e.AttemptID, e.BackgroundProgress)
		a.backgroundAttempt = e.AttemptID
		return nil
	}
	if e.Kind == StartupStatusChanged {
		if !a.startupActive() {
			return ErrStaleHandle
		}
		if strings.TrimSpace(e.StartupStatus) == "" {
			a.clearStartupStatus()
			return nil
		}
		a.manager.managed.services.Signals.PublishStartupStatus(a.id, a.epoch, e.StartupStatus)
		a.startupStatusPublished = true
		return nil
	}
	wasStarting := a.record.State.Status == chat.Starting
	wasAcknowledged := a.record.State.Delivery == execution.Acknowledged
	targetEnded := e.Kind == TargetClosed
	err := a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
		c, err := a.eventChange(r, e)
		targetEnded = targetEnded || c.FinishInput != ""
		return c, err
	})
	if err != nil {
		return err
	}
	a.logStartingLoss(ctx, wasStarting, e)
	if targetEnded {
		a.refreshSteering(ctx)
	}
	a.wakeAfterObservation(e.Kind, wasAcknowledged)
	if e.Kind == RetryInput {
		return errRetryDenied
	}
	return nil
}

// logStartingLoss records a startup open failure once when a Starting chat fails from stream loss.
func (a *chatActor) logStartingLoss(ctx context.Context, wasStarting bool, e DriverEvent) {
	if !wasStarting || a.record.State.Status != chat.Failed {
		return
	}
	if e.Kind != ProcessExit && e.Kind != ObservationLost {
		return
	}
	cause := e.Cause
	if cause == nil {
		cause = errors.New(stdioLost)
	}
	a.logOpenFailed(ctx, cause)
}

// wakeAfterObservation reconsiders work after evidence or readiness changes, not on unrelated prose deltas.
func (a *chatActor) wakeAfterObservation(kind DriverEventKind, wasAcknowledged bool) {
	state := a.record.State
	switch {
	case kind == TurnSettled && (state.Delivery == execution.Preparing || state.ReadyForCompaction()):
		a.wake()
	case steeringOutcome(kind) || kind == CapabilitiesChanged && a.record.HeadCorrection.IsSome():
		a.wake()
	case !wasAcknowledged && state.Delivery == execution.Acknowledged && a.record.HeadCorrection.IsSome():
		a.wake()
	}
}

// eventChange routes a single driver observation to handle or attempt state transitions.
func (a *chatActor) eventChange(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	if r.State.Stopping && !e.drainable() {
		return ManagedChange{}, ErrStaleHandle
	}
	if e.Kind == CapabilitiesChanged {
		return a.replaceCapabilities(r, e.Capabilities)
	}
	if e.handleEvent() {
		return handleEvent(r, e)
	}
	if !r.State.InFlight() || e.AttemptID != r.State.Version.AttemptID {
		return ManagedChange{}, ErrStaleHandle
	}
	return a.attemptEventChange(r, e)
}

// attemptEventChange processes ordered placement and effect boundaries for the matched attempt.
func (a *chatActor) attemptEventChange(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	switch {
	case e.Kind == TurnEffect && e.ItemID != "":
		return a.grantSteering(r, e)
	case e.Kind == BlockClosed:
		return a.closeAssistantBlock(r, e)
	case e.Kind == TargetClosed:
		if r.State.ClosedToCorrections {
			return ManagedChange{}, nil
		}
		c := change(r)
		c.Record.State.ClosedToCorrections = true
		c.PlaceCorrections = len(a.openBlocks) == 0
		return c, nil
	}
	c, err := inputEvent(r, e)
	if err != nil {
		return c, err
	}
	if e.Kind == Output && assistantProse(c.Event) {
		if a.openBlocks == nil {
			a.openBlocks = make(map[string]struct{})
		}
		a.openBlocks[c.Item.ID] = struct{}{}
	}
	if steeringOutcome(e.Kind) {
		c.PlaceCorrections = c.Record.State.ID != "" && len(a.openBlocks) == 0
	}
	return c, nil
}

// assistantProse identifies ordered output that remains open until its matching block boundary.
func assistantProse(kind execution.EventKind) bool {
	return kind == execution.EventKind(execution.Text) || kind == execution.EventKind(execution.Thinking)
}

// steeringOutcome reports whether an observation resolves one authorized correction.
func steeringOutcome(kind DriverEventKind) bool {
	return kind == SteeringDelivered || kind == SteeringRefused || kind == SteeringUncertain
}

// closeAssistantBlock commits final replacement output before the newly available placement boundary.
func (a *chatActor) closeAssistantBlock(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	c := change(r)
	c.OutputOnly = true
	id := e.ItemID
	_, identified := a.openBlocks[id]
	if e.Progress.IsSome() {
		if r.State.Delivery != execution.Dispatching && r.State.Delivery != execution.Acknowledged {
			return ManagedChange{}, ErrStaleHandle
		}
		e.Delta = false
		var err error
		c, err = outputChange(r, e)
		if err != nil {
			return c, err
		}
		id, identified = c.Item.ID, true
	}
	if !identified {
		return ManagedChange{}, nil
	}
	delete(a.openBlocks, id)
	c.PlaceCorrections = len(a.openBlocks) == 0
	return c, nil
}

// backgroundActive excludes new, stopped, and retired attempts from live telemetry.
func (a *chatActor) backgroundActive(attempt int64) bool {
	state := &a.record.State
	return state.ID == a.id && state.Epoch == a.epoch && state.InFlight() && !state.Stopping &&
		attempt > 0 && state.Version.AttemptID == attempt &&
		(state.Delivery == execution.Dispatching || state.Delivery == execution.Acknowledged)
}

// clearBackgroundProgress withdraws the last published observation from this handle.
func (a *chatActor) clearBackgroundProgress() {
	if a.backgroundAttempt == 0 {
		return
	}
	a.backgroundAttempt = 0
	a.manager.managed.services.Signals.ClearBackgroundProgress(a.id, a.epoch)
}

// startupActive restricts ephemeral startup status updates to a matching non-stopping Starting handle.
func (a *chatActor) startupActive() bool {
	state := &a.record.State
	return state.ID == a.id && state.Epoch == a.epoch && state.Status == chat.Starting && !state.Stopping
}

// clearStartupStatus withdraws the last published startup progress text from this handle.
func (a *chatActor) clearStartupStatus() {
	if !a.startupStatusPublished {
		return
	}
	a.startupStatusPublished = false
	a.manager.managed.services.Signals.ClearStartupStatus(a.id, a.epoch)
}

// handleEvent reports whether an event targets the handle lifecycle rather than a specific attempt.
func (e DriverEvent) handleEvent() bool {
	return e.Kind == ContextUsageUpdated || e.Kind == SessionUsageUpdated || e.Kind == ProcessExit ||
		e.Kind == ObservationLost || e.Kind == BackendSessionBound || e.Kind == PrepareEffect || e.Kind == LaunchBound
}

// drainable permits observations but not a fresh effect after Stop.
func (e DriverEvent) drainable() bool {
	return e.Kind == ContextUsageUpdated || e.Kind == SessionUsageUpdated || e.Kind == TurnSettled ||
		e.Kind == Output || e.Kind == TurnAccepted || e.Kind == SteeringDelivered || e.Kind == SteeringUncertain ||
		e.Kind == SteeringRefused || e.Kind == TargetClosed || e.Kind == BlockClosed || e.Kind == SubmissionRejected
}

// updateUsage skips duplicate writes and never revives a retired handle.
// An explicit invalidation clears UsedTokens while preserving any known window limit.
func updateUsage(r ManagedRecord, snapshot mo.Option[execution.ContextUsage]) (ManagedChange, error) {
	if r.State.Status != chat.Starting && r.State.Status != chat.Ready && r.State.Status != chat.Working {
		return ManagedChange{}, ErrStaleHandle
	}
	next := snapshot
	if next.IsNone() {
		if prev, ok := r.State.ContextUsage.Get(); ok {
			next = mo.Some(prev.Cleared())
		}
	}
	if usage, known := next.Get(); (known && !usage.Valid()) || r.State.ContextUsage == next {
		return ManagedChange{}, nil
	}
	r.State.ContextUsage = next
	return change(r), nil
}

// updateSessionUsage skips absent, invalid, or duplicate snapshots and never revives a retired handle.
func updateSessionUsage(r ManagedRecord, snapshot mo.Option[execution.SessionUsage]) (ManagedChange, error) {
	if r.State.Status != chat.Starting && r.State.Status != chat.Ready && r.State.Status != chat.Working {
		return ManagedChange{}, ErrStaleHandle
	}
	usage, known := snapshot.Get()
	if !known || !usage.Valid() || r.State.SessionUsage == snapshot {
		return ManagedChange{}, nil
	}
	r.State.SessionUsage = snapshot
	return change(r), nil
}

// handleEvent applies handle-scoped observations and launch preparation events.
func handleEvent(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	c := change(r)
	switch {
	case e.Kind == ContextUsageUpdated:
		return updateUsage(r, e.ContextUsage)
	case e.Kind == SessionUsageUpdated:
		return updateSessionUsage(r, e.SessionUsage)
	case e.Kind == ProcessExit || e.Kind == ObservationLost:
		cause := e.Cause
		if cause == nil {
			cause = errors.New(stdioLost)
		}
		return failChat(r, cause), nil
	case e.Kind == BackendSessionBound:
		id := e.BackendID.OrEmpty()
		if id == "" {
			return ManagedChange{}, ErrStaleHandle
		}
		if r.NativeID != "" {
			if id != r.NativeID {
				return ManagedChange{}, ErrStaleHandle
			}
			return ManagedChange{}, nil
		}
		c.Event = execution.BackendBound
		c.Record.NativeID = id
		c.Record.ProvisionalID = mo.None[string]()
	case r.State.Status != chat.Starting:
		return ManagedChange{}, ErrStaleHandle
	case e.Kind == PrepareEffect:
		return ManagedChange{}, nil
	default:
		c.Event = execution.LaunchBound
		c.Record.Prepared = e.Binding
	}
	return c, nil
}

// inputEvent applies attempt-scoped barriers, output, delivery, and settlement events.
func inputEvent(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	if e.Kind == InputSent || e.Kind == GuidedInputSent {
		return inputBarrier(r, e.BackendID)
	}
	if r.State.Delivery != execution.Dispatching && r.State.Delivery != execution.Acknowledged {
		return ManagedChange{}, ErrStaleHandle
	}
	switch e.Kind {
	case ContextUsageUpdated, SessionUsageUpdated, CapabilitiesChanged, BackgroundProgressChanged, StartupStatusChanged,
		PrepareEffect,
		LaunchBound,
		BackendSessionBound,
		ProcessExit,
		ObservationLost,
		InputSent,
		GuidedInputSent,
		RuntimeBound,
		CheckpointSaved,
		StopInterruptIntent,
		InterruptIntent,
		SteeringQueued,
		TurnConflict,
		OverlappingStart,
		TargetClosed,
		BlockClosed:
		return ManagedChange{}, ErrStaleHandle
	case SteeringDelivered, SteeringRefused, SteeringUncertain:
		return resolveSteering(r, e)
	case RetryInput:
		return evidenceChat(r)
	case DispatchEffect, TurnEffect:
		return ManagedChange{}, nil
	case SubmissionRejected:
		return refuseSubmission(r, e.Cause), nil
	case TurnAccepted:
		if r.State.Delivery == execution.Acknowledged {
			return ManagedChange{}, nil
		}
		return acceptedChat(r), nil
	case Output:
		return outputChange(r, e)
	case TurnSettled:
		return settlementChange(r, e)
	}
	return ManagedChange{}, ErrStaleHandle
}

// refuseSubmission preserves definitive refusal without retaining a handle owned by Stop.
func refuseSubmission(r ManagedRecord, cause error) ManagedChange {
	if cause == nil {
		cause = errors.New("submission refused")
	}
	failure := RefusalError{Cause: cause}
	failed := failChat(r, failure)
	if !r.State.Stopping {
		failed = failed.retainHandle(failure)
	}
	return failed
}

// outputChange maps normalized progress output onto a durable chat history item.
func outputChange(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	c := change(r)
	id := r.State.Version.AttemptID
	p, ok := e.Progress.Get()
	if !ok {
		return ManagedChange{}, ErrStaleHandle
	}
	if p.Kind != execution.Diagnostic {
		c = acceptedChat(r)
	}
	// First output can acknowledge delivery or promote a handle in the same commit.
	c.OutputOnly = r.State.Delivery == c.Record.State.Delivery &&
		r.State.Controls.UsedRevision == c.Record.State.Controls.UsedRevision &&
		r.NativeID == c.Record.NativeID && r.ProvisionalID == c.Record.ProvisionalID
	c.Event = execution.EventKind(p.Kind)
	c.Item.ID = e.ItemID
	if c.Item.ID == "" {
		c.Item.ID = string(p.Kind)
		if p.Kind == execution.Text {
			c.Item.ID = responseItem
		}
	}
	c.Item.AttemptID = id
	c.Item.Text = p.Text
	c.Item.Tool = p.Tool
	c.Item.ToolServer, c.Item.ToolOutput = p.ToolServer, p.ToolOutput
	c.Item.ToolID, c.Item.ToolSubject = p.ToolID, p.Subject
	c.Item.NestedTools = p.NestedTools
	c.Item.ToolArgs, c.Item.ToolFailed, c.Item.ToolBackground = p.Args, p.Failed, p.Background
	c.Item.Delta = e.Delta
	return c, nil
}

// settlementChange finalizes a turn outcome and immediately claims the next queued message when ready.
func settlementChange(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	id := r.State.Version.AttemptID
	result, ok := e.Result.Get()
	if !ok {
		return ManagedChange{}, ErrStaleHandle
	}
	if result.Stopped && r.State.Stopping {
		return stopChat(r, nil, e.InterruptedAnswerID), nil
	}
	if result.Failure != nil || result.Stopped {
		cause := errors.Join(result.Failure, e.Cause)
		if cause == nil {
			cause = errors.New("assistant stopped unexpectedly")
		}
		c := failChat(r, cause)
		c.Item.InterruptedAnswerID = e.InterruptedAnswerID
		if !result.NonResumable && c.Record.State.Delivery == execution.Acknowledged {
			c = c.retainHandle(cause)
		}
		return c, nil
	}
	c := acceptedChat(r)
	turn := execution.Reserve(r.State.ID).BeginTurn().Settle(result)
	c.Record.State.Status = chat.Ready
	c.Record.State.ClosedToCorrections = true
	c.Record.State.Outcome = turn.Outcome
	c.Event = execution.TurnFinished
	c.FinishInput = chat.Done
	c.Item.AttemptID = id
	c.Item.ID = cmp.Or(e.ItemID, responseItem)
	c.Item.Text = result.Response
	c.Record.State.Active = mo.None[chat.Action]()
	c.Record.HeadCorrection = mo.None[chat.Correction]()
	// The completed turn still proves this compaction had not started when Stop fenced it.
	if r.State.Stopping && r.State.Compaction.IsSome() {
		finishCompaction(&c, chat.Failed, "conversation stopped before compaction started", true)
	}
	if msg, claimed := c.Record.State.Claim(false); claimed {
		c.Following = mo.Some(begin(c.Record, msg, true))
	}
	return c, nil
}

// acknowledge promotes the input target in the same commit as delivery,
// including when the only evidence at recovery is a committed tool effect.
func (r *ManagedRecord) acknowledge() {
	r.State.Delivery = execution.Acknowledged
	r.State.Controls.UsedRevision = r.Selection.Revision
	r.NativeID = r.ProvisionalID.OrElse(r.NativeID)
	r.ProvisionalID = mo.None[string]()
}

// acceptedChat promotes the record to acknowledged delivery without modifying other fields.
func acceptedChat(r ManagedRecord) ManagedChange {
	c := change(r)
	c.Record.acknowledge()
	return c
}

// Instruction identifies the same reserved item at dispatch and on the first promotion.
func (r ManagedRecord) Instruction(position int) chat.Item {
	id := instructionItem
	if position > 0 {
		id += ":" + strconv.FormatInt(r.Messages[position].ID, 10)
	}
	return chat.Item{
		NestedTools:         nil,
		ToolBackground:      false,
		ToolServer:          "",
		ToolOutput:          "",
		InterruptedAnswerID: mo.None[string](),
		AttemptID:           r.State.Version.AttemptID,
		ID:                  id,
		ToolID:              "",
		ToolSubject:         "",
		ToolArgs:            nil,
		ToolFailed:          false,
		Images:              nil,
		MessageID:           0,
		Text:                "",
		CallID:              "",
		Tool:                "",
		TargetID:            "",
		Diagnostic:          "",
		Delivery:            "",
		Delta:               false,
	}
}

// evidenceChat promotes a dispatching turn when a committed tool effect proves execution.
func evidenceChat(r ManagedRecord) (ManagedChange, error) {
	if r.State.Delivery == execution.Dispatching && r.Evidence {
		return acceptedChat(r), nil
	}
	return ManagedChange{}, nil
}

// errSelectionChanged reports that effective session settings no longer match the frozen request.
var errSelectionChanged = errors.New("requested settings do not match the confirmed session settings")

// retainHandle keeps a healthy handle available after resolving a failed turn or a rejected preflight.
func (c ManagedChange) retainHandle(cause error) ManagedChange {
	c.Revoke = false
	c.Record.State.Blocked = false
	c.Record.State.Status = chat.Ready
	c.Record.State.Diagnostic = cause.Error()
	c.Item.Diagnostic = cause.Error()
	return c
}

// resolveTerminalInput applies proof before either Stop or failure decides
// whether the conversation can be reopened. A launch alone is not an input.
func (r *ManagedRecord) resolveTerminalInput() bool {
	if !r.State.InFlight() && r.State.Delivery != execution.Preparing {
		return false
	}
	if r.State.Delivery == execution.Acknowledged || r.Evidence {
		r.acknowledge()
	}
	return true
}

// holdQueue returns an unsubmitted queued claim to the pending queue and pauses dispatch.
func (c *ManagedChange) holdQueue() {
	r := &c.Record
	if r.Queued && r.State.Delivery == execution.Preparing {
		c.Restored = r.Messages
	}
	c.Restored = r.State.Hold(c.Restored)
}

// canRestoreToQueue reports whether a Preparing attempt's messages precede any already-queued items.
func canRestoreToQueue(r ManagedRecord) bool {
	return len(r.Messages) > 0 &&
		(len(r.State.Queue) == 0 || r.Messages[len(r.Messages)-1].ID < r.State.Queue[0].ID)
}

// classifyPreWriteHold maps definitely-unsent pre-write rejections onto their hold category.
func classifyPreWriteHold(err error) (kind chat.HoldKind, reason string, overflow, ok bool) {
	if imgErr, isImg := errors.AsType[chat.ImageLimitError](err); isImg {
		return chat.HoldImageLimit, imgErr.Error(), false, true
	}
	if ovErr, isOv := errors.AsType[OverflowError](err); isOv {
		return chat.HoldImageLimit, ovErr.Error(), true, true
	}
	if selErr, isSel := errors.AsType[SelectionMismatchError](err); isSel {
		return chat.HoldSelection, selErr.Error(), false, true
	}
	if errors.Is(err, errSelectionChanged) {
		return chat.HoldSelection, err.Error(), false, true
	}
	return "", "", false, false
}

// formatSelection renders a model and optional thinking choice for pre-write hold notices.
func formatSelection(sel chat.Selection) string {
	if sel.Thinking == "" {
		return sel.Model
	}
	return sel.Model + " / " + sel.Thinking
}

// holdUnsentAttempt returns a definitely-unsent Preparing attempt to the paused queue without marking failure.
func holdUnsentAttempt(
	c ManagedChange,
	kind chat.HoldKind,
	reason string,
	selection mo.Option[chat.Selection],
) ManagedChange {
	v := &c.Record.State
	v.Status = chat.Ready
	v.Blocked = false
	v.Diagnostic = ""
	v.LaunchFailed = false
	v.Delivery = ""
	v.Outcome = mo.None[execution.Outcome]()
	v.ClosedToCorrections = true
	c.Revoke = false
	c.Event = ""
	c.ReturnedAttempt = true
	c.FinishInput = chat.Done
	c.Restored = v.Hold(c.Record.Messages)
	v.Controls.Hold = mo.Some(chat.HoldNotice{
		Kind:      kind,
		Reason:    reason,
		Selection: selection,
		ItemID:    c.Record.Messages[0].ID,
	})
	return c
}

// catalogUpdate builds a guarded orchestrator catalog update when the actor's chat matches the active publication.
func (a *chatActor) catalogUpdate(r ManagedRecord, caps chat.Capabilities) mo.Option[OrchestratorCatalogUpdate] {
	if a.manager == nil {
		return mo.None[OrchestratorCatalogUpdate]()
	}
	return a.manager.managed.catalogUpdateForRecord(r, caps)
}

// failChat marks the conversation failed, revokes its binding, and classifies any unfinished turn.
func failChat(r ManagedRecord, cause error) ManagedChange {
	input := r.resolveTerminalInput()
	c := change(r)
	v := &c.Record.State
	c.Revoke = true
	abandonAction(&c)
	abandonCompaction(&c, r.State, false)
	c.holdQueue()
	v.Blocked = false
	v.Diagnostic = cause.Error()
	v.Status = chat.Failed
	v.LaunchFailed = r.State.Status == chat.Starting
	if r.State.Status == chat.Starting {
		c.FinishOpen = chat.Failed
	}
	c.Event = execution.ObservationLost
	if input {
		_, refused := errors.AsType[RefusalError](cause)
		_, unsent := errors.AsType[InputNotSentError](cause)
		v.Delivery = chat.FinalizeDelivery(v.Delivery, false, refused || unsent)
		v.ClosedToCorrections = true
		v.Outcome = mo.Some(execution.Failed)
		c.FinishInput = chat.Failed
		c.Event = execution.TurnFinished
		c.Item.AttemptID = v.Version.AttemptID
	}
	c.Item.Diagnostic = v.Diagnostic
	return c
}

// available filters advertised capabilities to those implemented by the live handle.
func (a *chatActor) available(caps chat.Capabilities) chat.Capabilities {
	if _, ok := a.handle.(ManagedSteerer); !ok {
		caps.Steer = false
	}
	if _, ok := a.handle.(ManagedCompactor); !ok {
		caps.Compact = false
	}
	_, commander := a.handle.(ManagedCommander)
	caps.Commands = slices.DeleteFunc(slices.Clone(caps.Commands), func(c chat.Command) bool {
		return chat.HasCompactPrefix(c.Name) || (!commander && c.Kind != chat.PromptBound)
	})
	if _, ok := a.handle.(ManagedSelector); !ok {
		caps.Models = nil
	}
	return caps
}

// replaceCapabilities accepts newer announcements but publishes them only once the handle can filter them.
func (a *chatActor) replaceCapabilities(r ManagedRecord, caps chat.Capabilities) (ManagedChange, error) {
	if caps.Revision <= 0 {
		return ManagedChange{}, nil
	}
	if r.State.Status == chat.Starting {
		if pending, ok := a.pendingCaps.Get(); !ok || pending.Revision < caps.Revision {
			a.pendingCaps = mo.Some(caps)
		}
		return ManagedChange{}, nil
	}
	if caps.Revision <= r.State.Controls.Capabilities.Revision {
		return ManagedChange{}, nil
	}
	liveCaps := a.available(caps)
	liveCaps.Provisional = false
	prev := r.State.Controls.Capabilities
	c := change(r)
	c.Record.State.ApplyCapabilities(liveCaps)
	if len(liveCaps.Models) > 0 && !prev.SameInventory(liveCaps) {
		c.SaveCatalog = a.catalogUpdate(r, liveCaps)
	}
	return c, nil
}

// inputBarrier validates settings, image budgets, and native identity before marking input Dispatching.
func inputBarrier(r ManagedRecord, target mo.Option[string]) (ManagedChange, error) {
	c := change(r)
	if r.State.Delivery != execution.Preparing {
		return ManagedChange{}, ErrStaleHandle
	}
	caps := r.State.Controls.Capabilities
	if choice, ok := r.Selection.Choice.Get(); ok && !caps.ConfirmsSelection(choice) {
		return ManagedChange{}, errSelectionChanged
	}
	// A settings change or live discovery may have replaced the snapshot during preflight.
	if err := r.State.CheckPrompts(r.Messages); err != nil {
		return ManagedChange{}, err
	}
	if err := caps.ImageBudget(caps.Effective.OrEmpty(), false).CheckGroup(r.Messages); err != nil {
		return ManagedChange{}, err
	}
	if r.NativeID == "" {
		c.Record.ProvisionalID = target
	} else if target.OrElse(r.NativeID) != r.NativeID {
		return ManagedChange{}, ErrStaleHandle
	}
	c.Event = execution.InputSent
	c.Item = r.Instruction(0)
	c.Record.State.Delivery = execution.Dispatching
	return c, nil
}

// resolveSteering records the native observation for the matching action only.
func resolveSteering(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	head, ok := r.HeadCorrection.Get()
	if !ok || head.ID != e.ItemID || !head.WriteAuthorized || head.AttemptID != e.AttemptID {
		return ManagedChange{}, ErrStaleHandle
	}
	result, diagnostic := chat.Done, ""
	if e.Kind != SteeringDelivered {
		result = chat.Failed
		if e.Kind == SteeringUncertain {
			result = chat.Uncertain
		}
	}
	if e.Cause != nil {
		diagnostic = e.Cause.Error()
	}
	return finishAction(r, result, diagnostic), nil
}
