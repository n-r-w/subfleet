package watch

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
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

// entryMeta holds internal projection bookkeeping paired by index with history.entries.
type entryMeta struct {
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

// history projects committed Operator events into ordered semantic entries and tracks mutations via revisions.
type history struct {
	entries        []viewdata.Entry
	meta           []entryMeta
	revision       uint64
	reflowRevision uint64
	answerPrompt   int64
	answer         []string
	promptRows     map[int64]int
	queued         map[int64]string
	calls          map[toolCallKey]int
	subagentRoles  map[string]string
}

// Snapshot returns the current projected transcript entries, learned roles, and mutation counters.
func (h *history) Snapshot() viewdata.HistorySnapshot {
	return viewdata.HistorySnapshot{
		Entries:        h.entries,
		SubagentRoles:  h.subagentRoles,
		Revision:       h.revision,
		ReflowRevision: h.reflowRevision,
	}
}

// Entries returns the projected entries in arrival order.
func (h *history) Entries() []viewdata.Entry { return h.entries }

// SubagentRoles returns the session_id -> role mappings learned from projected subagent tool calls.
func (h *history) SubagentRoles() map[string]string { return h.subagentRoles }

// Revision increments whenever entries are added or mutated, or when learned subagent roles change.
func (h *history) Revision() uint64 { return h.revision }

// ReflowRevision increments whenever an existing entry or learned subagent role is mutated in place.
func (h *history) ReflowRevision() uint64 { return h.reflowRevision }

// Apply projects one committed event without using historical outcomes as current session status.
func (h *history) Apply(event *HistoryEvent) {
	payload := &event.Payload
	prompt := event.PromptNumber
	switch event.Kind {
	case EventTurnAccepted, EventTurnSteered:
		h.acceptPrompt(prompt, payload.Prompt.OrEmpty())
	case EventInputQueued:
		if h.queued == nil {
			h.queued = make(map[int64]string)
		}
		h.queued[prompt] = payload.Prompt.OrEmpty()
	case EventOutput:
		h.output(prompt, payload)
	case EventWorkflow:
		if wf, ok := payload.Workflow.Get(); ok {
			h.workflowEvent(prompt, &wf)
		}
	case EventTurnFinished:
		h.finish(prompt, payload)
	case EventSessionCreated:
		const label = "•  Session started"
		h.append(viewdata.PlainEntry, label, "", viewdata.StatusNeutral)
	case EventSessionSuspended:
		const label = "■  Session suspended"
		h.append(
			viewdata.PlainEntry,
			label,
			formatSuspendedDetail(payload.Detail.OrEmpty()),
			viewdata.StatusNeutral,
		)
	case EventSubmissionFailed, EventObservationLost, EventSteeringFailed,
		EventRuntimeCleanupBlocked, EventRuntimeReleaseFailed, EventProcessExit:
		const label = "×  %s"
		if event.Kind == EventSteeringFailed {
			delete(h.queued, prompt)
		}
		h.append(
			viewdata.PlainEntry,
			fmt.Sprintf(label, eventLabel(event.Kind)),
			diagnostic(payload),
			viewdata.StatusFailure,
		)
	case EventBackendSessionBound,
		EventInputSent,
		EventLaunchBound,
		EventRuntimeBound,
		EventRuntimeReleased,
		EventCheckpointSaved,
		EventInterruptIntent:
		// These records are internal lifecycle markers, not transcript content.
	default:
		const label = "•  Event: %s"
		h.append(
			viewdata.PlainEntry,
			fmt.Sprintf(label, collapseWhitespace(string(event.Kind))),
			payload.Detail.OrEmpty(),
			viewdata.StatusNeutral,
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
	h.append(viewdata.PromptEntry, fmt.Sprintf(promptHeading, prompt), text, viewdata.StatusInfo)
}

// output groups the observed tool results with their calls and retains recorded text.
func (h *history) output(prompt int64, p *HistoryPayload) {
	text := p.Text.OrEmpty()
	switch p.Kind.OrEmpty() {
	case OutputText:
		if prompt == h.answerPrompt {
			h.answer = append(h.answer, text)
		}
		h.append(viewdata.AnswerEntry, answerHeading, text, viewdata.StatusAssistant)
	case OutputThinking:
		h.append(viewdata.PlainEntry, thinkingHeading, text, viewdata.StatusNeutral)
	case OutputDiagnostic:
		const label = "×  Error"
		h.append(viewdata.PlainEntry, label, text, viewdata.StatusFailure)
	case OutputToolCall:
		if id := p.ToolID.OrEmpty(); id != "" {
			if h.calls == nil {
				h.calls = make(map[toolCallKey]int)
			}
			h.calls[toolCallKey{
				prompt: prompt,
				id:     id,
			}] = len(h.entries)
		}
		name := cmp.Or(collapseWhitespace(p.Tool.OrEmpty()), toolFallback)
		detail := collapseWhitespace(p.Subject.OrEmpty())
		if op := subagentToolOp(name, detail, p.Args); op != "" {
			sub := newSubagentCall(op, p.Args)
			h.appendEntry(viewdata.Entry{
				Kind:       viewdata.SubagentEntry,
				Title:      "",
				Settlement: "",
				Detail:     "",
				Result:     "",
				Args:       nil,
				Workflow:   mo.None[viewdata.WorkflowEvent](),
				Subagent:   mo.Some(sub),
				Hidden:     false,
				Status:     subagentEntryStatus(&sub),
			}, entryMeta{
				prompt:     prompt,
				workflowOp: "",
				hideToken:  false,
				matched:    false,
			})
			return
		}
		hideToken := isWorkflowMCPTool(name, detail, p.Args)
		args := readToolArgs(p.Args, hideToken)
		wfOp := workflowToolOp(name, detail)
		if detail == "" {
			detail = cmp.Or(summarizeToolArgs(args), text)
		}
		h.appendEntry(viewdata.Entry{
			Kind:       viewdata.ToolEntry,
			Title:      fmt.Sprintf(toolWaiting, name),
			Settlement: "",
			Detail:     normalizeNewlines(detail),
			Result:     "",
			Args:       args,
			Workflow:   mo.None[viewdata.WorkflowEvent](),
			Subagent:   mo.None[viewdata.SubagentCall](),
			Hidden:     false,
			Status:     viewdata.StatusInfo,
		}, entryMeta{
			prompt:     prompt,
			workflowOp: wfOp,
			hideToken:  hideToken,
			matched:    false,
		})
	case OutputToolResult:
		h.setToolResult(prompt, p, text)
	}
}

// setToolResult updates the original row when its prompt and call ID match the result.
func (h *history) setToolResult(prompt int64, p *HistoryPayload, text string) {
	failed := p.IsError.OrEmpty()
	format, status := toolSucceeded, viewdata.StatusSuccess
	if failed {
		format, status = toolFailed, viewdata.StatusFailure
	}
	key := toolCallKey{
		prompt: prompt,
		id:     p.ToolID.OrEmpty(),
	}
	i, found := h.calls[key]
	if !found {
		name := cmp.Or(collapseWhitespace(p.Tool.OrEmpty()), toolFallback)
		subject := collapseWhitespace(p.Subject.OrEmpty())
		if op := subagentToolOp(name, subject, p.Args); op != "" {
			sub := newSubagentCall(op, p.Args)
			applySubagentResult(&sub, text, failed)
			h.recordSubagentRoles(&sub)
			h.appendEntry(viewdata.Entry{
				Kind:       viewdata.SubagentEntry,
				Title:      "",
				Settlement: "",
				Detail:     "",
				Result:     "",
				Args:       nil,
				Workflow:   mo.None[viewdata.WorkflowEvent](),
				Subagent:   mo.Some(sub),
				Hidden:     false,
				Status:     subagentEntryStatus(&sub),
			}, entryMeta{
				prompt:     prompt,
				workflowOp: "",
				hideToken:  false,
				matched:    false,
			})
			return
		}
		h.append(viewdata.ToolEntry, fmt.Sprintf(format, name), "", status)
		idx := len(h.entries) - 1
		h.meta[idx].prompt = prompt
		h.meta[idx].workflowOp = workflowToolOp(name, subject)
		setToolEntryResult(&h.entries[idx], h.meta[idx].hideToken, p, text, failed)
		if !failed {
			h.suppressMatchingTool(idx)
		}
		return
	}
	delete(h.calls, key)
	call := &h.entries[i]
	if call.Kind == viewdata.SubagentEntry {
		if sub, ok := call.Subagent.Get(); ok {
			if p.Args != nil {
				applySubagentArgs(&sub, p.Args)
			}
			applySubagentResult(&sub, text, failed)
			h.recordSubagentRoles(&sub)
			call.Subagent = mo.Some(sub)
			call.Status = subagentEntryStatus(&sub)
			h.markMutated()
			return
		}
	}
	label := strings.TrimPrefix(call.Title, "○  ")
	call.Title, call.Status = fmt.Sprintf(format, label), status
	setToolEntryResult(call, h.meta[i].hideToken, p, text, failed)
	if failed {
		call.Hidden = false
	} else {
		h.suppressMatchingTool(i)
	}
	h.markMutated()
}

// setToolEntryResult applies final call facts and keeps failure text in the wrapped result body.
func setToolEntryResult(e *viewdata.Entry, hideToken bool, p *HistoryPayload, text string, failed bool) {
	subject := p.Subject.OrEmpty()
	preview := collapseWhitespace(subject)
	if p.Args != nil {
		e.Args = readToolArgs(p.Args, hideToken)
		e.Detail = normalizeNewlines(cmp.Or(preview, summarizeToolArgs(e.Args)))
	} else if e.Detail == "" {
		e.Detail = preview
	}
	e.Result = normalizeNewlines(text)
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
func (h *history) finish(prompt int64, p *HistoryPayload) {
	const (
		failedHeading   = "×  Turn %d failed"
		finishedHeading = "■  Turn %d %s"
	)
	outcome := p.Outcome.OrEmpty()
	if outcome == OutcomeFailed {
		h.append(viewdata.PlainEntry, fmt.Sprintf(failedHeading, prompt), diagnostic(p), viewdata.StatusFailure)
		return
	}
	var observed string
	if prompt == h.answerPrompt {
		observed = strings.Join(h.answer, "\n")
	}
	if response := p.Response.OrEmpty(); response != "" && response != observed &&
		!strings.HasSuffix(observed, "\n"+response) {
		h.append(viewdata.AnswerEntry, answerHeading, response, viewdata.StatusAssistant)
	}
	if outcome == OutcomeStopped {
		h.stopPrompt(prompt, diagnostic(p))
	} else if outcome != OutcomeCompleted {
		h.append(
			viewdata.PlainEntry,
			fmt.Sprintf(finishedHeading, prompt, cmp.Or(collapseWhitespace(string(outcome)), "finished")),
			"",
			viewdata.StatusWarning,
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
		h.entries[row].Settlement = interrupted
		h.markMutated()
	} else if text, queued := h.queued[prompt]; queued {
		h.append(viewdata.PromptEntry, fmt.Sprintf(promptHeading, prompt), text, viewdata.StatusWarning)
		h.entries[len(h.entries)-1].Settlement = canceled
	}
	delete(h.queued, prompt)
	if detail != "" {
		h.append(viewdata.PlainEntry, fmt.Sprintf(fault, prompt), detail, viewdata.StatusFailure)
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
func diagnostic(p *HistoryPayload) string {
	if failure, ok := p.Failure.Get(); ok && failure.Message != "" {
		return failure.Message
	}
	return p.Detail.OrEmpty()
}

// append adds one entry with normalized line endings while preserving raw content for terminal sanitization on render.
func (h *history) append(kind viewdata.EntryKind, title, detail string, status viewdata.EntryStatus) {
	h.appendEntry(viewdata.Entry{
		Kind:       kind,
		Title:      title,
		Settlement: "",
		Detail:     normalizeNewlines(detail),
		Result:     "",
		Args:       nil,
		Workflow:   mo.None[viewdata.WorkflowEvent](),
		Subagent:   mo.None[viewdata.SubagentCall](),
		Hidden:     false,
		Status:     status,
	}, entryMeta{
		prompt:     0,
		workflowOp: "",
		hideToken:  false,
		matched:    false,
	})
}

func (h *history) appendEntry(entry viewdata.Entry, meta entryMeta) {
	h.entries = append(h.entries, entry)
	h.meta = append(h.meta, meta)
	h.revision++
}

// markMutated bumps both revisions when an existing entry or learned subagent role changes in place.
func (h *history) markMutated() {
	h.revision++
	h.reflowRevision++
}

// eventLabel turns an Operator event name into a readable diagnostic heading.
func eventLabel(kind HistoryEventKind) string {
	return collapseWhitespace(strings.ReplaceAll(string(kind), "_", " "))
}

func normalizeNewlines(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

func collapseWhitespace(text string) string {
	return strings.Join(strings.Fields(normalizeNewlines(text)), " ")
}
