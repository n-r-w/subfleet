package codex

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// handle owns the native process and its serialized protocol loop.
type handle struct {
	process  *common.Process
	commands chan command
	frames   chan envelope
	scanDone chan struct{}
	done     chan struct{}
	cancel   context.CancelFunc
	request  session.LaunchRequest
	events   chan<- session.DriverEvent
	scanErr  error // scanErr is published by closing frames.
	endErr   error // endErr is published by closing done.
}

var _ session.AgentHandle = (*handle)(nil)

// AttachHint reports that a pipe-based conversation has no terminal target.
func (*handle) AttachHint() state.AttachHint { return state.AttachHint{} }

// command holds one worker operation and an ordered reply after its observations.
type command struct {
	ctx    context.Context
	kind   commandKind
	value  string
	result chan commandResult
}

// commandKind identifies which operation the protocol loop owns.
type commandKind uint8

const (
	resumeCommand    commandKind = iota // resumeCommand negotiates and verifies a saved thread.
	submitCommand                       // submitCommand acquires as needed and submits the prompt.
	interruptCommand                    // interruptCommand drains an identified active turn.
)

// commandResult carries the final drain and original cause back to the worker.
type commandResult struct {
	drained []session.DriverEvent
	err     error
}

// protocol is the sole owner of RPC correlation, native identity and emitted event order.
type protocol struct {
	handle    *handle
	plan      launchSnapshot
	nextID    uint64
	thread    string
	active    observedTurn
	seen      map[string]struct{}
	uncertain error
	loss      error
	draining  bool
	drained   []session.DriverEvent
}

// startHandle starts the stdout decoder and the protocol owner for one process.
func startHandle(
	ctx context.Context, process *common.Process, plan launchSnapshot, req session.LaunchRequest,
	events chan<- session.DriverEvent,
) *handle {
	ctx, cancel := context.WithCancel(ctx)
	h := &handle{
		process:  process,
		commands: make(chan command),
		frames:   make(chan envelope),
		scanDone: make(chan struct{}),
		done:     make(chan struct{}),
		cancel:   cancel,
		request:  req,
		events:   events,
		scanErr:  nil,
		endErr:   nil,
	}
	go h.scan(ctx)
	go h.run(ctx, plan)
	return h
}

// ConfirmResume acquires only the saved native thread before any follow-up is submitted.
func (h *handle) ConfirmResume(ctx context.Context, req session.LaunchRequest) error {
	return h.execute(ctx, resumeCommand, req.BackendID).err
}

// Submit returns only after a correlated response commits acceptance or failure.
func (h *handle) Submit(ctx context.Context, prompt string, _ bool) error {
	return h.execute(ctx, submitCommand, prompt).err
}

// Interrupt drains final observations separately from its control acknowledgment.
func (h *handle) Interrupt(ctx context.Context) ([]session.DriverEvent, error) {
	result := h.execute(ctx, interruptCommand, "")
	return result.drained, result.err
}

// Close cancels dispatch and releases the exact owned process and pipes.
func (h *handle) Close() error {
	h.cancel()
	err := h.process.Close()
	<-h.done
	<-h.scanDone
	return err
}

// execute hands a command to its owner and waits for its bounded, ordered return.
func (h *handle) execute(ctx context.Context, kind commandKind, value string) commandResult {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	cmd := command{
		ctx:    ctx,
		kind:   kind,
		value:  value,
		result: make(chan commandResult, 1),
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

// scan decodes LF-framed Codex messages and skips stdout that is not a JSON-RPC envelope.
func (h *handle) scan(ctx context.Context) {
	defer close(h.scanDone)
	defer close(h.frames)
	scanner := bufio.NewScanner(h.process.Output)
	scanner.Buffer(nil, maxRPCFrame)
	for scanner.Scan() {
		var frame envelope
		if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil ||
			(frame.Version != "" && frame.Version != rpcVersion) {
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

// run keeps observation active even when the session worker is idle.
func (h *handle) run(ctx context.Context, plan launchSnapshot) {
	defer close(h.done)
	s := protocol{
		handle:    h,
		plan:      plan,
		nextID:    0,
		thread:    "",
		active:    observedTurn{},
		seen:      make(map[string]struct{}),
		uncertain: nil,
		loss:      nil,
		draining:  false,
		drained:   nil,
	}
	for s.loss == nil && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case frame, open := <-h.frames:
			if open {
				s.dispatchIdle(ctx, frame)
			} else {
				s.loss = h.process.ExitCause(ctx, h.scanErr)
			}
			s.reportLoss(ctx)
		case cmd := <-h.commands:
			var err error
			switch cmd.kind {
			case resumeCommand:
				err = s.acquire(cmd.ctx, cmd.value)
			case submitCommand:
				err = s.submit(ctx, cmd.ctx, cmd.value)
			case interruptCommand:
				s.draining = true
				err = s.interrupt(cmd.ctx)
			}
			s.reportLoss(ctx)
			cmd.result <- commandResult{
				drained: s.drained,
				err:     err,
			}
			s.draining, s.drained = false, nil
		}
	}
	h.endErr = errors.Join(s.loss, ctx.Err())
}

// dispatchIdle treats an unrecoverable server-request response fault as loss of the protocol.
func (s *protocol) dispatchIdle(ctx context.Context, frame envelope) {
	if err := s.dispatch(ctx, frame, s.observer(ctx)); err != nil && s.loss == nil && ctx.Err() == nil {
		s.loss = err
	}
}

// receive drains a frame or reports EOF with the underlying process or pipe diagnosis.
func (s *protocol) receive(ctx context.Context, writeFault error) (envelope, error) {
	select {
	case frame, open := <-s.handle.frames:
		if open {
			return frame, nil
		}
		s.loss = errors.Join(s.handle.process.ExitCause(ctx, s.handle.scanErr), writeFault)
		return envelope{}, s.loss
	case <-ctx.Done():
		return envelope{}, errors.Join(ctx.Err(), writeFault)
	}
}

// reportLoss publishes a stream fault after the command has processed its earlier frames.
func (s *protocol) reportLoss(ctx context.Context) {
	if s.loss == nil {
		return
	}
	event := session.NewObservationLostEvent(s.handle.request.Epoch, s.loss)
	if _, reaped := errors.AsType[common.ProcessExitError](s.loss); reaped {
		event = session.NewExitEvent(s.handle.request.Epoch, s.loss)
	}
	_ = s.emit(ctx, event)
}

// emit preserves order through the live event stream or the explicit stop drain.
func (s *protocol) emit(ctx context.Context, event session.DriverEvent) error {
	if s.draining {
		s.drained = append(s.drained, event)
		return nil
	}
	return event.Publish(ctx, s.handle.events)
}
