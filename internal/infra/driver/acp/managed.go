package acp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// serverName and discoveryTool identify the injected Subfleet MCP server and readiness probe tool.
const (
	serverName    = "subfleet"
	discoveryTool = "init"
)

// ManagedWaitLimit reads the ceiling from the profile that owns the prepared launch.
func (s *Service) ManagedWaitLimit(prepared executionuc.PreparedLaunch) mo.Option[time.Duration] {
	snapshot, err := decodeLaunchSnapshot(prepared.Snapshot)
	if err != nil {
		return mo.None[time.Duration]()
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return mo.None[time.Duration]()
	}
	if limited, ok := reg.Profile.(WaitLimitedProfile); ok {
		return limited.ManagedWaitLimit()
	}
	return mo.None[time.Duration]()
}

// OpenManaged starts the protocol without user input. An empty inherited binding
// suppresses installed hooks and rejects unrelated bridges: only the injected
// session server receives the actual proof and can satisfy discovery.
func (s *Service) OpenManaged(
	ctx context.Context,
	prepared executionuc.PreparedLaunch,
	open executionuc.ManagedOpen,
	events chan<- executionuc.DriverEvent,
) (executionuc.AgentHandle, error) {
	if err := open.Validate(); err != nil {
		return nil, err
	}
	snapshot, reg, err := s.resolveLaunch(prepared)
	if err != nil {
		return nil, err
	}
	// Spawn and initialize attempt 1 outside any profile startup retry budget so initialize keeps its own bound.
	initial, err := s.startResolved(ctx, ctx, snapshot, reg, prepared, open.Request, events, mo.Some(open.Proof))
	if initial == nil {
		return nil, err
	}
	if err != nil {
		return nil, errors.Join(err, initial.Close())
	}
	if initErr := initial.initialize(ctx); initErr != nil {
		return nil, errors.Join(initErr, initial.Close())
	}
	var opened *handle
	if retrier, ok := reg.Profile.(StartupRetrier); ok {
		opened, err = s.openManagedWithRetries(ctx, snapshot, reg, prepared, open, events, initial, retrier)
	} else {
		if openErr := runManagedOpen(ctx, initial, open); openErr != nil {
			return nil, closeFailedStartupAttempt(initial, openErr)
		}
		opened = initial
	}
	if err != nil {
		return nil, err
	}
	if bridgeErr := awaitBridge(ctx, s.timeouts.Session, open); bridgeErr != nil {
		return nil, errors.Join(bridgeErr, opened.Close())
	}
	return opened, nil
}

// openManagedWithRetries runs managed session acquisition under StartupRetrier, reusing the pre-initialized
// first subprocess on attempt 1 and spawning fresh subprocesses with rotated proofs on retries.
func (s *Service) openManagedWithRetries(
	ctx context.Context,
	snapshot LaunchSnapshot,
	reg ProfileRegistration,
	prepared executionuc.PreparedLaunch,
	open executionuc.ManagedOpen,
	events chan<- executionuc.DriverEvent,
	initial *handle,
	retrier StartupRetrier,
) (*handle, error) {
	var opened *handle
	err := retrier.RetryStartup(ctx, snapshot, open.Request.ID, func(opCtx context.Context) error {
		h := initial
		initial = nil
		if h == nil {
			var prepErr error
			h, open.Proof, prepErr = s.spawnManagedRetry(ctx, opCtx, snapshot, reg, prepared, open, events)
			if prepErr != nil {
				return prepErr
			}
		}
		if attemptErr := runManagedOpen(opCtx, h, open); attemptErr != nil {
			return closeFailedStartupAttempt(h, attemptErr)
		}
		opened = h
		return nil
	}, func(eventCtx context.Context, ev StartupRetryEvent) {
		_ = executionuc.NewStartupStatusEvent(
			open.Request.Epoch, formatStartupRetryStatus(ev),
		).Publish(eventCtx, events)
	})
	// Close the pre-initialized handle if RetryStartup exited before attempt 1 ran (for example, invalid config).
	if initial != nil {
		err = errors.Join(err, initial.Close())
	}
	if err != nil {
		return nil, err
	}
	if opened == nil {
		return nil, errors.New("ACP startup retry returned no managed handle")
	}
	return opened, nil
}

