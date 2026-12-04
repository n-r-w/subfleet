package watch

import (
	"cmp"
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/n-r-w/subfleet-go/api/operator"
	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

const (
	promptHeading   = "▸  Prompt · Turn %d" // promptHeading labels the recorded prompt and its turn.
	answerHeading   = "●  Assistant"        // answerHeading labels Markdown output.
	thinkingHeading = "∴  Thinking"         // thinkingHeading labels backend reasoning.
	toolWaiting     = "○  %s"               // toolWaiting marks a tool without a recorded result.
	toolSucceeded   = "✓  %s"               // toolSucceeded marks a completed tool call.
	toolFailed      = "×  %s failed"        // toolFailed marks a failed tool call.
	toolFallback    = "Tool"                // toolFallback labels an unnamed tool.
)

// eventPayload selects the displayable facts from a normalized Operator journal record.
type eventPayload struct {
	Prompt   string            `json:"prompt"`
	Kind     state.OutputKind  `json:"kind"`
	Text     string            `json:"text"`
	Tool     string            `json:"tool"`
	ToolID   string            `json:"tool_id"`
	Failed   bool              `json:"is_error"`
	Outcome  state.Outcome     `json:"outcome"`
	Response string            `json:"response"`
	Detail   string            `json:"detail"`
	Failure  *operator.Failure `json:"failure"`
}

// entryKind selects the presentation of a history entry.
type entryKind uint8

const (
	plainEntry  entryKind = iota // plainEntry displays a heading and optional diagnostic text.
	promptEntry                  // promptEntry displays an authored Markdown card.
	answerEntry                  // answerEntry displays an assistant Markdown card.
	toolEntry                    // toolEntry displays a compact tool step or its recorded detail.
)

// entry keeps its position when a tool result updates the corresponding call.
type entry struct {
	kind   entryKind
	title  string
	detail string
	result string
	tone   tone
}

// history stores projected events and bookmarks the top visible row when following is off.
type history struct {
	entries   []entry
	rows      []historyRow
	width     int
	formatted int
	turn      int64
	answer    []string
	calls     map[string]int
	top       int
	paused    bool
}

// apply projects one committed event without using historical outcomes as current session status.
func (h *history) apply(event operator.HistoryEvent) error {
	var payload eventPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode history event %d: %w", event.Seq, err)
	}
	if h.turn != event.PromptNumber {
		h.turn = event.PromptNumber
		h.answer = nil
		clear(h.calls)
	}
	switch state.EventKind(event.Kind) {
	case state.TurnAccepted, state.TurnSteered:
		h.append(promptEntry, fmt.Sprintf(promptHeading, event.PromptNumber), payload.Prompt, blue)
	case state.Output:
		h.output(payload)
	case state.TurnFinished:
		h.finish(payload)
	case state.SessionCreated:
		const label = "•  Session started"
		h.append(plainEntry, label, "", muted)
	case state.SessionSuspended:
		const label = "■  Session suspended"
		h.append(plainEntry, label, payload.Detail, muted)
	case state.SubmissionFailed, state.ObservationLost, state.SteeringFailed,
		state.RuntimeCleanupBlocked, state.RuntimeReleaseFailed:
		const label = "×  %s"
		h.append(plainEntry, fmt.Sprintf(label, eventLabel(event.Kind)), payload.diagnostic(), red)
	case state.BackendBound, state.InputSent, state.InputQueued, state.LaunchBound, state.RuntimeBound,
		state.RuntimeReleased, state.CheckpointSaved, state.InterruptIntent, state.ProcessExited:
		// These records are internal lifecycle markers, not transcript content.
	default:
		const label = "•  Event: %s"
		h.append(plainEntry, fmt.Sprintf(label, singleLine(event.Kind)), payload.Detail, muted)
	}
	return nil
}

// output groups the observed tool results with their calls and retains recorded text.
func (h *history) output(p eventPayload) {
	switch p.Kind {
	case state.Text:
		h.answer = append(h.answer, p.Text)
		h.append(answerEntry, answerHeading, p.Text, violet)
	case state.Thinking:
		h.append(plainEntry, thinkingHeading, p.Text, muted)
	case state.Diagnostic:
		const label = "×  Error"
		h.append(plainEntry, label, p.Text, red)
	case state.ToolCall:
		if p.ToolID != "" {
			if h.calls == nil {
				h.calls = make(map[string]int)
			}
			h.calls[p.ToolID] = len(h.entries)
		}
		h.append(toolEntry, fmt.Sprintf(toolWaiting, cmp.Or(singleLine(p.Tool), toolFallback)), p.Text, blue)
	case state.ToolResult:
		h.setToolResult(p)
	}
}

// setToolResult updates the original row when a call ID matches this turn.
func (h *history) setToolResult(p eventPayload) {
	format, color := toolSucceeded, green
	if p.Failed {
		format, color = toolFailed, red
	}
	i, found := h.calls[p.ToolID]
	if !found {
		h.append(toolEntry, fmt.Sprintf(format, cmp.Or(singleLine(p.Tool), toolFallback)), p.Text, color)
		return
	}
	delete(h.calls, p.ToolID)
	call := &h.entries[i]
	label := strings.TrimPrefix(call.title, "○  ")
	call.title, call.tone, call.result = fmt.Sprintf(format, label), color, clean(p.Text)
	if call.detail == "" {
		call.detail, call.result = call.result, ""
	}
	h.width = 0
}

// finish preserves settlement errors and shows a final answer only when it was not already observed.
func (h *history) finish(p eventPayload) {
	const (
		failedHeading   = "×  Turn %d failed"
		finishedHeading = "■  Turn %d %s"
	)
	if p.Outcome == state.Failed {
		h.append(plainEntry, fmt.Sprintf(failedHeading, h.turn), p.diagnostic(), red)
		return
	}
	observed := strings.Join(h.answer, "\n")
	if p.Response != "" && p.Response != observed && !strings.HasSuffix(observed, "\n"+p.Response) {
		h.append(answerEntry, answerHeading, p.Response, violet)
	}
	if p.Outcome != state.Completed {
		h.append(
			plainEntry,
			fmt.Sprintf(finishedHeading, h.turn, cmp.Or(singleLine(string(p.Outcome)), "finished")),
			"",
			amber,
		)
	}
}

// diagnostic retains the failure message when present without displaying the separate saved pane.
func (p eventPayload) diagnostic() string {
	if p.Failure != nil && p.Failure.Message != "" {
		return p.Failure.Message
	}
	return p.Detail
}

// append adds one entry with terminal-safe text while preserving whitespace for Markdown and code.
func (h *history) append(kind entryKind, title, detail string, color tone) {
	h.entries = append(h.entries, entry{kind: kind, title: title, detail: clean(detail), result: "", tone: color})
}

// eventLabel turns an Operator event name into a readable diagnostic heading.
func eventLabel(kind string) string { return singleLine(strings.ReplaceAll(kind, "_", " ")) }
