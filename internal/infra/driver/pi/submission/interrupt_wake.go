package submission

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"sync"

	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
)

// interruptWake is the independent prompt correlation attached to a managed abort.
type interruptWake struct {
	command framing.Command  // Wire command written immediately after native abort.
	source  string           // Pi's extension_error path for the private command.
	reply   chan struct{}    // Buffered one-shot companion acknowledgment.
	seen    bool             // Reader-owned duplicate detection.
	lost    chan struct{}    // Closed on reader loss, independent of both acknowledgments.
	mu      sync.Mutex       // Protects failures from the ordered reader and interrupt worker.
	failure error            // Command and acknowledgment failures in arrival order.
	loss    *readerLossError // Original terminal reader cause and event.
}

// newInterruptWake creates the companion without sending it separately.
func newInterruptWake(name string) (*interruptWake, error) {
	companion, err := newRPCCall(framing.CommandPrompt, "/"+name, "", extensionCommandPrefix+name)
	if err != nil {
		return nil, err
	}
	return &interruptWake{
		command: companion.command,
		source:  companion.source,
		reply:   make(chan struct{}, 1),
		seen:    false,
		lost:    make(chan struct{}),
		mu:      sync.Mutex{},
		failure: nil,
		loss:    nil,
	}, nil
}

// route intercepts the companion response and command errors before ordinary stream dispatch.
func (w *interruptWake) route(record framing.Envelope, line []byte) bool {
	switch {
	case record.Type == framing.EventResponse && record.ID == w.command.ID:
		if !w.seen {
			w.seen = true
			w.record(validateWakeReply(line))
			w.reply <- struct{}{}
		}
		return true
	case record.Type == framing.EventExtensionError && record.Event == framing.ExtensionCommandEvent &&
		record.ExtensionPath == w.source:
		w.record(fmt.Errorf("private Pi wake command failed: %s", record.Error))
		return true
	default:
		return false
	}
}

// validateWakeReply requires a handled prompt, never a new or queued turn.
func validateWakeReply(line []byte) error {
	var ack framing.Acknowledgment
	if err := json.Unmarshal(line, &ack); err != nil {
		return fmt.Errorf("decode private Pi wake acknowledgment: %w", err)
	}
	if ack.Success == nil || !*ack.Success || ack.Command == nil || *ack.Command != framing.CommandPrompt ||
		ack.Data.Disposition != framing.DispositionHandled {
		return joinDiagnostic(errors.New("private Pi wake command was not acknowledged as handled"), ack.Error)
	}
	return nil
}

// record retains unsuccessful replies in their wire order, before releasing either acknowledgment.
func (w *interruptWake) record(err error) {
	if err == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failure = errors.Join(w.failure, err)
}

// lose latches the reader error even if either buffered acknowledgment is already occupied.
func (w *interruptWake) lose(loss *readerLossError) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.loss == nil {
		w.loss = loss
		close(w.lost)
	}
}

// cause returns any observed reply errors and the independent reader error.
func (w *interruptWake) cause() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.loss != nil {
		return errors.Join(w.failure, w.loss)
	}
	return w.failure
}

// await keeps the existing native abort drain and waits for the companion in either order.
func (w *interruptWake) await(ctx context.Context, abort <-chan error) error {
	var wake <-chan struct{} = w.reply
	for abort != nil || wake != nil {
		select {
		case <-abort:
			abort = nil
		case <-wake:
			wake = nil
		case <-w.lost:
			return w.cause()
		case <-ctx.Done():
			err := fmt.Errorf("wait for Pi abort and wake acknowledgments or drain: %w", ctx.Err())
			return errors.Join(w.cause(), err)
		}
	}
	return w.cause()
}