// spawnManagedRetry rotates the managed bridge proof and starts a fresh peer subprocess for a retry attempt.
func (s *Service) spawnManagedRetry(
	handleCtx, opCtx context.Context,
	snapshot LaunchSnapshot,
	reg ProfileRegistration,
	prepared executionuc.PreparedLaunch,
	open executionuc.ManagedOpen,
	events chan<- executionuc.DriverEvent,
) (*handle, string, error) {
	nextProof, retryErr := rotateManagedProof(opCtx, open, events)
	if retryErr != nil {
		return nil, "", retryErr
	}
	h, startErr := s.startResolved(handleCtx, opCtx, snapshot, reg, prepared, open.Request, events, mo.Some(nextProof))
	if h == nil {
		return nil, "", startErr
	}
	if startErr != nil {
		return nil, "", errors.Join(startErr, h.Close())
	}
	return h, nextProof, nil
}

// runManagedOpen executes openCommand on h under opCtx.
func runManagedOpen(opCtx context.Context, h *handle, open executionuc.ManagedOpen) error {
	cmd := newCommand(opCtx, openCommand)
	cmd.open = open
	return h.execute(cmd).err
}

// closeFailedStartupAttempt tears down a failed startup subprocess before returning to RetryStartup.
// Returning the bare RetryableStartupError only when Close succeeds keeps teardown failures terminal.
func closeFailedStartupAttempt(h *handle, attemptErr error) error {
	closeErr := h.Close()
	if closeErr == nil {
		return attemptErr
	}
	if retryable, ok := errors.AsType[*RetryableStartupError](attemptErr); ok {
		return errors.Join(retryable.Cause, closeErr)
	}
	return errors.Join(attemptErr, closeErr)
}

// rotateManagedProof re-authorizes the launch attempt and issues a fresh bridge proof before spawning a retry.
func rotateManagedProof(
	ctx context.Context,
	open executionuc.ManagedOpen,
	events chan<- executionuc.DriverEvent,
) (string, error) {
	if authErr := authorizePreparation(ctx, open.Request, events); authErr != nil {
		return "", authErr
	}
	if open.RetryProof == nil {
		return "", errors.New("ACP startup retry requires a fresh bridge proof")
	}
	proof, ok := open.RetryProof()
	if !ok {
		return "", errors.New("ACP startup retry requires an active bridge binding")
	}
	return proof, nil
}

// ACP has no client-side tool inventory RPC. Require discovery by this session's
// bridge while the protocol owner remains available for requests and stream loss.
func awaitBridge(ctx context.Context, limit time.Duration, open executionuc.ManagedOpen) error {
	wait, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	names, err := open.ListedTools(wait)
	if err != nil {
		return fmt.Errorf("waiting for ACP session to list Subfleet tools: %w", err)
	}
	if !slices.Contains(names, discoveryTool) {
		return errors.New("ACP bridge did not list Subfleet discovery")
	}
	return nil
}

// openManaged initializes the peer and opens or resumes a managed session with the injected bridge.
func (p *protocol) openManaged(ctx context.Context, open executionuc.ManagedOpen) error {
	exe, args, err := proc.ManagedBridge(open.DaemonURL)
	if err != nil {
		return err
	}
	server := handshake.MCPServer{
		Name:    serverName,
		Command: exe,
		Args:    args,
		Env:     []handshake.Variable{{Name: env.ManagedProofEnv, Value: open.Proof}},
	}
	if initErr := p.initialize(ctx); initErr != nil {
		return initErr
	}
	saved := open.Request.BackendID
	// Native instructions persist across workflow changes. Only the frozen
	// configuration belongs here; each ordinary prompt carries fresh guidance.
	system, meta, native := p.resolveInstructionDelivery(saved != "")
	p.sub.NativePrompt = native && (p.snapshot.ManagedAgent != "" || system != nil || meta != nil)
	if saved == "" {
		fresh := func(ctx context.Context) (handshake.SessionResult, error) {
			attempt, cancel := context.WithTimeout(ctx, p.timeouts.Session)
			defer cancel()
			if authErr := authorizePreparation(attempt, open.Request, p.handle.events); authErr != nil {
				return handshake.SessionResult{}, authErr
			}
			return handshake.OpenSession(attempt, p.rpc, open.Request.PhysicalCWD, system, meta, server)
		}
		apply := func(ctx context.Context, result handshake.SessionResult) error {
			return p.applyManagedSession(ctx, result, open.LaunchOverride)
		}
		_, err = p.openAndApply(ctx, fresh, apply)
		if err == nil {
			p.managedOpened = true
		}
		return err
	}
	resume := func(ctx context.Context) (handshake.SessionResult, error) {
		attempt, cancel := context.WithTimeout(ctx, p.timeouts.Session)
		defer cancel()
		if authErr := authorizePreparation(attempt, open.Request, p.handle.events); authErr != nil {
			return handshake.SessionResult{}, authErr
		}
		return handshake.ResumeSession(
			attempt,
			p.call,
			saved,
			open.Request.PhysicalCWD,
			system,
			meta,
			p.caps,
			false,
			func(suppress bool) { p.suppressReplay = suppress },
			server,
		)
	}
	// Never replay creation launch overrides on saved session resumes.
	apply := func(ctx context.Context, result handshake.SessionResult) error {
		return p.applyManagedSession(ctx, result, mo.None[chat.Selection]())
	}
	_, err = p.openAndApply(ctx, resume, apply)
	if err == nil {
		p.managedOpened = true
	}
	return err
}

