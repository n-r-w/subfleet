package execution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// managedInstructions prefixes active workflow guidance for managed orchestrator launches.
const managedInstructions = "Use the bound Subfleet tools for permitted work. " +
	"Use init to discover grants and the managed token; " +
	"use workflow_find and workflow_inspect to restore active guidance.\n"

// guidance loads active workflow guidance and prepends the managed tool instructions.
func (a *chatActor) guidance(ctx context.Context) (string, error) {
	guidance, err := a.manager.managed.services.Workflows.ManagedGuidance(ctx, a.id)
	if err != nil {
		return "", err
	}
	memoryHint, err := a.manager.managedMemoryGuidance(ctx, a.id)
	if err != nil {
		return "", err
	}
	if memoryHint != "" {
		return managedInstructions + memoryHint + "\n" + guidance, nil
	}
	return managedInstructions + guidance, nil
}

// open resolves the workspace and guidance and opens a fresh, provisional, or resumed managed handle.
func (a *chatActor) open(ctx context.Context, r ManagedRecord) (AgentHandle, error) {
	physical, err := a.manager.chatCheckout(ctx, r)
	if err != nil {
		return nil, err
	}
	d := a.manager.managed.drivers[r.Settings.Backend.Driver]
	if d == nil {
		return nil, fmt.Errorf("managed launch is not supported for backend %q", r.Settings.Choice.Backend)
	}
	guidance, err := a.guidance(ctx)
	if err != nil {
		return nil, err
	}
	if a.epoch <= 0 {
		return nil, ErrStaleHandle
	}
	epoch := uint64(a.epoch)
	if r.NativeID != "" {
		return a.openAttempt(ctx, d, r, epoch, physical, guidance, r.NativeID, a.proof.Proof)
	}
	if provisionalID, ok := r.ProvisionalID.Get(); ok && provisionalID != "" {
		return a.openWithProvisional(ctx, d, r, epoch, physical, guidance, provisionalID)
	}
	return a.openAttempt(ctx, d, r, epoch, physical, guidance, "", a.proof.Proof)
}

// chatCheckout checks durable and physical availability without attempting driver recovery.
func (s *Service) chatCheckout(ctx context.Context, r ManagedRecord) (string, error) {
	if r.WorktreeRemoved {
		return "", workspace.ErrWorktreeRemoved
	}
	if err := s.checkPhysicalCheckout(r.CWD); err != nil {
		return "", err
	}
	if r.WorktreeID.IsNone() {
		return r.CWD, nil
	}
	if s.checkouts == nil {
		return "", errors.New("bound checkout validation is not configured")
	}
	observed, err := s.checkouts.InspectCheckout(ctx, r.CWD)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if err != nil || !observed.MatchesLinked(r.WorktreePath, r.GitCommonDir) {
		return "", errors.Join(workspace.ErrWorktreeRemoved, err)
	}
	return r.CWD, nil
}

// openWithProvisional probes a provisional native session ID and falls back to a fresh open on failure.
func (a *chatActor) openWithProvisional(
	ctx context.Context,
	d ManagedDriver,
	r ManagedRecord,
	epoch uint64,
	physical, guidance, provisionalID string,
) (AgentHandle, error) {
	h, probeErr := a.openAttempt(ctx, d, r, epoch, physical, guidance, provisionalID, a.proof.Proof)
	if probeErr == nil {
		if bindErr := NewBackendBoundEvent(epoch, provisionalID).Publish(ctx, a.events); bindErr != nil {
			_ = h.Close()
			return nil, bindErr
		}
		return h, nil
	}
	if h != nil {
		_ = h.Close()
	}
	slog.InfoContext(
		ctx,
		"provisional managed session unavailable; starting fresh",
		"task", a.id,
		"provisional_id", provisionalID,
		"error", probeErr,
	)
	proof := a.proof.Proof
	if a.proof.RetryProof != nil {
		if next, refreshed := a.proof.RetryProof(); refreshed {
			proof = next
		}
	}
	return a.openAttempt(ctx, d, r, epoch, physical, guidance, "", proof)
}

