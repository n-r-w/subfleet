package watch

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet-go/api/operator"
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
func (h *history) apply(event *operator.HistoryEvent) {
	payload := &event.Payload
	if h.turn != event.PromptNumber {
		h.turn = event.PromptNumber
		h.answer = nil
		clear(h.calls)
	}
	switch event.Kind {
	case operator.TurnAccepted, operator.TurnSteered:
		h.append(
			promptEntry,
			fmt.Sprintf(promptHeading, event.PromptNumber),
			mo.PointerToOption(payload.Prompt).OrEmpty(),
			blue,
		)
	case operator.Output:
		h.output(payload)
	case operator.TurnFinished:
		h.finish(payload)
	case operator.SessionCreated:
		const label = "•  Session started"
		h.append(plainEntry, label, "", muted)
	case operator.SessionSuspended:
		const label = "■  Session suspended"
		h.append(plainEntry, label, mo.PointerToOption(payload.Detail).OrEmpty(), muted)
	case operator.SubmissionFailed, operator.ObservationLost, operator.SteeringFailed,
		operator.RuntimeCleanupBlocked, operator.RuntimeReleaseFailed:
		const label = "×  %s"
		h.append(plainEntry, fmt.Sprintf(label, eventLabel(event.Kind)), diagnostic(payload), red)
	case operator.BackendSessionBound,
		operator.InputSent,
		operator.InputQueued,
		operator.LaunchBound,
		operator.RuntimeBound,
		operator.RuntimeReleased,
		operator.CheckpointSaved,
		operator.InterruptIntent,
		operator.ProcessExit:
		// These records are internal lifecycle markers, not transcript content.
	default:
		const label = "•  Event: %s"
		h.append(
			plainEntry,
			fmt.Sprintf(label, singleLine(string(event.Kind))),
			mo.PointerToOption(payload.Detail).OrEmpty(),
			muted,
		)
	}
}

// output groups the observed tool results with their calls and retains recorded text.
func (h *history) output(p *operator.HistoryPayload) {
	text := mo.PointerToOption(p.Text).OrEmpty()
	switch mo.PointerToOption(p.Kind).OrEmpty() {
	case operator.Text:
		h.answer = append(h.answer, text)
		h.append(answerEntry, answerHeading, text, violet)
	case operator.Thinking:
		h.append(plainEntry, thinkingHeading, text, muted)
	case operator.Diagnostic:
		const label = "×  Error"
		h.append(plainEntry, label, text, red)
	case operator.ToolCall:
		if id := mo.PointerToOption(p.ToolId).OrEmpty(); id != "" {
			if h.calls == nil {
				h.calls = make(map[string]int)
			}
			h.calls[id] = len(h.entries)
		}
		name := cmp.Or(singleLine(mo.PointerToOption(p.Tool).OrEmpty()), toolFallback)
		h.append(toolEntry, fmt.Sprintf(toolWaiting, name), text, blue)
	case operator.ToolResult:
		h.setToolResult(p, text)
	}
}

// setToolResult updates the original row when a call ID matches this turn.
func (h *history) setToolResult(p *operator.HistoryPayload, text string) {
	format, color := toolSucceeded, green
	if mo.PointerToOption(p.IsError).OrEmpty() {
		format, color = toolFailed, red
	}
	id := mo.PointerToOption(p.ToolId).OrEmpty()
	i, found := h.calls[id]
	if !found {
		name := cmp.Or(singleLine(mo.PointerToOption(p.Tool).OrEmpty()), toolFallback)
		h.append(toolEntry, fmt.Sprintf(format, name), text, color)
		return
	}
	delete(h.calls, id)
	call := &h.entries[i]
	label := strings.TrimPrefix(call.title, "○  ")
	call.title, call.tone, call.result = fmt.Sprintf(format, label), color, clean(text)
	if call.detail == "" {
		call.detail, call.result = call.result, ""
	}
	h.width = 0
}

// finish preserves settlement errors and shows a final answer only when it was not already observed.
func (h *history) finish(p *operator.HistoryPayload) {
	const (
		failedHeading   = "×  Turn %d failed"
		finishedHeading = "■  Turn %d %s"
	)
	outcome := mo.PointerToOption(p.Outcome).OrEmpty()
	if outcome == operator.HistoryFailed {
		h.append(plainEntry, fmt.Sprintf(failedHeading, h.turn), diagnostic(p), red)
		return
	}
	observed := strings.Join(h.answer, "\n")
	if response := mo.PointerToOption(p.Response).
		OrEmpty(); response != "" && response != observed &&
		!strings.HasSuffix(observed, "\n"+response) {
		h.append(answerEntry, answerHeading, response, violet)
	}
	if outcome != operator.HistoryCompleted {
		h.append(
			plainEntry,
			fmt.Sprintf(finishedHeading, h.turn, cmp.Or(singleLine(string(outcome)), "finished")),
			"",
			amber,
		)
	}
}

// diagnostic retains the failure message when present without displaying the separate saved pane.
func diagnostic(p *operator.HistoryPayload) string {
	if p.Failure != nil && p.Failure.Message != "" {
		return p.Failure.Message
	}
	return mo.PointerToOption(p.Detail).OrEmpty()
}

// append adds one entry with terminal-safe text while preserving whitespace for Markdown and code.
func (h *history) append(kind entryKind, title, detail string, color tone) {
	h.entries = append(h.entries, entry{kind: kind, title: title, detail: clean(detail), result: "", tone: color})
}

// eventLabel turns an Operator event name into a readable diagnostic heading.
func eventLabel(kind operator.HistoryEventKind) string {
	return singleLine(strings.ReplaceAll(string(kind), "_", " "))
}
