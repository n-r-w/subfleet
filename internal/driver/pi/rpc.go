package pi

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	rpcPrompt              = "prompt"          // rpcPrompt submits a first prompt.
	rpcResponse            = "response"        // rpcResponse acknowledges a command by ID.
	rpcMessageEnd          = "message_end"     // rpcMessageEnd exposes a complete assistant or tool message.
	rpcExtensionError      = "extension_error" // rpcExtensionError reports an extension failure.
	extensionCommandEvent  = "command"         // extensionCommandEvent identifies a command handler failure.
	extensionCommandPrefix = "command:"        // extensionCommandPrefix scopes the native error to its command.
	rpcSettled             = "agent_settled"   // rpcSettled denotes the terminal outcome.
	dispositionQueued      = "queued"          // dispositionQueued means Pi queued input on an existing run.
	dispositionHandled     = "handled"         // dispositionHandled means Pi did not start or queue work.
	ackTimeout             = 30 * time.Second  // ackTimeout bounds writes and acknowledgment waits.
	maxRPCFrame            = 16 * 1024 * 1024  // maxRPCFrame bounds memory for one incoming JSONL record.
)

// promptCommand is the first-turn JSONL request sent to Pi.
type promptCommand struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Message string `json:"message"`
}

// envelope selects a single protocol record without decoding unrelated payloads.
type envelope struct {
	Type          string         `json:"type"`
	ID            string         `json:"id"`
	Message       jsontext.Value `json:"message"`
	Aborted       bool           `json:"aborted"`
	ExtensionPath string         `json:"extensionPath"`
	Event         string         `json:"event"`
	Error         string         `json:"error"`
}

// acknowledgment keeps missing success distinct from an explicit refusal.
type acknowledgment struct {
	Command *string      `json:"command"`
	Success *bool        `json:"success"`
	Error   string       `json:"error"`
	Data    responseData `json:"data"`
}

// responseData holds Pi's reported delivery disposition.
type responseData struct {
	Disposition string `json:"disposition"`
}

// Submit writes the first prompt once, after the actor commits the input attempt.
func (h *handle) Submit(ctx context.Context, prompt string) error {
	ctx, cancel := context.WithTimeout(ctx, ackTimeout)
	defer cancel()
	data, err := json.Marshal(
		promptCommand{Type: rpcPrompt, ID: h.commandID, Message: prompt},
	)
	if err != nil {
		return fmt.Errorf("encode Pi prompt: %w", err)
	}
	until, _ := ctx.Deadline()
	if deadlineErr := h.stdin.SetWriteDeadline(until); deadlineErr != nil {
		return fmt.Errorf("set Pi prompt write deadline: %w", deadlineErr)
	}
	if barrierErr := session.NewBarrierEvent(session.InputSent, h.epoch).Publish(ctx, h.events); barrierErr != nil {
		return barrierErr
	}
	if cancelErr := ctx.Err(); cancelErr != nil {
		return cancelErr
	}
	if slash, ok := strings.CutPrefix(prompt, "/"); ok {
		name, _, _ := strings.Cut(slash, " ")
		source := extensionCommandPrefix + name
		h.commandSource.Store(&source)
	}
	if writeErr := h.writePrompt(ctx, append(data, '\n')); writeErr != nil {
		return writeErr
	}
	select {
	case ackErr := <-h.ack:
		return ackErr
	case <-ctx.Done():
		return fmt.Errorf("wait for Pi prompt acknowledgment: %w", ctx.Err())
	}
}

// writePrompt unblocks a pending pipe write on cancellation and retains an early process exit.
func (h *handle) writePrompt(ctx context.Context, data []byte) error {
	stop := context.AfterFunc(ctx, func() { _ = h.stdin.SetWriteDeadline(time.Now()) })
	defer stop()
	if _, err := h.stdin.Write(data); err != nil {
		cause := fmt.Errorf("write Pi prompt: %w", err)
		if errors.Is(err, syscall.EPIPE) {
			return errors.Join(cause, h.waitForExit(ctx))
		}
		return errors.Join(cause, ctx.Err())
	}
	return nil
}

