package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// handle owns the ACP subprocess and its serialized two-goroutine protocol loop.
type handle struct {
	process       *proc.Process
	proof         mo.Option[string]
	commands      chan command
	frames        chan framing.Envelope
	scanDone      chan struct{}
	done          chan struct{}
	handleCtx     context.Context
	cancel        context.CancelFunc
	effectsMu     sync.Mutex
	effectsCtx    context.Context
	cancelEffects context.CancelFunc
	request       executionuc.LaunchRequest
	events        chan<- executionuc.DriverEvent
	session       Session
	closeOnce     sync.Once
	closeErr      error
	scanErr       error // scanErr is published by closing frames.
	endErr        error // endErr is published by closing done.
}

var (
	_ executionuc.AgentHandle       = (*handle)(nil)
	_ executionuc.ManagedCommander  = (*handle)(nil)
	_ executionuc.ManagedSelector   = (*handle)(nil)
	_ executionuc.ManagedSteerer    = (*handle)(nil)
	_ executionuc.ManagedRetainable = (*handle)(nil)
)

// commandKind identifies one serialized worker operation handled by the protocol loop.
type commandKind uint8

const (
	resumeCommand    commandKind = iota // resumeCommand initializes and reopens a saved ACP session.
	submitCommand                       // submitCommand initializes/opens lazily and submits or steers a prompt.
	interruptCommand                    // interruptCommand sends session/cancel and drains up to deadline.
	openCommand
	nativeCommand
	selectCommand
	steerCommand
)

// command delivers one AgentHandle method call to the protocol-owner goroutine.
type command struct {
	ctx       context.Context
	kind      commandKind
	backendID string
	input     executionuc.Input
	open      executionuc.ManagedOpen
	action    chat.Action
	choice    chat.Selection
	result    chan commandResult
}

// commandResult carries drained events and any error back to the caller.
type commandResult struct {
	drained []executionuc.DriverEvent
	err     error
}

// startHandle starts the stdout scanner and protocol-owner goroutines for one ACP subprocess.
func startHandle(
	ctx context.Context,
	process *proc.Process,
	snapshot LaunchSnapshot,
	req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent,
	profile Profile,
	sess Session,
	thinking *thinkingCache,
	limits timeouts,
	clientVersion string,
	proof mo.Option[string],
) *handle {
	handleCtx, cancel := context.WithCancel(ctx)
	effectsCtx, cancelEffects := context.WithCancel(handleCtx)
	h := &handle{
		process:       process,
		proof:         proof,
		commands:      make(chan command),
		frames:        make(chan framing.Envelope),
		scanDone:      make(chan struct{}),
		done:          make(chan struct{}),
		handleCtx:     handleCtx,
		cancel:        cancel,
		effectsMu:     sync.Mutex{},
		effectsCtx:    effectsCtx,
		cancelEffects: cancelEffects,
		request:       req,
		events:        events,
		session:       sess,
		closeOnce:     sync.Once{},
		closeErr:      nil,
		scanErr:       nil,
		endErr:        nil,
	}
	go h.scan(handleCtx)
	go h.run(handleCtx, snapshot, profile, sess, thinking, limits, clientVersion)
	return h
}

// ConfirmResume initializes ACP and reopens the saved session before any follow-up is submitted.
func (h *handle) ConfirmResume(ctx context.Context, req executionuc.LaunchRequest) error {
	cmd := newCommand(ctx, resumeCommand)
	cmd.backendID = req.BackendID
	return h.execute(cmd).err
}

// Submit opens a new session lazily on first turn and dispatches or steers the prompt non-blockingly.
func (h *handle) Submit(ctx context.Context, input executionuc.Input, _ bool) error {
	cmd := newCommand(ctx, submitCommand)
	cmd.input = input
	return h.execute(cmd).err
}

// Command dispatches only an explicitly selected command on this session.
func (h *handle) Command(ctx context.Context, action chat.Action) error {
	cmd := newCommand(ctx, nativeCommand)
	cmd.action = action
	return h.execute(cmd).err
}

// SelectSettings waits for native readback before ordinary submission.
func (h *handle) SelectSettings(ctx context.Context, choice chat.Selection) error {
	cmd := newCommand(ctx, selectCommand)
	cmd.choice = choice
	return h.execute(cmd).err
}

