package memory

import (
	"cmp"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// replayAnchors maps projected identities back to the exact finalized rendered rows.
type replayAnchors struct {
	journal map[string]*transcript.SessionRow // Verified invocation points by action ID.
	entries map[int]*transcript.SessionRow    // Workflow and native rows by projector index.
}

// at finds the visible counterpart for a hidden native echo.
func (a replayAnchors) at(target transcript.EchoTarget) *transcript.SessionRow {
	if id, ok := target.ActionID.Get(); ok {
		return a.journal[id]
	}
	return a.entries[target.EntryIndex.OrEmpty()]
}

// collectReplayAnchors indexes exact workflow entries and independent verified journal rows.
func collectReplayAnchors(rows []transcript.SessionRow) replayAnchors {
	out := replayAnchors{
		journal: make(map[string]*transcript.SessionRow),
		entries: make(map[int]*transcript.SessionRow),
	}
	for i := range rows {
		row := &rows[i]
		if entry, ok := row.Entry.Get(); ok {
			out.entries[entry.Index] = row
		}
		if point, ok := row.Point.Get(); ok && point.Seq == 0 {
			out.journal[point.ID] = row
		}
	}
	return out
}

// assembleDelegated reuses finalized projector slots, including those occupied by hidden rows.
func assembleDelegated(history DelegatedConversation, settled bool) assembledHistory {
	replay := transcript.NewSessionReplay(history.Actions, sanitizeArguments)
	for i := range history.Events {
		event := &history.Events[i]
		replay.Apply(*event, history.Positions[event.Seq])
	}
	rows := replay.Rows(history.Points)
	actions := make(map[string]*delegation.Action, len(history.Actions))
	for i := range history.Actions {
		action := &history.Actions[i]
		actions[action.ID] = action
	}
	anchors := collectReplayAnchors(rows)
	turns := make(map[int64][]historyBlock)
	var last int64
	for i := range rows {
		row := &rows[i]
		if row.PromptNumber > 0 {
			last = row.PromptNumber
		}
		if point, ok := row.Point.Get(); ok {
			if number, block, found := delegatedPoint(row, point, last, actions, history.Settlements); found {
				turns[number] = append(turns[number], block)
			}
			continue
		}
		number := row.PromptNumber
		// Even an empty affected prompt must participate in index replacement.
		turns[number] = append(turns[number], delegatedRow(row, anchors, settled)...)
	}
	out := assembledHistory{
		watermark: history.Watermark,
		turns:     make([]historyTurn, 0, len(turns)),
	}
	for number, blocks := range turns {
		out.turns = append(out.turns, historyTurn{
			number: number,
			blocks: orderBlocks(blocks),
		})
	}
	slices.SortFunc(out.turns, func(a, b historyTurn) int { return cmp.Compare(a.number, b.number) })
	return out
}

// delegatedPoint projects an independent verified call or settlement rather than its raw event.
func delegatedPoint(
	row *transcript.SessionRow,
	point transcript.SessionPoint,
	last int64,
	actions map[string]*delegation.Action,
	settlements map[ChildPointKey]ChildSettlement,
) (number int64, block historyBlock, found bool) {
	if action := actions[point.ID]; action != nil && point.Seq == 0 {
		return action.CallerPrompt.OrElse(last), actionBlock(action, row.Cursor, row.Slot, row.CreatedAt), true
	}
	if result, ok := settlements[ChildPointKey{
		SessionID: point.ID,
		Seq:       point.Seq,
	}]; ok {
		return last, result.block(row.Cursor, row.Slot, row.CreatedAt), true
	}
	return 0, historyBlock{}, false
}

// delegatedRow moves hidden echo content onto the exact visible counterpart before assembly.
func delegatedRow(row *transcript.SessionRow, anchors replayAnchors, settled bool) []historyBlock {
	entry, hasEntry := row.Entry.Get()
	if target, ok := row.EchoOf.Get(); ok {
		if anchor := anchors.at(target); anchor != nil {
			return delegatedBlocks(&entry, anchor, settled)
		}
		return nil
	}
	if !transcript.VisibleSessionRow(row.Entry, false, row.Outcome) {
		return nil
	}
	if hasEntry {
		return delegatedBlocks(&entry, row, settled)
	}
	return []historyBlock{
		makeBlock(memory.BlockOutcome, string(row.Outcome.OrEmpty()), row.Cursor, row.Slot, row.CreatedAt),
	}
}

// delegatedBlocks maps a finalized row's result and invocation separately to the same anchor.
func delegatedBlocks(entry *transcript.Entry, row *transcript.SessionRow, settled bool) []historyBlock {
	kind := memory.BlockOutcome
	text := joinText(entry.Text, entry.Detail)
	var result string
	switch entry.Kind {
	case transcript.Prompt:
		kind, text = memory.BlockUser, entry.Text
	case transcript.Answer:
		kind, text = memory.BlockAssistant, entry.Text
	case transcript.Thinking:
		kind, text = memory.BlockThinking, entry.Text
	case transcript.Tool:
		kind = memory.BlockToolCall
		text, result = delegatedTool(entry, settled)
	case transcript.Subagent:
		call := entry.Subagent.OrEmpty()
		kind, text = memory.BlockToolCall, joinText(
			string(call.Op),
			call.TargetRole,
			call.TargetSessionID,
			call.Description,
			call.Prompt,
			call.Message,
		)
		result = subagentResult(call)
	case transcript.Workflow:
		kind = memory.BlockToolCall
		if event, ok := entry.Workflow.Get(); ok {
			text = workflowText(event)
		} else {
			call := entry.WorkflowCall.OrEmpty()
			text, result = string(call.Op), workflowReadText(call)
		}
	case transcript.Diagnostic, transcript.SessionStarted, transcript.SessionSuspended,
		transcript.TurnFailed, transcript.TurnFinishedOther, transcript.InterruptDiagnostic,
		transcript.LifecycleFailure, transcript.UnknownEvent:
		text = cmp.Or(text, string(row.Outcome.OrEmpty()), string(entry.Outcome))
	}
	blocks := []historyBlock{makeBlock(kind, text, row.Cursor, row.Slot, row.CreatedAt)}
	if result != "" {
		blocks = append(blocks, makeBlock(memory.BlockToolOutput, result, row.Cursor, row.Slot, row.CreatedAt))
	}
	return blocks
}

// delegatedTool keeps promoted Detail-only results verbatim while using one anchor for both categories.
func delegatedTool(entry *transcript.Entry, settled bool) (text, result string) {
	args := make([]string, 0, len(entry.ToolArgs)+1)
	args = append(args, entry.ToolName)
	for _, arg := range entry.ToolArgs {
		args = append(args, arg.Key+": "+arg.Value)
	}
	text = joinText(strings.Join(args, " "), entry.Subject)
	if settled && subfleetmcp.MemoryOp(entry.ToolServer, entry.ToolName) != "" {
		return text, ""
	}
	if entry.SoleResult ||
		entry.ToolState == transcript.ToolPending && entry.Subject == "" && len(entry.ToolArgs) == 0 {
		return text, sanitizeToolBody(entry.ToolServer, entry.ToolName, entry.Detail)
	}
	return text, sanitizeToolBody(entry.ToolServer, entry.ToolName, entry.Result)
}
