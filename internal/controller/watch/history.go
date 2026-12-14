package watch

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
)

const (
	promptHeading        = "▸  Prompt · Turn %d" // promptHeading labels the recorded prompt and its turn.
	answerHeading        = "●  Assistant"        // answerHeading labels Markdown output.
	thinkingHeading      = "∴  Thinking"         // thinkingHeading labels backend reasoning.
	toolWaiting          = "○  %s"               // toolWaiting marks a tool without a recorded result.
	toolSucceeded        = "✓  %s"               // toolSucceeded marks a completed tool call.
	toolFailed           = "×  %s failed"        // toolFailed marks a failed tool call.
	toolFallback         = "Tool"                // toolFallback labels an unnamed tool.
	stopDetail           = "stop"                // stopDetail is the journal reason for an ordinary explicit release.
	idleTTLDetail        = "idle_ttl"            // idleTTLDetail is the journal reason for an idle-timeout release.
	daemonShutdownDetail = "daemon_shutdown"     // daemonShutdownDetail is the journal reason for daemon shutdown.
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
	kind       entryKind
	title      string
	settlement string
	detail     string
	result     string
	args       []toolArgument
	tone       tone
}

// toolCallKey identifies a pending row by the recorded prompt and native call ID.
type toolCallKey struct {
	prompt int64
	id     string
}

// history stores projected events and bookmarks the top visible row when following is off.
type history struct {
	entries      []entry
	rows         []historyRow
	width        int
	formatted    int
	answerPrompt int64
	answer       []string
	promptRows   map[int64]int
	queued       map[int64]string
	calls        map[toolCallKey]int
	top          int
	paused       bool
}