// openAttempt prepares, binds, opens, and confirms resume for one managed launch attempt.
func (a *chatActor) openAttempt(
	ctx context.Context,
	d ManagedDriver,
	r ManagedRecord,
	epoch uint64,
	physical, guidance, backendID, proof string,
) (AgentHandle, error) {
	if r.Prepared.HandlerID != "" {
		if err := d.ValidateSaved(r.Prepared); err != nil {
			return nil, err
		}
	}
	var (
		prepared PreparedLaunch
		err      error
	)
	switch {
	case backendID != "" && r.Prepared.HandlerID != "":
		prepared, err = d.PrepareResume(ctx, r.Prepared, r.CWD)
	case r.Prepared.HandlerID == "":
		prepared, err = d.PrepareManaged(ctx, r.Settings, r.CWD)
	default:
		prepared = r.Prepared
	}
	if err != nil {
		return nil, err
	}
	req := LaunchRequest{
		ID:           a.id,
		PhysicalCWD:  physical,
		Agent:        "",
		Depth:        0,
		Epoch:        epoch,
		AttemptID:    r.State.Version.AttemptID,
		BackendID:    backendID,
		Observation:  "",
		SessionUsage: r.State.SessionUsage,
	}
	if bindErr := NewLaunchBoundEvent(req.Epoch, prepared).Publish(ctx, a.events); bindErr != nil {
		return nil, bindErr
	}
	a.setBridgePolicy(d, prepared, r.Settings.Choice.MaxWaitSeconds)
	launchOverride := mo.TupleToOption(
		r.Settings.LaunchOverride.OrEmpty(),
		backendID == "" && r.Settings.LaunchOverride.IsSome(),
	)
	h, err := d.OpenManaged(ctx, prepared, ManagedOpen{
		Request:        req,
		Proof:          proof,
		RetryProof:     a.proof.RetryProof,
		ListedTools:    a.proof.ListedTools,
		Guidance:       openGuidance(r.Settings, guidance),
		DaemonURL:      a.manager.managed.services.DaemonURL,
		LaunchOverride: launchOverride,
	}, a.events)
	if err == nil && h == nil {
		return nil, errors.New("driver returned no managed session")
	}
	if err == nil && backendID != "" {
		err = h.ConfirmResume(ctx, req)
	}
	return h, err
}

// setBridgePolicy installs live policy before the native process can discover or call bridge tools.
func (a *chatActor) setBridgePolicy(d ManagedDriver, prepared PreparedLaunch, configuredSeconds mo.Option[int]) {
	if a.proof.SetAutomaticDelivery != nil {
		automatic, ok := d.(AutomaticDeliveryDriver)
		a.proof.SetAutomaticDelivery(ok && automatic.AutomaticManagedDelivery(prepared))
	}
	var driverLimit mo.Option[time.Duration]
	if limited, ok := d.(WaitLimitedDriver); ok {
		driverLimit = limited.ManagedWaitLimit(prepared)
	}
	if a.proof.SetWaitLimit != nil {
		seconds, configured := configuredSeconds.Get()
		configuredLimit := mo.TupleToOption(time.Duration(seconds)*time.Second, configured)
		a.proof.SetWaitLimit(delegation.NewWaitPolicy(driverLimit).Tighten(configuredLimit).Max())
	}
}

// openGuidance prepends configured orchestrator instructions ahead of workflow guidance.
func openGuidance(settings ManagedSettings, guidance string) string {
	if instructions := settings.Choice.Instructions; instructions != "" {
		return instructions + "\n\n" + guidance
	}
	return guidance
}

// loadImages reads persisted attachment bytes referenced by a managed prompt or steer.
func (a *chatActor) loadImages(ctx context.Context, parts []chat.Image) ([]chat.ImageInput, error) {
	var images []chat.ImageInput
	for _, part := range parts {
		input, err := a.manager.managed.services.Store.ReadImage(ctx, a.id, part.ID)
		if err != nil {
			return nil, fmt.Errorf("read image %s: %w", part.ID, err)
		}
		images = append(images, chat.ImageInput{
			Image: part,
			Data:  input,
		})
	}
	return images, nil
}

// submit validates image budgets, reloads guidance, applies settings overrides, and sends input.
func (a *chatActor) submit(ctx context.Context, r ManagedRecord, h AgentHandle, choice chat.Selection) error {
	if _, err := a.manager.chatCheckout(ctx, r); err != nil {
		return err
	}
	caps := r.State.Controls.Capabilities
	if err := caps.ImageBudget(choice, false).CheckGroup(r.Messages); err != nil {
		return err
	}
	if err := r.State.CheckPrompts(r.Messages); err != nil {
		return err
	}
	prompts := make([]Prompt, len(r.Messages))
	for i, m := range r.Messages {
		images, err := a.loadImages(ctx, m.Images)
		if err != nil {
			return err
		}
		prompts[i] = Prompt{
			Text:   m.Text,
			Images: images,
		}
	}
	guidance, err := a.guidance(ctx)
	if err != nil {
		return err
	}
	if r.Selection.Choice.IsSome() {
		if setErr := applySubmissionSelection(ctx, h, caps, choice); setErr != nil {
			return setErr
		}
	}
	return h.Submit(ctx, Input{
		AttemptID: r.State.Version.AttemptID,
		Text:      prompts[0].Text,
		Images:    prompts[0].Images,
		Trailing:  prompts[1:],
		Context:   guidance,
	}, false)
}

// applySubmissionSelection verifies saved selection compatibility and skips selection when fixed readback confirms it.
func applySubmissionSelection(
	ctx context.Context,
	h AgentHandle,
	caps chat.Capabilities,
	choice chat.Selection,
) error {
	if !caps.CanApplySaved(choice) {
		reason := "session no longer supports " + formatSelection(choice)
		return SelectionMismatchError{
			Cause:  errors.New(reason),
			Reason: reason,
		}
	}
	if caps.ConfirmsFixed(choice) {
		return nil
	}
	setter, supported := h.(ManagedSelector)
	if !supported {
		const reason = "session does not support changing settings"
		return SelectionMismatchError{
			Cause:  errors.New(reason),
			Reason: reason,
		}
	}
	return setter.SelectSettings(ctx, choice)
}
