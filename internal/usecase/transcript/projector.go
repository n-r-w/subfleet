package transcript

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

const (
	defaultToolName      = "Tool"            // defaultToolName labels an unnamed tool call.
	stopDetail           = "stop"            // stopDetail is the journal reason for an ordinary explicit release.
	idleTTLDetail        = "idle_ttl"        // idleTTLDetail is the journal reason for an idle-timeout release.
	daemonShutdownDetail = "daemon_shutdown" // daemonShutdownDetail is the journal reason for daemon shutdown.
)

// entryMeta retains original tool arguments and identity for settlement and matching.
type entryMeta struct {
	name   string                  // Exact canonical tool name before display formatting.
	args   map[string]any          // Observed request arguments, not display strings.
	fields subfleetmcp.MatchFields // Evidence for correlation.
}

// toolCallKey identifies a tool entry by the recorded prompt and native call ID.
type toolCallKey struct {
	prompt int64  // prompt is the turn number where the tool call was emitted.
	id     string // id is the backend-provided native tool call identifier.
}

// Projector projects committed session history events into semantic entries and incremental patches.
// The zero value is ready for use.
type Projector struct {
	verified       mo.Option[map[int64][]delegation.Action] // Journaled actions grouped by caller prompt when enabled.
	entries        []Entry                                  // Entries in arrival order.
	meta           []entryMeta                              // Bookkeeping aligned with entries.
	groups         map[int64][]int                          // Tool and workflow entry indices per prompt.
	revision       uint64                                   // Counts changes to entries or roles.
	reflowRevision uint64                                   // Counts in-place edits or learned role changes.
	answerPrompt   int64                                    // Prompt accumulating streamed answer text.
	answer         []string                                 // Observed answer chunks for answerPrompt.
	promptRows     map[int64]int                            // Accepted prompt numbers mapped to entry indices.
	queued         map[int64]string                         // Prompt text waiting for acceptance or cancellation.
	calls          map[toolCallKey]int                      // Native call identities mapped to entry indices.
	subagentRoles  map[string]string                        // Learned child session IDs mapped to role names.
}

// Entries returns a copy of all projected entries in arrival order.
func (p *Projector) Entries() []Entry {
	return slices.Clone(p.entries)
}

// SubagentRoles returns a copy of the session_id -> role mappings learned from projected subagent calls.
func (p *Projector) SubagentRoles() map[string]string {
	return maps.Clone(p.subagentRoles)
}

// Revision increments whenever entries are added or mutated, or when learned subagent roles change.
func (p *Projector) Revision() uint64 { return p.revision }

// ReflowRevision increments whenever an existing entry or learned subagent role is mutated in place.
func (p *Projector) ReflowRevision() uint64 { return p.reflowRevision }

// Apply projects one committed session history event and returns the resulting incremental patches.
func (p *Projector) Apply(ev execution.HistoryEvent) ApplyResult {
	facts := &ev.Facts
	prompt := ev.PromptNumber
	switch ev.Kind {
	case execution.TurnAccepted, execution.TurnSteered:
		return singlePatch(p.acceptPrompt(&ev, facts.Prompt.OrEmpty()))
	case execution.InputQueued:
		if p.queued == nil {
			p.queued = make(map[int64]string)
		}
		p.queued[prompt] = facts.Prompt.OrEmpty()
		return ApplyResult{}
	case execution.Output:
		return p.output(&ev)
	case execution.WorkflowEvent:
		if wf, ok := facts.Workflow.Get(); ok {
			return p.workflowEvent(&ev, &wf)
		}
		return ApplyResult{}
	case execution.TurnFinished:
		return p.finish(&ev)
	case execution.SessionCreated:
		return singlePatch(p.appendEntry(newEntry(
			SessionStarted, prompt, ev.CreatedAt, ev.Kind, "", "", StatusNeutral,
		), entryMeta{}))
	case execution.SessionSuspended:
		return singlePatch(p.appendEntry(newEntry(
			SessionSuspended, prompt, ev.CreatedAt, ev.Kind,
			"", formatSuspendedDetail(facts.Detail.OrEmpty()), StatusNeutral,
		), entryMeta{}))
	case execution.SubmissionFailed, execution.ObservationLost, execution.SteeringFailed,
		execution.RuntimeCleanupBlocked, execution.RuntimeReleaseFailed, execution.ProcessExited:
		if ev.Kind == execution.SteeringFailed {
			delete(p.queued, prompt)
		}
		return singlePatch(p.appendEntry(newEntry(
			LifecycleFailure, prompt, ev.CreatedAt, ev.Kind, "", diagnostic(facts), StatusFailure,
		), entryMeta{}))
	case execution.BackendBound,
		execution.InputSent,
		execution.LaunchBound,
		execution.RuntimeBound,
		execution.RuntimeReleased,
		execution.CheckpointSaved,
		execution.InterruptIntent:
		// These records are internal lifecycle markers, not transcript content.
		return ApplyResult{}
	default:
		return singlePatch(p.appendEntry(newEntry(
			UnknownEvent, prompt, ev.CreatedAt, ev.Kind, "", facts.Detail.OrEmpty(), StatusNeutral,
		), entryMeta{}))
	}
}

