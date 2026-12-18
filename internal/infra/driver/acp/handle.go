package acp

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"sync"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// handle owns the ACP subprocess and its serialized two-goroutine protocol loop.
type handle struct {
	process       *proc.Process
	commands      chan command
	frames        chan framing.Envelope
	scanDone      chan struct{}
	done          chan struct{}
	cancel        context.CancelFunc
	cancelEffects context.CancelFunc
	request       executionuc.LaunchRequest
	events        chan<- executionuc.DriverEvent
	session       Session
	closeOnce     sync.Once
	closeErr      error
	scanErr       error // scanErr is published by closing frames.
	endErr        error // endErr is published by closing done.
}

var _ executionuc.AgentHandle = (*handle)(nil)

// commandKind identifies one serialized worker operation handled by the protocol loop.
type commandKind uint8

const (
	resumeCommand    commandKind = iota // resumeCommand initializes and reopens a saved ACP session.
	submitCommand                       // submitCommand initializes/opens lazily and submits or steers a prompt.
	interruptCommand                    // interruptCommand sends session/cancel and drains up to deadline.
)

// command delivers one AgentHandle method call to the protocol-owner goroutine.
type command struct {
	ctx       context.Context
	kind      commandKind
	backendID string
	input     executionuc.Input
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
	limits timeouts,
	clientVersion string,
) *handle {
	handleCtx, cancel := context.WithCancel(ctx)
	effectsCtx, cancelEffects := context.WithCancel(handleCtx)
	h := &handle{
		process:       process,
		commands:      make(chan command),
		frames:        make(chan framing.Envelope),
		scanDone:      make(chan struct{}),
		done:          make(chan struct{}),
		cancel:        cancel,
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
	go h.run(handleCtx, effectsCtx, snapshot, profile, sess, limits, clientVersion)
	return h
}

// ConfirmResume initializes ACP and reopens the saved session before any follow-up is submitted.
func (h *handle) ConfirmResume(ctx context.Context, req executionuc.LaunchRequest) error {
	return h.execute(ctx, resumeCommand, req.BackendID, executionuc.Input{}).err
}

// Submit opens a new session lazily on first turn and dispatches or steers the prompt non-blockingly.
func (h *handle) Submit(ctx context.Context, input executionuc.Input, _ bool) error {
	return h.execute(ctx, submitCommand, "", input).err
}

// Interrupt sends session/cancel and drains frames up to deadline without closing the subprocess.
func (h *handle) Interrupt(ctx context.Context) ([]executionuc.DriverEvent, error) {
	// Unblock pending authorizations and writes without stopping observation of the retiring handle.
	h.cancelEffects()
	result := h.execute(ctx, interruptCommand, "", executionuc.Input{})
	return result.drained, result.err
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

// execute hands one command to the protocol-owner goroutine and waits for its ordered result.
func (h *handle) execute(
	ctx context.Context,
	kind commandKind,
	backendID string,
	input executionuc.Input,
) commandResult {
	cmd := command{
		ctx:       ctx,
		kind:      kind,
		backendID: backendID,
		input:     input,
		result:    make(chan commandResult, 1),
	}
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
		var frame framing.Envelope
		if err := json.Unmarshal(line, &frame); err != nil ||
			(frame.Version != "" && frame.Version != framing.RPCVersion) {
			slog.DebugContext(ctx, "ignoring non-JSON-RPC ACP stdout line",
				slog.String("session_id", h.request.ID),
				slog.String("line", string(line)),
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
