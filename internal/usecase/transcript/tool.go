package transcript

import (
	"cmp"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// toolOps classifies a recorded tool call when native inference is enabled for ev.Seq.
func (p *Projector) toolOps(ev *execution.HistoryEvent, name, detail string) (agent SubagentOp, workflowOp string) {
	if seq, ok := p.legacyToolSeq.Get(); ok && ev.Seq > seq {
		return "", ""
	}
	return subagentToolOp(name, detail, ev.Facts.ToolArgs), workflowToolOp(name, detail)
}

// appendToolCall records a pending tool or subagent call entry and indexes it for result pairing.
func (p *Projector) appendToolCall(ev *execution.HistoryEvent, text string) Patch {
	facts := &ev.Facts
	prompt := ev.PromptNumber
	if id := facts.ToolCallID.OrEmpty(); id != "" {
		if p.calls == nil {
			p.calls = make(map[toolCallKey]int)
		}
		p.calls[toolCallKey{
			prompt: prompt,
			id:     id,
		}] = len(p.entries)
	}
	name := cmp.Or(collapseWhitespace(facts.ToolName.OrEmpty()), defaultToolName)
	detail := collapseWhitespace(facts.ToolSubject.OrEmpty())
	op, wfOp := p.toolOps(ev, name, detail)
	if op != "" {
		sub := newSubagentCall(op, facts.ToolArgs)
		return p.appendEntry(Entry{
			Index:      0,
			Kind:       Subagent,
			Hidden:     false,
			TurnNumber: prompt,
			CreatedAt:  ev.CreatedAt,
			Settlement: "",
			EventKind:  ev.Kind,
			Outcome:    "",
			ToolName:   "",
			ToolState:  "",
			Text:       "",
			Detail:     "",
			Result:     "",
			ToolArgs:   nil,
			Workflow:   mo.None[workflow.Event](),
			Subagent:   mo.Some(sub),
			Status:     subagentEntryStatus(&sub),
		}, entryMeta{
			prompt:     prompt,
			workflowOp: "",
			matched:    false,
		})
	}
	args := readToolArgs(facts.ToolArgs)
	if detail == "" {
		detail = cmp.Or(summarizeToolArgs(args), text)
	}
	return p.appendEntry(Entry{
		Index:      0,
		Kind:       Tool,
		Hidden:     false,
		TurnNumber: prompt,
		CreatedAt:  ev.CreatedAt,
		Settlement: "",
		EventKind:  ev.Kind,
		Outcome:    "",
		ToolName:   name,
		ToolState:  ToolPending,
		Text:       "",
		Detail:     normalizeNewlines(detail),
		Result:     "",
		ToolArgs:   args,
		Workflow:   mo.None[workflow.Event](),
		Subagent:   mo.None[SubagentCall](),
		Status:     StatusInfo,
	}, entryMeta{
		prompt:     prompt,
		workflowOp: wfOp,
		matched:    false,
	})
}

// setToolResult updates the original row when its prompt and call ID match the result, or appends an orphan row.
func (p *Projector) setToolResult(ev *execution.HistoryEvent, text string) ApplyResult {
	facts := &ev.Facts
	prompt := ev.PromptNumber
	failed := facts.Failed.OrEmpty()
	state, status := ToolSucceeded, StatusSuccess
	if failed {
		state, status = ToolFailed, StatusFailure
	}
	key := toolCallKey{
		prompt: prompt,
		id:     facts.ToolCallID.OrEmpty(),
	}
	i, found := p.calls[key]
	if !found {
		return p.appendOrphanToolResult(ev, text, failed, state, status)
	}
	delete(p.calls, key)
	call := &p.entries[i]
	if call.Kind == Subagent {
		if sub, ok := call.Subagent.Get(); ok {
			if facts.ToolArgs != nil {
				applySubagentArgs(&sub, facts.ToolArgs)
			}
			applySubagentResult(&sub, text, failed)
			rolesChanged := p.recordSubagentRoles(&sub)
			call.Subagent = mo.Some(sub)
			call.Status = subagentEntryStatus(&sub)
			p.markMutated()
			return ApplyResult{
				Patches: []Patch{{
					Op:    PatchUpdate,
					Entry: *call,
				}},
				RolesChanged: rolesChanged,
			}
		}
	}
	call.ToolState = state
	call.Status = status
	setToolEntryResult(call, facts, text, failed)
	if failed {
		call.Hidden = false
	} else {
		p.suppressMatchingTool(i)
	}
	p.markMutated()
	return singlePatch(Patch{
		Op:    PatchUpdate,
		Entry: *call,
	})
}

// appendOrphanToolResult appends a settled tool or subagent entry when no prior call matched the result.
func (p *Projector) appendOrphanToolResult(
	ev *execution.HistoryEvent,
	text string,
	failed bool,
	state ToolState,
	status EntryStatus,
) ApplyResult {
	facts := &ev.Facts
	prompt := ev.PromptNumber
	name := cmp.Or(collapseWhitespace(facts.ToolName.OrEmpty()), defaultToolName)
	subject := collapseWhitespace(facts.ToolSubject.OrEmpty())
	op, wfOp := p.toolOps(ev, name, subject)
	if op != "" {
		sub := newSubagentCall(op, facts.ToolArgs)
		applySubagentResult(&sub, text, failed)
		rolesChanged := p.recordSubagentRoles(&sub)
		patch := p.appendEntry(Entry{
			Index:      0,
			Kind:       Subagent,
			Hidden:     false,
			TurnNumber: prompt,
			CreatedAt:  ev.CreatedAt,
			Settlement: "",
			EventKind:  ev.Kind,
			Outcome:    "",
			ToolName:   "",
			ToolState:  "",
			Text:       "",
			Detail:     "",
			Result:     "",
			ToolArgs:   nil,
			Workflow:   mo.None[workflow.Event](),
			Subagent:   mo.Some(sub),
			Status:     subagentEntryStatus(&sub),
		}, entryMeta{
			prompt:     prompt,
			workflowOp: "",
			matched:    false,
		})
		return ApplyResult{
			Patches:      []Patch{patch},
			RolesChanged: rolesChanged,
		}
	}
	entry := Entry{
		Index:      0,
		Kind:       Tool,
		Hidden:     false,
		TurnNumber: prompt,
		CreatedAt:  ev.CreatedAt,
		Settlement: "",
		EventKind:  ev.Kind,
		Outcome:    "",
		ToolName:   name,
		ToolState:  state,
		Text:       "",
		Detail:     "",
		Result:     "",
		ToolArgs:   nil,
		Workflow:   mo.None[workflow.Event](),
		Subagent:   mo.None[SubagentCall](),
		Status:     status,
	}
	setToolEntryResult(&entry, facts, text, failed)
	p.appendEntry(entry, entryMeta{
		prompt:     prompt,
		workflowOp: wfOp,
		matched:    false,
	})
	idx := len(p.entries) - 1
	if !failed {
		p.suppressMatchingTool(idx)
	}
	// Emit one PatchAppend with the final Hidden state after suppression checks.
	return singlePatch(Patch{
		Op:    PatchAppend,
		Entry: p.entries[idx],
	})
}

// setToolEntryResult applies final call facts and keeps failure text in the result body.
func setToolEntryResult(e *Entry, facts *execution.HistoryFacts, text string, failed bool) {
	subject := facts.ToolSubject.OrEmpty()
	preview := collapseWhitespace(subject)
	if facts.ToolArgs != nil {
		e.ToolArgs = readToolArgs(facts.ToolArgs)
		e.Detail = normalizeNewlines(cmp.Or(preview, summarizeToolArgs(e.ToolArgs)))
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