// acceptPrompt adds an acknowledged prompt and transfers answer ownership to it.
func (p *Projector) acceptPrompt(ev *execution.HistoryEvent, text string) Patch {
	prompt := ev.PromptNumber
	delete(p.queued, prompt)
	p.answerPrompt, p.answer = prompt, nil
	if p.promptRows == nil {
		p.promptRows = make(map[int64]int)
	}
	p.promptRows[prompt] = len(p.entries)
	return p.appendEntry(newEntry(Prompt, prompt, ev.CreatedAt, ev.Kind, text, "", StatusInfo), entryMeta{})
}

// output groups observed tool results with their calls and retains recorded text.
func (p *Projector) output(ev *execution.HistoryEvent) ApplyResult {
	facts := &ev.Facts
	prompt := ev.PromptNumber
	text := facts.Text.OrEmpty()
	switch facts.OutputKind.OrEmpty() {
	case execution.Text:
		if prompt == p.answerPrompt {
			p.answer = append(p.answer, text)
		}
		return singlePatch(p.appendEntry(
			newEntry(Answer, prompt, ev.CreatedAt, ev.Kind, text, "", StatusAssistant),
			entryMeta{},
		))
	case execution.Thinking:
		return singlePatch(p.appendEntry(
			newEntry(Thinking, prompt, ev.CreatedAt, ev.Kind, text, "", StatusNeutral),
			entryMeta{},
		))
	case execution.Diagnostic:
		return singlePatch(p.appendEntry(
			newEntry(Diagnostic, prompt, ev.CreatedAt, ev.Kind, text, "", StatusFailure),
			entryMeta{},
		))
	case execution.ToolCall:
		return p.appendToolCall(ev, text)
	case execution.ToolResult:
		return p.setToolResult(ev, text)
	default:
		return ApplyResult{}
	}
}

// finish preserves settlement errors and shows a final answer only when it was not already observed.
func (p *Projector) finish(ev *execution.HistoryEvent) ApplyResult {
	facts := &ev.Facts
	prompt := ev.PromptNumber
	outcome := facts.Outcome.OrEmpty()
	if outcome == execution.Failed {
		entry := newEntry(TurnFailed, prompt, ev.CreatedAt, ev.Kind, "", diagnostic(facts), StatusFailure)
		entry.Outcome = outcome
		return singlePatch(p.appendEntry(entry, entryMeta{}))
	}
	var patches []Patch
	var observed string
	if prompt == p.answerPrompt {
		observed = strings.Join(p.answer, "\n")
	}
	if response := facts.Response.OrEmpty(); response != "" && response != observed &&
		!strings.HasSuffix(observed, "\n"+response) {
		patches = append(patches, p.appendEntry(
			newEntry(Answer, prompt, ev.CreatedAt, ev.Kind, response, "", StatusAssistant),
			entryMeta{},
		))
	}
	if outcome == execution.Stopped {
		patches = append(patches, p.stopPrompt(ev, diagnostic(facts))...)
	} else if outcome != execution.Completed {
		entry := newEntry(TurnFinishedOther, prompt, ev.CreatedAt, ev.Kind, "", "", StatusWarning)
		entry.Outcome = outcome
		patches = append(patches, p.appendEntry(entry, entryMeta{}))
	}
	return ApplyResult{
		Patches:      patches,
		RolesChanged: false,
	}
}

