package history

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

// EntryKind selects the semantic category of a projected history entry.
type EntryKind uint8

// Entry kinds distinguish transcript rows by semantic category.
const (
	PlainEntry    EntryKind = iota // PlainEntry holds a heading and optional diagnostic text.
	PromptEntry                    // PromptEntry holds an authored Markdown prompt.
	AnswerEntry                    // AnswerEntry holds an assistant Markdown answer.
	ToolEntry                      // ToolEntry holds a tool call and its correlated result.
	WorkflowEntry                  // WorkflowEntry holds a server-recorded workflow lifecycle event.
	SubagentEntry                  // SubagentEntry holds a structured subagent_* or init MCP tool call.
)

// EntryStatus captures the semantic severity or role of a history entry without palette dependencies.
type EntryStatus uint8

// Entry statuses classify semantic severity or actor role independently of palette tones.
const (
	StatusNeutral   EntryStatus = iota // StatusNeutral marks neutral metadata or lifecycle notes.
	StatusInfo                         // StatusInfo marks active prompts or pending tool calls.
	StatusAssistant                    // StatusAssistant marks assistant output.
	StatusSuccess                      // StatusSuccess marks completed tool calls or workflow exits.
	StatusWarning                      // StatusWarning marks canceled/non-standard settlements or wait timeouts.
	StatusFailure                      // StatusFailure marks failed tool calls, turns, or diagnostic errors.
)

// Entry keeps its position when a tool result updates the corresponding call.
type Entry struct {
	Kind       EntryKind
	Title      string
	Settlement string
	Detail     string
	Result     string
	Args       []ToolArgument
	Workflow   *operator.WorkflowEvent
	Subagent   *SubagentCall
	Hidden     bool
	Status     EntryStatus

	prompt     int64
	workflowOp string
	hideToken  bool
	matched    bool
}

// toolCallKey identifies a pending row by the recorded prompt and native call ID.
type toolCallKey struct {
	prompt int64
	id     string
}

// History projects committed Operator events into ordered semantic entries and tracks mutations via revisions.
type History struct {
	entries        []Entry
	revision       uint64
	reflowRevision uint64
	answerPrompt   int64
	answer         []string
	promptRows     map[int64]int
	queued         map[int64]string
	calls          map[toolCallKey]int
	subagentRoles  map[string]string
}

// Entries returns the projected entries in arrival order.
func (h *History) Entries() []Entry { return h.entries }

// SubagentRoles returns the session_id -> role mappings learned from projected subagent tool calls.
func (h *History) SubagentRoles() map[string]string { return h.subagentRoles }

// Revision increments whenever entries are added or mutated, or when learned subagent roles change.
func (h *History) Revision() uint64 { return h.revision }

// ReflowRevision increments whenever an existing entry or learned subagent role is mutated in place.
func (h *History) ReflowRevision() uint64 { return h.reflowRevision }

// Apply projects one committed event without using historical outcomes as current session status.
func (h *History) Apply(event *operator.HistoryEvent) {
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
	case operator.Workflow:
		h.workflowEvent(prompt, payload.Workflow)
	case operator.TurnFinished:
		h.finish(prompt, payload)
	case operator.SessionCreated:
		const label = "•  Session started"
		h.append(PlainEntry, label, "", StatusNeutral)
	case operator.SessionSuspended:
		const label = "■  Session suspended"
		h.append(
			PlainEntry,
			label,
			formatSuspendedDetail(mo.PointerToOption(payload.Detail).OrEmpty()),
			StatusNeutral,
		)
	case operator.SubmissionFailed, operator.ObservationLost, operator.SteeringFailed,
		operator.RuntimeCleanupBlocked, operator.RuntimeReleaseFailed, operator.ProcessExit:
		const label = "×  %s"
		if event.Kind == operator.SteeringFailed {
			delete(h.queued, prompt)
		}
		h.append(PlainEntry, fmt.Sprintf(label, eventLabel(event.Kind)), diagnostic(payload), StatusFailure)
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
			PlainEntry,
			fmt.Sprintf(label, SingleLine(string(event.Kind))),
			mo.PointerToOption(payload.Detail).OrEmpty(),
			StatusNeutral,
		)
	}
}

