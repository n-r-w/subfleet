package acp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

const (
	serverName    = "subfleet"
	bridgeCommand = "mcp"
	urlFlag       = "--url"
	discoveryTool = "init"
)

// OpenManaged starts the protocol without user input. An empty inherited binding
// suppresses installed hooks and rejects unrelated bridges: only the injected
// session server receives the actual proof and can satisfy discovery.
func (s *Service) OpenManaged(
	ctx context.Context,
	prepared executionuc.PreparedLaunch,
	open executionuc.ManagedOpen,
	events chan<- executionuc.DriverEvent,
) (executionuc.AgentHandle, error) {
	if open.Proof == "" || open.DaemonURL == "" || open.ListedTools == nil || open.Guidance == "" {
		return nil, errors.New("missing managed ACP bridge or guidance")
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

// One discovery signal belongs to exactly one managed open. A failed launch
// must retry under a fresh binding, not reuse an earlier session/new listing.
func (p *protocol) openManaged(ctx context.Context, open executionuc.ManagedOpen) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve Subfleet bridge: %w", err)
	}
	server := handshake.MCPServer{
		Name:    serverName,
		Command: exe,
		Args:    []string{bridgeCommand, urlFlag, open.DaemonURL},
		Env:     []handshake.Variable{{Name: env.ManagedProofEnv, Value: open.Proof}},
	}
	if initErr := p.initialize(ctx); initErr != nil {
		return initErr
	}
	launch, cancel := context.WithTimeout(ctx, p.timeouts.Session)
	defer cancel()
	saved := open.Request.BackendID
	p.snapshot.Instructions = open.Guidance
	system, meta, native := p.resolveInstructionDelivery(saved != "")
	var result handshake.SessionResult
	if saved == "" {
		result, err = handshake.OpenSession(launch, p.call, open.Request.PhysicalCWD, system, meta, server)
	} else {
		result, err = handshake.ResumeSession(
			launch,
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
	if err != nil {
		return err
	}
	p.sessionID = result.SessionID
	p.sub.NativePrompt = native && (system != nil || meta != nil)
	p.options = result.ConfigOptions
	choice := chat.Selection{
		Model:    p.snapshot.Model,
		Thinking: p.snapshot.Thinking,
	}
	if settingsErr := p.applySettings(launch, p.call, choice); settingsErr != nil {
		return settingsErr
	}
	if publishErr := p.publishCapabilities(launch); publishErr != nil {
		return publishErr
	}
	bound := executionuc.NewBackendBoundEvent(open.Request.Epoch, p.sessionID)
	return p.emit(launch, bound.ForAttempt(open.Request.AttemptID))
}

func (p *protocol) command(ctx context.Context, action chat.Action) error {
	if !p.sub.Managed || p.sub.Active() || action.CapabilityRevision != p.revision ||
		!p.coalescer.IsCommand(p.sessionID, action.Text) || chat.Reserved(action.Text) {
		return executionuc.RefusalError{Cause: executionuc.ErrStaleHandle}
	}
	cmd, cancel := context.WithTimeout(ctx, p.timeouts.Session)
	defer cancel()
	p.commandActive = true
	defer func() { p.commandActive = false }()
	return p.sub.Command(cmd, p.rpc, p.sessionID, action.Text)
}