// applyManagedSession applies launch or saved settings, probes model thinking tiers, and publishes BackendBound.
func (p *protocol) applyManagedSession(
	ctx context.Context,
	result handshake.SessionResult,
	launchOverride mo.Option[chat.Selection],
) error {
	launch, cancel := context.WithTimeout(ctx, p.timeouts.Session)
	defer cancel()
	p.sessionID = result.SessionID
	p.flushPendingUsage(launch)
	p.options = result.ConfigOptions
	override, hasOverride := launchOverride.Get()
	choice := chat.Selection{
		Model:    p.snapshot.Model,
		Thinking: p.snapshot.Thinking,
	}
	if hasOverride {
		choice = override
	}
	if settingsErr := p.applySettings(launch, p.call, choice); settingsErr != nil {
		// Stale launch overrides are non-fatal: keep the healthy session on its actual live options
		// so upper layers reconcile capabilities and hold any unsent startup prompt cleanly.
		_, isMismatch := errors.AsType[executionuc.SelectionMismatchError](settingsErr)
		if !hasOverride || !isMismatch {
			return settingsErr
		}
	}
	p.refreshModelThinking(launch)
	p.sub.SupportsSteering = p.profile.SupportsSteering(p.caps)
	if publishErr := p.publishCapabilities(launch); publishErr != nil {
		return publishErr
	}
	bound := executionuc.NewBackendBoundEvent(p.handle.request.Epoch, p.sessionID)
	return p.emit(launch, bound.ForAttempt(p.handle.request.AttemptID))
}

// scopeManaged assigns attempt and stable item IDs and closes the last answer before successful settlement.
func (p *protocol) scopeManaged(ctx context.Context, event *executionuc.DriverEvent) error {
	if event.Kind == executionuc.GuidedInputSent {
		p.items = managedItems{}
		return nil
	}
	if event.Kind != executionuc.Output && event.Kind != executionuc.TurnSettled {
		return nil
	}
	event.AttemptID = p.sub.AttemptID()
	if event.Kind == executionuc.Output {
		event.ItemID, event.Delta = p.items.output(event.Progress.OrEmpty())
		return nil
	}
	return p.finishManagedAnswer(ctx, event)
}

// finishManagedAnswer writes the final replacement separately from the reply's outcome.
func (p *protocol) finishManagedAnswer(ctx context.Context, event *executionuc.DriverEvent) error {
	if result, ok := event.Result.Get(); ok && !result.Stopped && result.Failure == nil {
		if text := p.coalescer.LastAnswer(); p.items.kind == execution.Text && text != "" {
			final := execution.Progress{
				NestedTools: nil,
				Kind:        execution.Text,
				Text:        text,
				ToolServer:  "",
				ToolOutput:  "",
				Tool:        "",
				ToolID:      "",
				Subject:     "",
				Args:        nil,
				Failed:      false,
				Background:  false,
			}
			if err := p.closeManagedBlock(ctx, final); err != nil {
				return err
			}
		}
		// The prose already has its own item; a terminal body would span a correction posted after closure.
		result.Response = ""
		event.Result = mo.Some(result)
	}
	return nil
}

// closeOpenManagedBlock closes any still-open streamed prose block before a managed steering handover
// so the confirmed correction posts between pre-handover and post-handover assistant blocks.
func (p *protocol) closeOpenManagedBlock(ctx context.Context) error {
	closed, ok := p.coalescer.CloseStreamedBlock().Get()
	if !ok {
		return nil
	}
	return p.closeManagedBlock(ctx, closed)
}