// acceptPrompt adds an acknowledged prompt and transfers answer ownership to it.
func (h *History) acceptPrompt(prompt int64, text string) {
	delete(h.queued, prompt)
	h.answerPrompt, h.answer = prompt, nil
	if h.promptRows == nil {
		h.promptRows = make(map[int64]int)
	}
	h.promptRows[prompt] = len(h.entries)
	h.append(PromptEntry, fmt.Sprintf(promptHeading, prompt), text, StatusInfo)
}

// output groups the observed tool results with their calls and retains recorded text.
func (h *History) output(prompt int64, p *operator.HistoryPayload) {
	text := mo.PointerToOption(p.Text).OrEmpty()
	switch mo.PointerToOption(p.Kind).OrEmpty() {
	case operator.Text:
		if prompt == h.answerPrompt {
			h.answer = append(h.answer, text)
		}
		h.append(AnswerEntry, answerHeading, text, StatusAssistant)
	case operator.Thinking:
		h.append(PlainEntry, thinkingHeading, text, StatusNeutral)
	case operator.Diagnostic:
		const label = "×  Error"
		h.append(PlainEntry, label, text, StatusFailure)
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
		name := cmp.Or(SingleLine(mo.PointerToOption(p.Tool).OrEmpty()), toolFallback)
		detail := SingleLine(mo.PointerToOption(p.Subject).OrEmpty())
		if op := subagentToolOp(name, detail, p.Args); op != "" {
			sub := newSubagentCall(op, p.Args)
			h.entries = append(h.entries, Entry{
				Kind:       SubagentEntry,
				Title:      "",
				Settlement: "",
				Detail:     "",
				Result:     "",
				Args:       nil,
				Workflow:   nil,
				Subagent:   sub,
				Hidden:     false,
				Status:     subagentEntryStatus(sub),
				prompt:     prompt,
				workflowOp: "",
				hideToken:  false,
				matched:    false,
			})
			h.revision++
			return
		}
		hideToken := isWorkflowMCPTool(name, detail, p.Args)
		args := readToolArgs(p.Args, hideToken)
		wfOp := workflowToolOp(name, detail)
		if detail == "" {
			detail = cmp.Or(summarizeToolArgs(args), text)
		}
		h.entries = append(h.entries, Entry{
			Kind:       ToolEntry,
			Title:      fmt.Sprintf(toolWaiting, name),
			Settlement: "",
			Detail:     Clean(detail),
			Result:     "",
			Args:       args,
			Workflow:   nil,
			Subagent:   nil,
			Hidden:     false,
			Status:     StatusInfo,
			prompt:     prompt,
			workflowOp: wfOp,
			hideToken:  hideToken,
			matched:    false,
		})
		h.revision++
	case operator.ToolResult:
		h.setToolResult(prompt, p, text)
	}
}

// setToolResult updates the original row when its prompt and call ID match the result.
func (h *History) setToolResult(prompt int64, p *operator.HistoryPayload, text string) {
	failed := mo.PointerToOption(p.IsError).OrEmpty()
	format, status := toolSucceeded, StatusSuccess
	if failed {
		format, status = toolFailed, StatusFailure
	}
	key := toolCallKey{
		prompt: prompt,
		id:     mo.PointerToOption(p.ToolId).OrEmpty(),
	}
	i, found := h.calls[key]
	if !found {
		name := cmp.Or(SingleLine(mo.PointerToOption(p.Tool).OrEmpty()), toolFallback)
		subject := SingleLine(mo.PointerToOption(p.Subject).OrEmpty())
		if op := subagentToolOp(name, subject, p.Args); op != "" {
			sub := newSubagentCall(op, p.Args)
			sub.applyResult(text, failed)
			h.recordSubagentRoles(sub)
			h.entries = append(h.entries, Entry{
				Kind:       SubagentEntry,
				Title:      "",
				Settlement: "",
				Detail:     "",
				Result:     "",
				Args:       nil,
				Workflow:   nil,
				Subagent:   sub,
				Hidden:     false,
				Status:     subagentEntryStatus(sub),
				prompt:     prompt,
				workflowOp: "",
				hideToken:  false,
				matched:    false,
			})
			h.revision++
			return
		}
		h.append(ToolEntry, fmt.Sprintf(format, name), "", status)
		call := &h.entries[len(h.entries)-1]
		call.prompt = prompt
		call.workflowOp = workflowToolOp(name, subject)
		call.setResult(p, text, failed)
		if !failed {
			h.suppressMatchingTool(len(h.entries) - 1)
		}
		return
	}
	delete(h.calls, key)
	call := &h.entries[i]
	if call.Kind == SubagentEntry && call.Subagent != nil {
		if p.Args != nil {
			call.Subagent.applyArgs(p.Args)
		}
		call.Subagent.applyResult(text, failed)
		h.recordSubagentRoles(call.Subagent)
		call.Status = subagentEntryStatus(call.Subagent)
		h.markMutated()
		return
	}
	label := strings.TrimPrefix(call.Title, "○  ")
	call.Title, call.Status = fmt.Sprintf(format, label), status
	call.setResult(p, text, failed)
	if failed {
		call.Hidden = false
	} else {
		h.suppressMatchingTool(i)
	}
	h.markMutated()
}

