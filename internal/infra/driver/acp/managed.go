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
	h, err := s.start(ctx, prepared, open.Request, events, mo.Some(open.Proof))
	if h == nil {
		return nil, err
	}
	if err == nil {
		cmd := newCommand(ctx, openCommand)
		cmd.open = open
		err = h.execute(cmd).err
	}
	if err == nil {
		err = awaitBridge(ctx, s.timeouts.Session, open)
	}
	if err != nil {
		return nil, errors.Join(err, h.Close())
	}
	return h, nil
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
	p.sub.NativePrompt = native && (system != nil || meta != nil)
	retrying := false
	if saved == "" {
		fresh := func(ctx context.Context) (handshake.SessionResult, error) {
			attempt, cancel := context.WithTimeout(ctx, p.timeouts.Session)
			defer cancel()
			if authErr := authorizePreparation(attempt, open.Request, p.handle.events); authErr != nil {
				return handshake.SessionResult{}, authErr
			}
			if retrying {
				if retryErr := p.resetManagedHandshake(open, &server); retryErr != nil {
					return handshake.SessionResult{}, retryErr
				}
			}
			retrying = true
			return handshake.OpenSession(attempt, p.rpc, open.Request.PhysicalCWD, system, meta, server)
		}
		_, err = p.openAndApply(ctx, fresh, p.applyManagedSession)
		return err
	}
	resume := func(ctx context.Context) (handshake.SessionResult, error) {
		attempt, cancel := context.WithTimeout(ctx, p.timeouts.Session)
		defer cancel()
		if authErr := authorizePreparation(attempt, open.Request, p.handle.events); authErr != nil {
			return handshake.SessionResult{}, authErr
		}
		if retrying {
			if retryErr := p.resetManagedHandshake(open, &server); retryErr != nil {
				return handshake.SessionResult{}, retryErr
			}
		}
		retrying = true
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
	_, err = p.openAndApply(ctx, resume, p.applyManagedSession)
	return err
}

// resetManagedHandshake invalidates both inventories even when resume reuses the native ID.
func (p *protocol) resetManagedHandshake(open executionuc.ManagedOpen, server *handshake.MCPServer) error {
	p.coalescer.ResetCommands()
	if open.RetryProof == nil {
		return errors.New("ACP startup retry requires a fresh bridge proof")
	}
	proof, ok := open.RetryProof()
	if !ok {
		return errors.New("ACP startup retry requires an active bridge binding")
	}
	server.Env[0].Value = proof
	return nil
}

// applyManagedSession applies saved settings, probes model thinking tiers, and publishes BackendBound.
func (p *protocol) applyManagedSession(ctx context.Context, result handshake.SessionResult) error {
	launch, cancel := context.WithTimeout(ctx, p.timeouts.Session)
	defer cancel()
	p.sessionID = result.SessionID
	if usage, ok := p.pendingUsage[p.sessionID]; ok {
		_ = p.emit(launch, executionuc.NewContextUsageEvent(p.handle.request.Epoch, mo.Some(usage)))
	}
	p.pendingUsage = nil
	p.options = result.ConfigOptions
	choice := chat.Selection{
		Model:    p.snapshot.Model,
		Thinking: p.snapshot.Thinking,
	}
	if settingsErr := p.applySettings(launch, p.call, choice); settingsErr != nil {
		return settingsErr
	}
	p.refreshModelThinking(launch)
	p.sub.SupportsSteering = p.profile.SupportsSteering(p.caps)
	if publishErr := p.publishCapabilities(launch); publishErr != nil {
		return publishErr
	}
	bound := executionuc.NewBackendBoundEvent(p.handle.request.Epoch, p.sessionID)
	return p.emit(launch, bound.ForAttempt(p.handle.request.AttemptID))
}

// managedItems identifies contiguous blocks within one attempt, including
// the last answer that a successful terminal snapshot replaces.
type managedItems struct {
	// kind is the output kind of the current contiguous block.
	kind execution.OutputKind
	// block is the 1-based counter incremented on each output kind transition.
	block int
	// answer records the ItemID of the most recent text block for terminal replacement.
	answer string
}

// scopeManaged assigns attempt and stable item IDs to managed output and settlement events.
func (p *protocol) scopeManaged(event *executionuc.DriverEvent) {
	if event.Kind == executionuc.GuidedInputSent {
		p.items = managedItems{}
		return
	}
	if event.Kind == executionuc.SteeringDelivered {
		p.items.kind = ""
		return
	}
	if event.Kind != executionuc.Output && event.Kind != executionuc.TurnSettled {
		return
	}
	event.AttemptID = p.sub.AttemptID()
	if progress, ok := event.Progress.Get(); ok {
		event.ItemID, event.Delta = p.items.output(progress)
		return
	}
	if result, ok := event.Result.Get(); ok && result.Failure == nil && !result.Stopped {
		// Classification uses the whole turn, but earlier blocks already have their own items.
		event.ItemID = p.items.answer
		result.Response = p.coalescer.LastAnswer()
		event.Result = mo.Some(result)
	}
}

// output assigns a deterministic item ID and delta flag for one managed progress event.
func (m *managedItems) output(progress execution.Progress) (id string, delta bool) {
	if m.kind != progress.Kind {
		m.kind = progress.Kind
		m.block++
	}
	if progress.ToolID != "" {
		return string(progress.Kind) + ":" + progress.ToolID, false
	}
	if m.kind != execution.Text && m.kind != execution.Thinking {
		return "", false
	}
	const blockID = "%s:%d"
	id = fmt.Sprintf(blockID, m.kind, m.block)
	if m.kind == execution.Text {
		m.answer = id
	}
	return id, true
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
		_ = p.emit(ctx, executionuc.NewContextUsageEvent(p.handle.request.Epoch, mo.None[chat.ContextUsage]()))
	}
	return err
}

// steer validates capability revision and dispatches concurrent managed mid-turn guidance.
func (p *protocol) steer(ctx context.Context, action chat.Action, images []chat.ImageInput) error {
	if !p.sub.Managed || !p.sub.SupportsSteering || action.CapabilityRevision != p.revision {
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
