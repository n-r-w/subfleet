package submission

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// UI request methods, notification severities, redaction marker, and delta event names.
const (
	uiConfirm       = "confirm"
	uiSelect        = "select"
	uiInput         = "input"
	uiEditor        = "editor"
	uiNotify        = "notify"
	noticeReadiness = "readiness"
	noticeProgress  = "progress"
	notifyWarning   = "warning"
	notifyError     = "error"
	redactedProof   = "[redacted]"
	textDelta       = "text_delta"
	thinkingDelta   = "thinking_delta"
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

// progressNotice is the launch-scoped coordinator snapshot carried in a UI notification.
type progressNotice struct {
	Type      string           `json:"type"`      // Distinguishes progress from readiness and ordinary UI notices.
	Nonce     string           `json:"nonce"`     // Launch scope.
	Waiting   mo.Option[bool]  `json:"waiting"`   // Whether the native request is parked for results.
	Subagents mo.Option[int32] `json:"subagents"` // Outstanding direct subagent observations.
	Commands  mo.Option[int32] `json:"commands"`  // Outstanding background shell commands.
}

// decodeProgressNotice reads typed telemetry without attributing unrelated notifications to a turn.
func decodeProgressNotice(message []byte) progressNotice {
	var text string
	var report progressNotice
	if json.Unmarshal(message, &text) != nil || json.Unmarshal([]byte(text), &report) != nil {
		return progressNotice{}
	}
	return report
}

// observeBackground consumes typed progress before any readiness handling.
func (s *Stream) observeBackground(ctx context.Context, t *Transport, record framing.Envelope) (bool, error) {
	if record.Type != framing.EventUI || record.Method != uiNotify {
		return false, nil
	}
	report := decodeProgressNotice(record.Message)
	if report.Type != noticeProgress {
		return false, nil
	}
	if !s.active || report.Nonce != t.managed.extension.Nonce || report.Nonce == "" {
		return true, nil
	}
	waiting, hasWaiting := report.Waiting.Get()
	subagents, hasSubagents := report.Subagents.Get()
	commands, hasCommands := report.Commands.Get()
	if !hasWaiting || !hasSubagents || !hasCommands || subagents < 0 || commands < 0 {
		return true, nil
	}
	progress := chat.BackgroundProgress{
		Waiting:   waiting,
		Subagents: subagents,
		Commands:  commands,
	}
	return true, s.emit(ctx, t, uc.NewBackgroundProgressEvent(t.epoch, s.turn.attempt, progress))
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
	isReadiness := json.Unmarshal([]byte(text), &report) == nil && report.Nonce != "" &&
		report.Type == noticeReadiness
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

// promptEcho correlates the first user message to a submitted prompt.
type promptEcho struct {
	text   string        // Expected prompt text before any Pi expansion.
	skill  nativeCommand // Verified skill, if any.
	images int           // Number of image blocks sent.
}

// managedTurn scopes item coordinates to the acknowledged attempt. Multiple
// blocks of one kind in a message share a final replacement snapshot.
type managedTurn struct {
	attempt int64      // Attempt ID owning emitted progress and settlement.
	message int        // Monotonic index incremented after each message_end event.
	answer  string     // Latest text item ID associated with the turn answer.
	input   promptEcho // Expected first user echo for an image-bearing prompt.
}

// promptOmission consumes the expected prompt echo on its first user message and reports explicit omissions.
func (turn *managedTurn) promptOmission(record framing.Envelope) string {
	input := turn.input
	if input.images == 0 {
		return ""
	}
	message, ok := decodeUserMessage(record.Message)
	if !ok || message.Role != roleUser {
		return ""
	}
	turn.input = promptEcho{}
	if len(message.Content) == 0 || message.Content[0].Type != blockText {
		return ""
	}
	count := 0
	for _, block := range message.Content[1:] {
		if block.Type == imageBlock {
			count++
		}
	}
	if count >= input.images {
		return ""
	}
	body, notes := splitImageNotes(message.Content[0].Text)
	if len(notes) > 0 && (body == input.text || input.skill.skill() &&
		matchesExpansion(input.text, input.skill.SourceInfo.Path, body)) {
		return omissionText(notes)
	}
	return ""
}

// managedProgress converts a managed stream record into normalized progress deltas or snapshots.
func (s *Stream) managedProgress(r framing.Envelope) []execution.Progress {
	switch r.Type {
	case framing.EventMessageStart:
		if omission := s.turn.promptOmission(r); omission != "" {
			return []execution.Progress{{
				Kind: execution.Diagnostic, Text: omission, Tool: "", ToolServer: "", ToolOutput: "",
				ToolID: "", Subject: "", Args: nil, Background: false, Failed: false,
			}}
		}
		return nil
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
	case framing.EventToolStart, framing.EventToolEnd, framing.EventMessageEnd, framing.EventEntryAppended:
		progress, _ := s.settlement.Observe(r, true)
		return progress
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
		if r.Type == framing.EventMessageEnd && (p.Kind == execution.Text || p.Kind == execution.Thinking) {
			// Blocks of the same kind share one item. Close it once with the complete replacement.
			if slices.ContainsFunc(progress[i+1:], func(next execution.Progress) bool { return next.Kind == p.Kind }) {
				continue
			}
			e = uc.NewBlockClosedEvent(t.epoch, s.turn.attempt, e.ItemID, mo.Some(p))
		}
		if err := s.emit(ctx, t, e); err != nil {
			return err
		}
	}
	if r.Type == framing.EventMessageEnd {
		s.turn.message++
		if usage := assistantUsage(r.Message, t.managed.window.Load()); usage.IsSome() {
			return s.emit(ctx, t, uc.NewContextUsageEvent(t.epoch, usage))
		}
	}
	return nil
}