// Steer dispatches concurrent mid-turn guidance when the active ACP profile supports steering.
func (h *handle) Steer(ctx context.Context, action chat.Action, images []chat.ImageInput) error {
	cmd := newCommand(ctx, steerCommand)
	cmd.action = action
	cmd.input.Images = images
	return h.execute(cmd).err
}

// Interrupt sends session/cancel and drains frames up to deadline without closing the subprocess.
func (h *handle) Interrupt(ctx context.Context) ([]executionuc.DriverEvent, error) {
	// Unblock pending authorizations and writes without stopping observation of the retiring handle.
	h.cancelCurrentEffects()
	result := h.execute(newCommand(ctx, interruptCommand))
	if result.err == nil && h.handleCtx.Err() == nil {
		h.resetEffects()
	}
	return result.drained, result.err
}

// RetainAfterStop reports whether this managed handle can safely continue after a clean Interrupt.
func (h *handle) RetainAfterStop() bool {
	return h.proof.IsSome() && h.handleCtx.Err() == nil
}

func (h *handle) currentEffectsCtx() context.Context {
	h.effectsMu.Lock()
	defer h.effectsMu.Unlock()
	return h.effectsCtx
}

func (h *handle) cancelCurrentEffects() {
	h.effectsMu.Lock()
	cancel := h.cancelEffects
	h.effectsMu.Unlock()
	cancel()
}

func (h *handle) resetEffects() {
	next, cancel := context.WithCancel(h.handleCtx)
	h.effectsMu.Lock()
	h.effectsCtx = next
	h.cancelEffects = cancel
	h.effectsMu.Unlock()
}

// Close is the single idempotent owner of subprocess teardown and profile handle-close cleanup.
func (h *handle) Close() error {
	h.closeOnce.Do(func() {
		h.cancel()
		procErr := h.process.Close()
		<-h.done
		<-h.scanDone
		h.closeErr = errors.Join(procErr, closeSession(h.session))
	})
	return h.closeErr
}

func newCommand(ctx context.Context, kind commandKind) command {
	return command{
		ctx:       ctx,
		kind:      kind,
		backendID: "",
		input:     executionuc.Input{},
		open:      executionuc.ManagedOpen{},
		action:    chat.Action{},
		choice:    chat.Selection{},
		result:    make(chan commandResult, 1),
	}
}

// execute hands one command to the protocol-owner goroutine and waits for its ordered result.
func (h *handle) execute(cmd command) commandResult {
	ctx := cmd.ctx
	select {
	case h.commands <- cmd:
		return <-cmd.result
	case <-h.done:
		return commandResult{
			drained: nil,
			err:     h.endErr,
		}
	case <-ctx.Done():
		return commandResult{
			drained: nil,
			err:     ctx.Err(),
		}
	}
}

const redactedProof = "[redacted]"

// safeError also covers stderr attached to timeouts and process exits.
func (h *handle) safeError(err error) error {
	if proof, ok := h.proof.Get(); ok && err != nil && strings.Contains(err.Error(), proof) {
		return errors.New(strings.ReplaceAll(err.Error(), proof, redactedProof))
	}
	return err
}

// scan reads LF-delimited JSON-RPC 2.0 frames from stdout, logging and tolerating non-JSON lines.
func (h *handle) scan(ctx context.Context) {
	defer close(h.scanDone)
	defer close(h.frames)
	scanner := bufio.NewScanner(h.process.Output)
	scanner.Buffer(nil, framing.MaxRPCFrame)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		// RPC errors may echo invalid registration parameters, including bridge env.
		if proof, ok := h.proof.Get(); ok && bytes.Contains(line, []byte(proof)) {
			line = bytes.ReplaceAll(line, []byte(proof), []byte(redactedProof))
		}
		var frame framing.Envelope
		if err := json.Unmarshal(line, &frame); err != nil ||
			(frame.Version != "" && frame.Version != framing.RPCVersion) {
			slog.DebugContext(ctx, "ignoring non-JSON-RPC ACP stdout line",
				slog.String("session_id", h.request.ID),
				slog.Int("bytes", len(line)),
			)
			continue
		}
		select {
		case h.frames <- frame:
		case <-ctx.Done():
			return
		}
	}
	h.scanErr = scanner.Err()
}