// readProtocol is the only post-input event source and orders acceptance before output.
func (h *handle) readProtocol(ctx context.Context) {
	defer close(h.readerDone)
	scanner := bufio.NewScanner(h.stdout)
	scanner.Buffer(nil, maxRPCFrame)
	var turn observation
	accepted, settled := false, false
	var diagnostic string
	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		var record envelope
		line := scanner.Bytes()
		if err := json.Unmarshal(line, &record); err != nil {
			continue
		}
		if !accepted {
			switch {
			case record.Type == rpcResponse && record.ID == h.commandID:
				ackErr := h.acceptPrompt(ctx, line, diagnostic)
				h.ack <- ackErr
				if ackErr != nil {
					return
				}
				accepted = true
			case h.isCommandDiagnostic(record):
				diagnostic = record.Error
			}
			continue
		}
		if settled {
			continue
		}
		var publishErr error
		settled, publishErr = h.observeRecord(ctx, record, &turn)
		if publishErr != nil {
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	h.publishExit(ctx, scanner.Err())
}

// acceptPrompt commits a successful correlated acknowledgment before observing turn events.
func (h *handle) acceptPrompt(ctx context.Context, line []byte, diagnostic string) error {
	if err := decodeAcknowledgment(line, diagnostic); err != nil {
		return err
	}
	return session.NewBarrierEvent(session.TurnAccepted, h.epoch).Publish(ctx, h.events)
}

// isCommandDiagnostic checks the native command name and event before retaining pre-acknowledgment text.
func (h *handle) isCommandDiagnostic(record envelope) bool {
	source := h.commandSource.Load()
	return source != nil && record.Type == rpcExtensionError && record.Event == extensionCommandEvent &&
		record.ExtensionPath == *source && record.Error != ""
}

// observeRecord publishes normalized progress or the single terminal outcome.
func (h *handle) observeRecord(ctx context.Context, record envelope, turn *observation) (bool, error) {
	switch record.Type {
	case rpcMessageEnd:
		m, ok := decodeMessage(record.Message)
		if !ok {
			return false, nil
		}
		for _, progress := range turn.observe(m) {
			if err := session.NewOutputEvent(h.epoch, progress).Publish(ctx, h.events); err != nil {
				return false, err
			}
		}
	case rpcSettled:
		failure := turn.failure
		if record.Aborted && failure == nil {
			failure = errors.New("backend Pi reported an aborted turn")
		}
		result := session.Settlement{Response: turn.text, Failure: failure}
		return true, session.NewSettlementEvent(h.epoch, result).Publish(ctx, h.events)
	}
	return false, nil
}

// decodeMessage accepts complete Pi messages, not unrelated or malformed records.
func decodeMessage(raw jsontext.Value) (message, bool) {
	var m message
	err := json.Unmarshal(raw, &m)
	return m, err == nil
}

// publishExit collects a natural exit's actual status and stderr before notifying the actor.
func (h *handle) publishExit(ctx context.Context, readErr error) {
	if readErr != nil {
		_ = session.NewExitEvent(h.epoch, fmt.Errorf("read Pi RPC output: %w", readErr)).Publish(ctx, h.events)
		return
	}
	_ = session.NewExitEvent(h.epoch, h.waitForExit(ctx)).Publish(ctx, h.events)
}

// waitForExit allows the process to report its original exit before treating a closed pipe as a fault.
func (h *handle) waitForExit(ctx context.Context) error {
	timer := time.NewTimer(exitDrain)
	defer timer.Stop()
	select {
	case <-h.exited:
		// The actual exit is known; collect the diagnostics reader's bounded drain.
	case <-timer.C:
		return errors.New("RPC pipe closed without a Pi exit status")
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-h.processDone:
		return h.exitErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// decodeAcknowledgment distinguishes known refusal from an invalid correlated response.
func decodeAcknowledgment(line []byte, diagnostic string) error {
	var ack acknowledgment
	if err := json.Unmarshal(line, &ack); err != nil {
		cause := fmt.Errorf("invalid Pi prompt acknowledgment: %w", err)
		var detail struct {
			Error string `json:"error"`
		}
		if decodeErr := json.Unmarshal(line, &detail); decodeErr == nil && detail.Error != "" {
			return errors.Join(cause, errors.New(detail.Error))
		}
		return cause
	}
	if ack.Success == nil || (ack.Command != nil && *ack.Command != rpcPrompt) {
		cause := errors.New("invalid Pi acknowledgment: expected prompt command and a boolean success")
		if ack.Error != "" {
			cause = errors.Join(cause, errors.New(ack.Error))
		}
		return cause
	}
	if !*ack.Success {
		return session.RefusalError{
			Cause: errors.New(cmp.Or(ack.Error, "Pi rejected the prompt without an error message")),
		}
	}
	if ack.Data.Disposition == dispositionQueued {
		cause := errors.New("backend Pi queued the prompt without starting a managed turn")
		if ack.Error != "" {
			cause = errors.Join(cause, errors.New(ack.Error))
		}
		return session.QueuedInputError{Cause: cause}
	}
	if ack.Data.Disposition == dispositionHandled {
		cause := errors.New("backend Pi handled the prompt without starting or queuing a turn")
		if ack.Error != "" {
			cause = errors.Join(cause, errors.New(ack.Error))
		}
		if diagnostic != "" && diagnostic != ack.Error {
			cause = errors.Join(cause, errors.New(diagnostic))
		}
		return session.HandledInputError{Cause: cause}
	}
	return nil
}