// closeManagedBlock emits the completed block, with a replacement only when supplied by the coalescer.
func (p *protocol) closeManagedBlock(ctx context.Context, progress execution.Progress) error {
	if progress.Text != "" {
		p.items.output(progress)
		p.sub.NoteOutputs([]execution.Progress{progress}, nil)
	}
	if p.items.kind != progress.Kind {
		return nil
	}
	id := p.items.blockID()
	p.items.kind = ""
	final := mo.TupleToOption(progress, progress.Text != "")
	event := executionuc.NewBlockClosedEvent(p.handle.request.Epoch, p.sub.AttemptID(), id, final)
	return p.emit(ctx, event)
}

// managedItems identifies contiguous prose blocks within one attempt.
type managedItems struct {
	// kind is the output kind of the current contiguous block.
	kind execution.OutputKind
	// block is the 1-based sequence of assistant prose blocks in the attempt.
	block int
}

// output assigns tool identities independently of the currently open assistant prose block.
func (m *managedItems) output(progress execution.Progress) (id string, delta bool) {
	if progress.ToolID != "" {
		return string(progress.Kind) + ":" + progress.ToolID, false
	}
	if progress.Kind != execution.Text && progress.Kind != execution.Thinking {
		return "", false
	}
	if m.kind != progress.Kind {
		m.kind = progress.Kind
		m.block++
	}
	return m.blockID(), true
}

// blockID identifies the currently open prose block within the attempt.
func (m *managedItems) blockID() string {
	const format = "%s:%d"
	return fmt.Sprintf(format, m.kind, m.block)
}

// command validates and runs an advertised native slash command outside ordinary turn delivery.
func (p *protocol) command(ctx context.Context, action chat.Action) error {
	if pbc, ok := p.profile.(PromptBoundCommandsProfile); ok && pbc.PromptBoundCommands() {
		return executionuc.RefusalError{Cause: executionuc.ErrStaleHandle}
	}
	if !p.sub.Managed || p.sub.Active() || action.CapabilityRevision != p.revision ||
		!p.coalescer.IsCommand(p.sessionID, action.Text) {
		return executionuc.RefusalError{Cause: executionuc.ErrStaleHandle}
	}
	cmd, cancel := context.WithTimeout(ctx, p.timeouts.Session)
	defer cancel()
	p.commandActive = true
	defer func() { p.commandActive = false }()
	nonResumable, err := p.sub.Command(cmd, p.rpc, p.sessionID, action.Text)
	if nonResumable {
		p.loss = p.withStderr(err)
	}
	return err
}

// compactionCommand resolves the optional native command shared by discovery and execution.
func (p *protocol) compactionCommand() (profile CompactionProfile, command string) {
	cp, ok := p.profile.(CompactionProfile)
	if !ok {
		return nil, ""
	}
	return cp, cp.CompactionCommand()
}

// compact runs native compaction without ordinary turn output or workflow guidance.
func (p *protocol) compact(ctx context.Context) error {
	cp, command := p.compactionCommand()
	if !p.sub.Managed || p.sub.Active() || p.sessionID == "" || command == "" {
		return executionuc.RefusalError{Cause: executionuc.ErrStaleHandle}
	}
	p.commandActive = true
	p.suppressUsage = cp.SuppressCompactionUsage()
	defer func() {
		p.commandActive = false
		p.suppressUsage = false
	}()
	classify := p.session.ClassifyTurn
	if cs, ok := p.session.(CompactionSession); ok {
		classify = cs.ClassifyCompaction
	}
	nonResumable, err := p.sub.Compact(ctx, p.rpc, p.sessionID, command, classify)
	// The RPC pump already records write failures and stream loss.
	if nonResumable {
		p.loss = p.withStderr(err)
	}
	if err == nil && p.suppressUsage {
		_ = p.emit(ctx, executionuc.NewContextUsageEvent(p.handle.request.Epoch, mo.None[execution.ContextUsage]()))
	}
	return err
}

// steer issues guidance only for the validated capabilities and a still-live managed prompt.
func (p *protocol) steer(ctx context.Context, action chat.Action, images []chat.ImageInput) error {
	// Capability publications are acknowledged by the actor before another command runs.
	// Returning stale for a revision mismatch lets the actor revalidate, not fail, the saved correction.
	if action.CapabilityRevision != p.revision {
		return executionuc.RefusalError{Cause: executionuc.ErrStaleHandle}
	}
	writeCtx, cancel := context.WithTimeout(ctx, p.timeouts.Session)
	defer cancel()
	err := p.sub.SteerManaged(writeCtx, p.sessionID, action, images)
	if errors.Is(err, framing.ErrWriteFrame) && p.loss == nil {
		p.loss = p.withStderr(err)
	}
	return err
}
