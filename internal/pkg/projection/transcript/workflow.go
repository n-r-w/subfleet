package transcript

import (
	"cmp"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// SetVerifiedActions enables journal-backed delegation matching and updates every affected prompt.
func (p *Projector) SetVerifiedActions(actions []delegation.Action) []Patch {
	byPrompt := make(map[int64][]delegation.Action)
	for i := range actions {
		action := &actions[i]
		if prompt, ok := action.CallerPrompt.Get(); ok &&
			subfleetmcp.IsVerifiedDelegation(client.SubfleetServerKey, action.Tool) {
			byPrompt[prompt] = append(byPrompt[prompt], *action)
		}
	}
	old := p.verified.OrEmpty()
	p.verified = mo.Some(byPrompt)
	var patches []Patch
	for prompt := range old {
		if _, present := byPrompt[prompt]; !present {
			patches = append(patches, p.matchPrompt(prompt, -1)...)
		}
	}
	for prompt := range byPrompt {
		patches = append(patches, p.matchPrompt(prompt, -1)...)
	}
	slices.SortFunc(patches, func(a, b Patch) int { return cmp.Compare(a.Entry.Index, b.Entry.Index) })
	return patches
}

// isCorrelationTool identifies canonical operations that can overlap journal entries.
func isCorrelationTool(server, name string) bool {
	return subfleetmcp.WorkflowMutationOp(server, name) != "" || subfleetmcp.IsVerifiedDelegation(server, name)
}

// workflowEvent projects a lifecycle event and recomputes the containing prompt's tool matches.
func (p *Projector) workflowEvent(ev *execution.HistoryEvent, wf *workflow.Event) ApplyResult {
	entry := newEntry(Workflow, ev.PromptNumber, ev.CreatedAt, ev.Kind, "", "", workflowEntryStatus(wf.Kind))
	entry.Workflow = mo.Some(*wf)
	added := p.appendEntry(entry, entryMeta{})
	patches := p.matchPrompt(ev.PromptNumber, added.Entry.Index)
	return ApplyResult{
		Patches:      append(patches, added),
		RolesChanged: false,
	}
}

// matchPrompt applies correlation to the whole turn; skip is the index the caller will emit separately.
func (p *Projector) matchPrompt(prompt int64, skip int) []Patch {
	var invocations []subfleetmcp.InvocationFact
	var counterparts []subfleetmcp.CounterpartFact
	var targets []EchoTarget
	actions := p.verified.OrEmpty()[prompt]
	for i := range actions {
		counterparts = append(counterparts, subfleetmcp.DelegationCounterpart(&actions[i]))
		targets = append(targets, EchoTarget{
			ActionID:   mo.Some(actions[i].ID),
			EntryIndex: mo.None[int](),
		})
	}
	for _, i := range p.groups[prompt] {
		entry, meta := &p.entries[i], &p.meta[i]
		if event, ok := entry.Workflow.Get(); ok {
			counterparts = append(counterparts, subfleetmcp.WorkflowCounterpart(event))
			targets = append(targets, EchoTarget{
				ActionID:   mo.None[string](),
				EntryIndex: mo.Some(i),
			})
			continue
		}
		op := subfleetmcp.WorkflowMutationOp(entry.ToolServer, meta.name)
		if p.verified.IsSome() && subfleetmcp.IsVerifiedDelegation(entry.ToolServer, meta.name) {
			op = meta.name
		}
		if op == "" {
			continue
		}
		invocations = append(invocations, subfleetmcp.InvocationFact{
			Index:  i,
			Op:     op,
			State:  invocationState(entry.ToolState),
			Fields: meta.fields,
		})
	}
	matched := subfleetmcp.MatchInvocationIndices(invocations, counterparts)
	var patches []Patch
	for _, i := range p.groups[prompt] {
		entry := &p.entries[i]
		index, hidden := matched[i]
		p.meta[i].echoOf = mo.None[EchoTarget]()
		if hidden {
			p.meta[i].echoOf = mo.Some(targets[index])
		}
		if entry.Hidden != hidden {
			entry.Hidden = hidden
			if i != skip {
				patches = append(patches, Patch{
					Op:    PatchUpdate,
					Entry: *entry,
				})
			}
		}
	}
	return patches
}

// invocationState maps an observed tool lifecycle to the shared matcher vocabulary.
func invocationState(state ToolState) subfleetmcp.WorkflowCallState {
	switch state {
	case ToolFailed:
		return subfleetmcp.Failed
	case ToolSucceeded:
		return subfleetmcp.Succeeded
	case ToolPending:
		return subfleetmcp.Pending
	}
	return subfleetmcp.Pending
}

// workflowEntryStatus maps workflow exits to StatusSuccess and all other transitions to StatusInfo.
func workflowEntryStatus(kind workflow.EventKind) EntryStatus {
	if kind == workflow.EventExit {
		return StatusSuccess
	}
	return StatusInfo
}
