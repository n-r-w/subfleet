package transcript

import (
	"cmp"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// appendToolCall records the pending entry and correlates it with effects that may have arrived first.
func (p *Projector) appendToolCall(ev *execution.HistoryEvent, text string) ApplyResult {
	return p.projectTool(ev, text, false)
}

// setToolResult settles the original entry or appends a result observed without a call.
func (p *Projector) setToolResult(ev *execution.HistoryEvent, text string) ApplyResult {
	return p.projectTool(ev, text, true)
}

// projectTool folds driver observations at a stable index before recomputing the prompt's matches.
func (p *Projector) projectTool(ev *execution.HistoryEvent, text string, settled bool) ApplyResult {
	facts := &ev.Facts
	key := toolCallKey{
		prompt: ev.PromptNumber,
		id:     facts.ToolCallID.OrEmpty(),
	}
	index, update := p.calls[key]
	if update && !settled {
		return p.updateTool(index, facts)
	}
	entry := newEntry(Tool, ev.PromptNumber, ev.CreatedAt, ev.Kind, "", "", StatusInfo)
	meta := entryMeta{}
	if update {
		entry, meta = p.entries[index], p.meta[index]
		// Corrections to orphan results still lack an observed call start.
		if entry.ToolState == ToolPending || entry.CompletedAt.IsSome() {
			entry.CompletedAt = mo.Some(ev.CreatedAt)
		}
	}
	// The result may supply the first canonical identity; don't let a later unqualified label overwrite it.
	if entry.ToolServer == "" || facts.ToolServer.IsSome() {
		entry.ToolServer = cmp.Or(facts.ToolServer.OrEmpty(), entry.ToolServer)
		meta.name = cmp.Or(facts.ToolName.OrEmpty(), meta.name)
	}
	entry.ToolName = cmp.Or(collapseWhitespace(meta.name), defaultToolName)
	// A supplied argument object is a complete snapshot, including an explicit empty object.
	if facts.ToolArgs != nil {
		meta.args = facts.ToolArgs
	}
	switch {
	case !settled:
		entry.ToolState = ToolPending
		entry.ToolBackground = facts.ToolBackground.OrEmpty()
	case facts.Failed.OrEmpty():
		entry.ToolState = ToolFailed
	default:
		entry.ToolState = ToolSucceeded
	}
	if isCorrelationTool(entry.ToolServer, meta.name) {
		meta.fields = subfleetmcp.InvocationFields(meta.name, meta.args, cmp.Or(facts.ToolOutput.OrEmpty(), text))
	}
	rolesChanged := p.classifyTool(&entry, &meta, facts, invocationState(entry.ToolState), text)
	op := PatchUpdate
	if update {
		p.entries[index], p.meta[index] = entry, meta
	} else {
		index = p.appendEntry(entry, meta).Entry.Index
		op = PatchAppend
	}
	// Retain the identity for corrections, including a failure reported after tentative settlement.
	if key.id != "" {
		if p.calls == nil {
			p.calls = make(map[toolCallKey]int)
		}
		p.calls[key] = index
	}
	patches := p.matchPrompt(ev.PromptNumber, index)
	patches = append(patches, Patch{
		Op:    op,
		Entry: p.entries[index],
	})
	return ApplyResult{
		Patches:      patches,
		RolesChanged: rolesChanged,
	}
}

// updateTool changes child state independently of the script's own settlement.
func (p *Projector) updateTool(index int, facts *execution.HistoryFacts) ApplyResult {
	entry := &p.entries[index]
	switch {
	case len(facts.NestedTools) > 0:
		for _, child := range facts.NestedTools {
			entry.NestedTools = entry.NestedTools.Apply(child)
		}
	case entry.ToolState == ToolPending && facts.ToolBackground.OrEmpty() && !entry.ToolBackground:
		entry.ToolBackground = true
	default:
		return ApplyResult{}
	}
	return ApplyResult{
		Patches:      []Patch{{Op: PatchUpdate, Entry: *entry}},
		RolesChanged: false,
	}
}

// historicalWaitModeArg is discarded from generic display of older wait invocations.
const historicalWaitModeArg = "mode"

// classifyTool interprets canonical identities and keeps display text separate from the event.
func (p *Projector) classifyTool(
	entry *Entry, meta *entryMeta, facts *execution.HistoryFacts, state subfleetmcp.WorkflowCallState, text string,
) bool {
	entry.Kind, entry.Status = Tool, StatusInfo
	entry.Subagent = mo.None[SubagentCall]()
	entry.WorkflowCall = mo.None[subfleetmcp.WorkflowCall]()
	payload := cmp.Or(facts.ToolOutput.OrEmpty(), text)
	if op := subfleetmcp.WorkflowReadOp(entry.ToolServer, meta.name); op != "" {
		entry.Kind = Workflow
		entry.WorkflowCall = mo.Some(subfleetmcp.ParseWorkflowCall(op, state, meta.args, payload))
		entry.Detail, entry.Result, entry.ToolArgs = "", "", nil
		entry.Subject, entry.SoleResult = "", false
		if state == subfleetmcp.Failed {
			entry.Status = StatusFailure
		}
		return false
	}
	if p.verified.IsNone() || meta.name == delegation.Stop ||
		!subfleetmcp.IsVerifiedDelegation(entry.ToolServer, meta.name) {
		call, ok := ParseSubagentCall(entry.ToolServer, meta.name, SubagentCallState(state), meta.args, payload)
		if ok {
			entry.Kind, entry.Status = Subagent, subagentEntryStatus(&call)
			entry.Subagent = mo.Some(call)
			entry.Detail, entry.Result, entry.ToolArgs = "", "", nil
			entry.Subject, entry.SoleResult = "", false
			return p.recordSubagentRoles(&call)
		}
	}
	result := subfleetmcp.DisplayToolResult(entry.ToolServer, meta.name, facts.ToolOutput.OrEmpty(), text, state)
	args := subfleetmcp.DisplayToolArgs(entry.ToolServer, meta.name, meta.args)
	if subagentToolOp(entry.ToolServer, meta.name) == SubagentOpWait {
		// Unmatched native rows can still be displayed by Monitor.
		delete(args, historicalWaitModeArg)
		result = waitResultWithoutNotice(result)
	}
	if p.cleanArguments != nil {
		p.cleanArguments(args)
	}
	setGenericTool(entry, args, facts, state, result)
	return false
}

// setGenericTool projects the subject, arguments, and display result for a plain tool row.
func setGenericTool(
	entry *Entry, args map[string]any, facts *execution.HistoryFacts, state subfleetmcp.WorkflowCallState, text string,
) {
	// A correction without input may replace the previous output, not treat it as a subject.
	if entry.SoleResult && facts.ToolArgs == nil && facts.ToolSubject.IsNone() {
		entry.Detail = ""
	}
	entry.SoleResult = false
	subject := facts.ToolSubject.OrEmpty()
	preview := collapseWhitespace(subject)
	entry.ToolArgs = FormatToolArguments(args)
	summary := summarizeToolArgs(entry.ToolArgs)
	if facts.ToolArgs != nil || facts.ToolSubject.IsSome() {
		entry.Subject = normalizeNewlines(subject)
		if entry.Subject == normalizeNewlines(summary) {
			entry.Subject = ""
		}
	}
	if facts.ToolArgs != nil || entry.Detail == "" {
		entry.Detail = normalizeNewlines(cmp.Or(preview, summary))
	}
	entry.Result = ""
	if state == subfleetmcp.Pending {
		entry.Detail = cmp.Or(entry.Detail, normalizeNewlines(text))
		return
	}
	entry.Result = normalizeNewlines(text)
	if state == subfleetmcp.Failed {
		entry.Status = StatusFailure
		return
	}
	entry.Status = StatusSuccess
	if entry.Detail == "" {
		entry.SoleResult = entry.Result != ""
		entry.Detail, entry.Result = entry.Result, ""
	} else if text == subject && entry.Detail == preview {
		entry.Result = ""
	}
}