// setResult applies final call facts and keeps failure text in the wrapped result body.
func (e *Entry) setResult(p *operator.HistoryPayload, text string, failed bool) {
	subject := mo.PointerToOption(p.Subject).OrEmpty()
	preview := SingleLine(subject)
	if p.Args != nil {
		e.Args = readToolArgs(p.Args, e.hideToken)
		e.Detail = Clean(cmp.Or(preview, summarizeToolArgs(e.Args)))
	} else if e.Detail == "" {
		e.Detail = preview
	}
	e.Result = Clean(text)
	if failed {
		return
	}
	if e.Detail == "" {
		e.Detail, e.Result = e.Result, ""
	} else if text == subject && e.Detail == preview {
		// The subject already displays this result, including as a typed argument when supplied.
		e.Result = ""
	}
}

// finish preserves settlement errors and shows a final answer only when it was not already observed.
func (h *History) finish(prompt int64, p *operator.HistoryPayload) {
	const (
		failedHeading   = "×  Turn %d failed"
		finishedHeading = "■  Turn %d %s"
	)
	outcome := mo.PointerToOption(p.Outcome).OrEmpty()
	if outcome == operator.HistoryFailed {
		h.append(PlainEntry, fmt.Sprintf(failedHeading, prompt), diagnostic(p), StatusFailure)
		return
	}
	var observed string
	if prompt == h.answerPrompt {
		observed = strings.Join(h.answer, "\n")
	}
	if response := mo.PointerToOption(p.Response).
		OrEmpty(); response != "" && response != observed &&
		!strings.HasSuffix(observed, "\n"+response) {
		h.append(AnswerEntry, answerHeading, response, StatusAssistant)
	}
	if outcome == operator.HistoryStopped {
		h.stopPrompt(prompt, diagnostic(p))
	} else if outcome != operator.HistoryCompleted {
		h.append(
			PlainEntry,
			fmt.Sprintf(finishedHeading, prompt, cmp.Or(SingleLine(string(outcome)), "finished")),
			"",
			StatusWarning,
		)
	}
}

// stopPrompt annotates an accepted prompt or displays the queued prompt that never started.
func (h *History) stopPrompt(prompt int64, detail string) {
	const (
		interrupted = "interrupted"
		canceled    = "canceled before start"
		fault       = "×  Interrupt diagnostic · Turn %d"
	)
	if row, ok := h.promptRows[prompt]; ok {
		h.entries[row].Settlement = interrupted
		h.markMutated()
	} else if text, queued := h.queued[prompt]; queued {
		h.append(PromptEntry, fmt.Sprintf(promptHeading, prompt), text, StatusWarning)
		h.entries[len(h.entries)-1].Settlement = canceled
	}
	delete(h.queued, prompt)
	if detail != "" {
		h.append(PlainEntry, fmt.Sprintf(fault, prompt), detail, StatusFailure)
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
func (h *History) append(kind EntryKind, title, detail string, status EntryStatus) {
	h.entries = append(
		h.entries,
		Entry{
			Kind:       kind,
			Title:      title,
			Settlement: "",
			Detail:     Clean(detail),
			Result:     "",
			Args:       nil,
			Workflow:   nil,
			Subagent:   nil,
			Hidden:     false,
			Status:     status,
			prompt:     0,
			workflowOp: "",
			hideToken:  false,
			matched:    false,
		},
	)
	h.revision++
}

// markMutated bumps both revisions when an existing entry or learned subagent role changes in place.
func (h *History) markMutated() {
	h.revision++
	h.reflowRevision++
}

// eventLabel turns an Operator event name into a readable diagnostic heading.
func eventLabel(kind operator.HistoryEventKind) string {
	return SingleLine(strings.ReplaceAll(string(kind), "_", " "))
}
