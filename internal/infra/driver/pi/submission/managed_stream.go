package submission

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// UI request methods, notification severities, redaction marker, and delta event names.
const (
	uiConfirm     = "confirm"
	uiSelect      = "select"
	uiInput       = "input"
	uiEditor      = "editor"
	uiNotify      = "notify"
	notifyWarning = "warning"
	notifyError   = "error"
	redactedProof = "[redacted]"
	textDelta     = "text_delta"
	thinkingDelta = "thinking_delta"
)

// managedUI reports whether a record belongs to the managed extension UI or lifecycle error path.
func managedUI(record framing.Envelope) bool {
	return record.Type == framing.EventUI ||
		record.Type == framing.EventExtensionError && record.Event != framing.ExtensionCommandEvent
}

// record sanitizes, logs, and retains a warning or error notice until startup completes.
func (d *startupDiagnostics) record(ctx context.Context, severity, message string) {
	message = d.sanitize(message)
	d.mu.Lock()
	if !d.finished {
		const notice = "Pi startup %s: %s"
		d.notices = append(d.notices, fmt.Sprintf(notice, severity, message))
	}
	d.mu.Unlock()

	slog.WarnContext(ctx, "Pi startup notification", "severity", severity, "message", message)
}

// observeUI accepts only a launch-scoped readiness report. Unrelated notices
// are not instructions, readiness evidence or proof of execution.
func (m *managedSession) observeUI(ctx context.Context, record framing.Envelope) error {
	if record.Type == framing.EventExtensionError {
		return fmt.Errorf(
			"managed Pi extension %s failed during %s: %s",
			record.ExtensionPath,
			record.Event,
			record.Error,
		)
	}
	switch record.Method {
	case uiConfirm, uiSelect, uiInput, uiEditor:
		return fmt.Errorf("unsupported interactive Pi request: %s", record.Method)
	case uiNotify:
		var text string
		if json.Unmarshal(record.Message, &text) == nil {
			return m.observeNotice(ctx, record.NotifyType, text)
		}
	}
	return nil
}

// observeNotice validates readiness reports by nonce and records warning/error notifications.
func (m *managedSession) observeNotice(ctx context.Context, severity, text string) error {
	var report readiness
	isReadiness := json.Unmarshal([]byte(text), &report) == nil && report.Nonce != ""
	if isReadiness && report.Nonce != m.extension.Nonce {
		return errors.New("wrong Pi extension readiness nonce")
	}
	if severity == notifyWarning || severity == notifyError {
		m.startup.record(ctx, severity, text)
	} else if isReadiness {
		select {
		case m.ready <- report:
		default:
		}
	}
	return nil
}

// managedTurn scopes item coordinates to the acknowledged attempt. Multiple
// blocks of one kind in a message share a final replacement snapshot.
type managedTurn struct {
	attempt int64  // Attempt ID owning emitted progress and settlement.
	message int    // Monotonic index incremented after each message_end event.
	answer  string // Latest text item ID associated with the turn answer.
}

// managedProgress converts a managed stream record into normalized progress deltas or snapshots.
func (s *Stream) managedProgress(r framing.Envelope) []execution.Progress {
	switch r.Type {
	case framing.EventMessageUpdate:
		var p execution.Progress
		switch r.Update.Type {
		case textDelta:
			p.Kind = execution.Text
		case thinkingDelta:
			p.Kind = execution.Thinking
		default:
			return nil
		}
		p.Text = r.Update.Delta
		return []execution.Progress{p}
	case framing.EventToolStart:
		return []execution.Progress{{
			Kind: execution.ToolCall, ToolID: r.ToolCallID, Tool: r.ToolName,
			Text: "", Failed: false, Args: nil, Subject: "", ToolServer: "", ToolOutput: "",
		}}
	case framing.EventToolUpdate, framing.EventToolEnd, framing.EventMessageEnd:
		return s.settlement.Observe(r)
	default:
		return nil
	}
}

// observeManaged emits item-scoped progress updates and advances the message index on message_end.
func (s *Stream) observeManaged(ctx context.Context, t *Transport, r framing.Envelope) error {
	var text, thinking []string
	progress := s.managedProgress(r)
	for i := range progress {
		p := progress[i]
		switch p.Kind {
		case execution.Text:
			text = append(text, p.Text)
			p.Text = strings.Join(text, "\n")
		case execution.Thinking:
			thinking = append(thinking, p.Text)
			p.Text = strings.Join(thinking, "\n")
		case execution.ToolCall, execution.ToolResult, execution.Diagnostic:
		}
		e := uc.NewOutputEvent(t.epoch, p).ForAttempt(s.turn.attempt)
		e.Delta = r.Type == framing.EventMessageUpdate
		const messageID = "%s:%d"
		e.ItemID = fmt.Sprintf(messageID, p.Kind, s.turn.message)
		if p.ToolID != "" {
			e.ItemID = string(p.Kind) + ":" + p.ToolID
		}
		if p.Kind == execution.Text {
			s.turn.answer = e.ItemID
		}
		if err := s.emit(ctx, t, e); err != nil {
			return err
		}
	}
	if r.Type == framing.EventMessageEnd {
		s.turn.message++
	}
	return nil
}