// stopPrompt annotates an accepted prompt or displays the queued prompt that never started.
func (p *Projector) stopPrompt(ev *execution.HistoryEvent, detail string) []Patch {
	prompt := ev.PromptNumber
	var patches []Patch
	if row, ok := p.promptRows[prompt]; ok {
		p.entries[row].Settlement = SettlementInterrupted
		p.markMutated()
		patches = append(patches, Patch{
			Op:    PatchUpdate,
			Entry: p.entries[row],
		})
	} else if text, queued := p.queued[prompt]; queued {
		entry := newEntry(Prompt, prompt, ev.CreatedAt, ev.Kind, text, "", StatusWarning)
		entry.Settlement = SettlementCanceled
		patches = append(patches, p.appendEntry(entry, entryMeta{}))
	}
	delete(p.queued, prompt)
	if detail != "" {
		patches = append(patches, p.appendEntry(
			newEntry(InterruptDiagnostic, prompt, ev.CreatedAt, ev.Kind, "", detail, StatusFailure),
			entryMeta{},
		))
	}
	return patches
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

// diagnostic retains the failure message when present without displaying a separate saved pane.
func diagnostic(facts *execution.HistoryFacts) string {
	if failure, ok := facts.Failure.Get(); ok && failure.Message != "" {
		return failure.Message
	}
	return facts.Detail.OrEmpty()
}

// newEntry builds an Entry with normalized line endings and zero-valued optional fields.
func newEntry(
	kind EntryKind,
	turnNumber int64,
	createdAt time.Time,
	eventKind execution.EventKind,
	text, detail string,
	status EntryStatus,
) Entry {
	return Entry{
		Index:        0,
		Kind:         kind,
		Hidden:       false,
		TurnNumber:   turnNumber,
		CreatedAt:    createdAt,
		CompletedAt:  mo.None[time.Time](),
		Settlement:   "",
		EventKind:    eventKind,
		Outcome:      "",
		ToolName:     "",
		ToolServer:   "",
		ToolState:    "",
		Text:         normalizeNewlines(text),
		Detail:       normalizeNewlines(detail),
		Result:       "",
		Subject:      "",
		SoleResult:   false,
		ToolArgs:     nil,
		Workflow:     mo.None[workflow.Event](),
		WorkflowCall: mo.None[subfleetmcp.WorkflowCall](),
		Subagent:     mo.None[SubagentCall](),
		Status:       status,
	}
}

// appendEntry assigns the next entry index, stores entry and meta, and returns an append patch.
func (p *Projector) appendEntry(entry Entry, meta entryMeta) Patch {
	entry.Index = len(p.entries)
	p.entries = append(p.entries, entry)
	p.meta = append(p.meta, meta)
	if entry.Workflow.IsSome() || entry.ToolState != "" {
		if p.groups == nil {
			p.groups = make(map[int64][]int)
		}
		p.groups[entry.TurnNumber] = append(p.groups[entry.TurnNumber], entry.Index)
	}
	p.revision++
	return Patch{
		Op:    PatchAppend,
		Entry: entry,
	}
}

// markMutated bumps both revisions when an existing entry or learned subagent role changes in place.
func (p *Projector) markMutated() {
	p.revision++
	p.reflowRevision++
}

// singlePatch wraps one patch in an ApplyResult with no subagent role changes.
func singlePatch(patch Patch) ApplyResult {
	return ApplyResult{
		Patches:      []Patch{patch},
		RolesChanged: false,
	}
}

// normalizeNewlines converts CRLF sequences to LF.
func normalizeNewlines(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

// collapseWhitespace normalizes line endings and joins whitespace-separated tokens with single spaces.
func collapseWhitespace(text string) string {
	return strings.Join(strings.Fields(normalizeNewlines(text)), " ")
}