// apply projects one committed event without using historical outcomes as current session status.
func (h *history) apply(event *operator.HistoryEvent) {
	payload := &event.Payload
	prompt := event.PromptNumber
	switch event.Kind {
	case operator.TurnAccepted, operator.TurnSteered:
		h.acceptPrompt(prompt, mo.PointerToOption(payload.Prompt).OrEmpty())
	case operator.InputQueued:
		if h.queued == nil {
			h.queued = make(map[int64]string)
		}
		h.queued[prompt] = mo.PointerToOption(payload.Prompt).OrEmpty()
	case operator.Output:
		h.output(prompt, payload)
	case operator.TurnFinished:
		h.finish(prompt, payload)
	case operator.SessionCreated:
		const label = "•  Session started"
		h.append(plainEntry, label, "", muted)
	case operator.SessionSuspended:
		const label = "■  Session suspended"
		h.append(plainEntry, label, formatSuspendedDetail(mo.PointerToOption(payload.Detail).OrEmpty()), muted)
	case operator.SubmissionFailed, operator.ObservationLost, operator.SteeringFailed,
		operator.RuntimeCleanupBlocked, operator.RuntimeReleaseFailed, operator.ProcessExit:
		const label = "×  %s"
		if event.Kind == operator.SteeringFailed {
			delete(h.queued, prompt)
		}
		h.append(plainEntry, fmt.Sprintf(label, eventLabel(event.Kind)), diagnostic(payload), failure)
	case operator.BackendSessionBound,
		operator.InputSent,
		operator.LaunchBound,
		operator.RuntimeBound,
		operator.RuntimeReleased,
		operator.CheckpointSaved,
		operator.InterruptIntent:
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

// acceptPrompt adds an acknowledged prompt and transfers answer ownership to it.
func (h *history) acceptPrompt(prompt int64, text string) {
	delete(h.queued, prompt)
	h.answerPrompt, h.answer = prompt, nil
	if h.promptRows == nil {
		h.promptRows = make(map[int64]int)
	}
	h.promptRows[prompt] = len(h.entries)
	h.append(promptEntry, fmt.Sprintf(promptHeading, prompt), text, accent)
}

// output groups the observed tool results with their calls and retains recorded text.
func (h *history) output(prompt int64, p *operator.HistoryPayload) {
	text := mo.PointerToOption(p.Text).OrEmpty()
	switch mo.PointerToOption(p.Kind).OrEmpty() {
	case operator.Text:
		if prompt == h.answerPrompt {
			h.answer = append(h.answer, text)
		}
		h.append(answerEntry, answerHeading, text, assistant)
	case operator.Thinking:
		h.append(plainEntry, thinkingHeading, text, muted)
	case operator.Diagnostic:
		const label = "×  Error"
		h.append(plainEntry, label, text, failure)
	case operator.ToolCall:
		if id := mo.PointerToOption(p.ToolId).OrEmpty(); id != "" {
			if h.calls == nil {
				h.calls = make(map[toolCallKey]int)
			}
			h.calls[toolCallKey{
				prompt: prompt,
				id:     id,
			}] = len(h.entries)
		}
		name := cmp.Or(singleLine(mo.PointerToOption(p.Tool).OrEmpty()), toolFallback)
		args := readToolArgs(p.Args)
		detail := singleLine(mo.PointerToOption(p.Subject).OrEmpty())
		if detail == "" {
			detail = cmp.Or(summarizeToolArgs(args), text)
		}
		h.entries = append(h.entries, entry{
			kind:       toolEntry,
			title:      fmt.Sprintf(toolWaiting, name),
			settlement: "",
			detail:     clean(detail),
			result:     "",
			args:       args,
			tone:       accent,
		})
	case operator.ToolResult:
		h.setToolResult(prompt, p, text)
	}
}

// setToolResult updates the original row when its prompt and call ID match the result.
func (h *history) setToolResult(prompt int64, p *operator.HistoryPayload, text string) {
	failed := mo.PointerToOption(p.IsError).OrEmpty()
	format, color := toolSucceeded, success
	if failed {
		format, color = toolFailed, failure
	}
	key := toolCallKey{
		prompt: prompt,
		id:     mo.PointerToOption(p.ToolId).OrEmpty(),
	}
	i, found := h.calls[key]
	if !found {
		name := cmp.Or(singleLine(mo.PointerToOption(p.Tool).OrEmpty()), toolFallback)
		h.append(toolEntry, fmt.Sprintf(format, name), "", color)
		h.entries[len(h.entries)-1].setResult(p, text, failed)
		return
	}
	delete(h.calls, key)
	call := &h.entries[i]
	label := strings.TrimPrefix(call.title, "○  ")
	call.title, call.tone = fmt.Sprintf(format, label), color
	call.setResult(p, text, failed)
	h.width = 0
}

// setResult applies final call facts and keeps failure text in the wrapped result body.
func (e *entry) setResult(p *operator.HistoryPayload, text string, failed bool) {
	subject := mo.PointerToOption(p.Subject).OrEmpty()
	preview := singleLine(subject)
	if p.Args != nil {
		e.args = readToolArgs(p.Args)
		e.detail = clean(cmp.Or(preview, summarizeToolArgs(e.args)))
	} else if e.detail == "" {
		e.detail = preview
	}
	e.result = clean(text)
	if failed {
		return
	}
	if e.detail == "" {
		e.detail, e.result = e.result, ""
	} else if text == subject && e.detail == preview {
		// The subject already displays this result, including as a typed argument when supplied.
		e.result = ""
	}
}

// finish preserves settlement errors and shows a final answer only when it was not already observed.
func (h *history) finish(prompt int64, p *operator.HistoryPayload) {
	const (
		failedHeading   = "×  Turn %d failed"
		finishedHeading = "■  Turn %d %s"
	)
	outcome := mo.PointerToOption(p.Outcome).OrEmpty()
	if outcome == operator.HistoryFailed {
		h.append(plainEntry, fmt.Sprintf(failedHeading, prompt), diagnostic(p), failure)
		return
	}
	var observed string
	if prompt == h.answerPrompt {
		observed = strings.Join(h.answer, "\n")
	}
	if response := mo.PointerToOption(p.Response).
		OrEmpty(); response != "" && response != observed &&
		!strings.HasSuffix(observed, "\n"+response) {
		h.append(answerEntry, answerHeading, response, assistant)
	}
	if outcome == operator.HistoryStopped {
		h.stopPrompt(prompt, diagnostic(p))
	} else if outcome != operator.HistoryCompleted {
		h.append(
			plainEntry,
			fmt.Sprintf(finishedHeading, prompt, cmp.Or(singleLine(string(outcome)), "finished")),
			"",
			activity,
		)
	}
}

// stopPrompt annotates an accepted prompt or displays the queued prompt that never started.
func (h *history) stopPrompt(prompt int64, detail string) {
	const (
		interrupted = "interrupted"
		canceled    = "canceled before start"
		fault       = "×  Interrupt diagnostic · Turn %d"
	)
	if row, ok := h.promptRows[prompt]; ok {
		h.entries[row].settlement = interrupted
		h.width = 0
	} else if text, queued := h.queued[prompt]; queued {
		h.append(promptEntry, fmt.Sprintf(promptHeading, prompt), text, activity)
		h.entries[len(h.entries)-1].settlement = canceled
	}
	delete(h.queued, prompt)
	if detail != "" {
		h.append(plainEntry, fmt.Sprintf(fault, prompt), detail, failure)
	}
}

// formatSuspendedDetail hides routine release reasons while keeping faulted detachments and close errors.
func formatSuspendedDetail(detail string) string {
	switch detail {
	case stopDetail, idleTTLDetail, daemonShutdownDetail:
		return ""
	default:
		return detail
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
	h.entries = append(
		h.entries,
		entry{
			kind:       kind,
			title:      title,
			settlement: "",
			detail:     clean(detail),
			result:     "",
			args:       nil,
			tone:       color,
		},
	)
}

// eventLabel turns an Operator event name into a readable diagnostic heading.
func eventLabel(kind operator.HistoryEventKind) string {
	return singleLine(strings.ReplaceAll(string(kind), "_", " "))
}
