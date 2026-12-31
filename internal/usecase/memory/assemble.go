package memory

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// historyBlock is sanitized text attached to an exact rendered entry.
type historyBlock struct {
	kind   memory.BlockKind  // Content category.
	text   string            // Sanitized visible content.
	cursor int64             // Activity cursor of the rendered entry.
	slot   int               // Stable delegated slot or zero for managed rows.
	stamp  time.Time         // Time of the rendered entry.
	child  mo.Option[string] // Durable navigation reference to a child.
}

// historyTurn groups the chronological blocks of one durable attempt or prompt.
type historyTurn struct {
	number int64          // Durable attempt or prompt number.
	blocks []historyBlock // Projected blocks in rendered order.
}

// assembledHistory is the affected suffix of a durable conversation.
type assembledHistory struct {
	watermark Watermark     // Latest source position read.
	turns     []historyTurn // Ordered projected turns, including affected empty turns.
}

// readHistory applies one of the two text selection policies to a canonical conversation.
func (s *Service) readHistory(
	ctx context.Context,
	c Conversation,
	after Watermark,
	settled bool,
) (assembledHistory, error) {
	req := ConversationRead{
		Key:         c.Key,
		After:       after,
		SettledOnly: settled,
	}
	if c.ParentID.IsSome() {
		history, err := s.history.ReadDelegatedConversation(ctx, req)
		if err != nil {
			return assembledHistory{}, err
		}
		return assembleDelegated(history, settled), nil
	}
	history, err := s.history.ReadManagedConversation(ctx, req)
	if err != nil {
		return assembledHistory{}, err
	}
	return assembleManaged(history, settled), nil
}

// makeBlock constructs a sanitized block without a child reference.
func makeBlock(kind memory.BlockKind, text string, cursor int64, slot int, stamp time.Time) historyBlock {
	return historyBlock{
		kind:   kind,
		text:   sanitize(text),
		cursor: cursor,
		slot:   slot,
		stamp:  stamp,
		child:  mo.None[string](),
	}
}

// appendBlock excludes empty text and consolidates a hidden echo into its visible counterpart's category.
func appendBlock(blocks []historyBlock, block historyBlock) []historyBlock {
	if strings.TrimSpace(block.text) == "" {
		return blocks
	}
	for i := len(blocks) - 1; i >= 0 && blocks[i].cursor == block.cursor && blocks[i].slot == block.slot; i-- {
		if blocks[i].kind == block.kind {
			if blocks[i].text != block.text {
				blocks[i].text = joinText(blocks[i].text, block.text)
			}
			if block.child.IsSome() {
				blocks[i].child = block.child
			}
			return blocks
		}
	}
	return append(blocks, block)
}

// orderBlocks restores timeline order after replay and consolidates shared anchor categories.
func orderBlocks(blocks []historyBlock) []historyBlock {
	slices.SortStableFunc(blocks, func(a, b historyBlock) int {
		return cmp.Or(cmp.Compare(a.cursor, b.cursor), cmp.Compare(a.slot, b.slot))
	})
	var result []historyBlock
	for _, block := range blocks {
		result = appendBlock(result, block)
	}
	return result
}

// assembleManaged converts durable managed attempts using Workbench row identity and visibility.
func assembleManaged(history ManagedConversation, settled bool) assembledHistory {
	out := assembledHistory{
		watermark: history.Watermark,
		turns:     nil,
	}
	for i := range history.Attempts {
		attempt := &history.Attempts[i]
		if settled && attempt.Outcome.IsNone() {
			continue
		}
		out.turns = append(out.turns, historyTurn{
			number: attempt.ID,
			blocks: managedBlocks(attempt, settled),
		})
	}
	if !settled && len(history.ChildSettlements) != 0 {
		// These timeline rows belong to the child, not to any managed turn.
		var independent historyTurn
		for i := range history.ChildSettlements {
			child := &history.ChildSettlements[i]
			independent.blocks = append(independent.blocks, child.Result.block(child.Cursor, 0, child.CreatedAt))
		}
		out.turns = append(out.turns, independent)
	}
	return out
}

// managedRow carries both the last folded item and the first visible position of the row.
type managedRow struct {
	item   ManagedItem // Final authoritative snapshot.
	cursor int64       // First rendered position.
	stamp  time.Time   // Creation time of the first rendered item.
}

// managedKey mirrors Workbench identity for mutable rows and independent settlements.
func managedKey(item *ManagedItem) string {
	switch {
	case item.Kind == execution.OrdinaryPosted || item.Kind == execution.SteerPosted || item.Kind == execution.TurnSteered:
		return "prompt:" + strconv.FormatInt(item.Cursor, 10)
	case item.Kind == execution.InputSent || item.Kind == execution.TurnAccepted || item.Kind == execution.InputQueued:
		if item.Item.ID != "" {
			return "instruction:" + item.Item.ID
		}
	case item.Kind == execution.TurnFinished && item.Item.Text == "":
	case nativeTool(item.Kind) && item.Item.ToolID != "":
		return "tool:" + item.Item.ToolID
	case item.Item.ID != "":
		return "item:" + item.Item.ID
	}
	return strconv.FormatInt(item.Cursor, 10)
}

// nativeTool reports whether the row describes a native invocation or result.
func nativeTool(kind execution.EventKind) bool {
	return kind == execution.EventKind(execution.ToolCall) || kind == execution.EventKind(execution.ToolResult)
}

// nativeState maps a folded tool row to the shared matcher vocabulary.
func nativeState(kind execution.EventKind, failed bool) subfleetmcp.WorkflowCallState {
	if failed {
		return subfleetmcp.Failed
	}
	if kind == execution.EventKind(execution.ToolResult) {
		return subfleetmcp.Succeeded
	}
	return subfleetmcp.Pending
}

// foldManaged builds visible row snapshots, discarding whitespace-only thinking prefixes and replacements.
func foldManaged(items []ManagedItem) []managedRow {
	rows := make(map[string]managedRow)
	for i := range items {
		item := items[i]
		key := managedKey(&item)
		row, ok := rows[key]
		switch {
		case nativeTool(item.Kind):
			foldManagedTool(&row, &item)
		case ok:
			combineManagedText(&item, &row.item)
		default:
			row.cursor, row.stamp = item.Cursor, item.CreatedAt
		}
		if blankThinking(&item) {
			delete(rows, key)
			continue
		}
		row.item = item
		rows[key] = row
	}
	out := make([]managedRow, 0, len(rows))
	for key := range rows {
		out = append(out, rows[key])
	}
	slices.SortFunc(out, func(a, b managedRow) int { return cmp.Compare(a.cursor, b.cursor) })
	return out
}

// foldManagedTool adapts the memory row to the shared tool projection while retaining the latest journal metadata.
func foldManagedTool(row *managedRow, item *ManagedItem) {
	previous := transcript.ManagedTool{
		Cursor:      row.cursor,
		CreatedAt:   row.stamp,
		CompletedAt: mo.None[time.Time](),
		Kind:        row.item.Kind,
		Item:        row.item.Item,
	}
	folded := previous.Merge(&transcript.ManagedTool{
		Cursor:      item.Cursor,
		CreatedAt:   item.CreatedAt,
		CompletedAt: mo.None[time.Time](),
		Kind:        item.Kind,
		Item:        item.Item,
	})
	item.Item = folded.Item
	row.cursor, row.stamp = folded.Cursor, folded.CreatedAt
}

// combineManagedText keeps the displayed prompt on admission and appends prose deltas.
func combineManagedText(item, prev *ManagedItem) {
	switch {
	case item.Kind == execution.TurnAccepted:
		item.Item.Text = prev.Item.Text
		item.HasImages = prev.HasImages
	case item.Item.Delta:
		item.Item.Text = prev.Item.Text + item.Item.Text
	}
}

// blankThinking identifies snapshots that do not occupy a visible reasoning row.
func blankThinking(item *ManagedItem) bool {
	c := &item.Item
	return item.Kind == execution.EventKind(execution.Thinking) && strings.TrimSpace(c.Text) == "" &&
		c.Diagnostic == "" && c.Tool == "" && c.ToolSubject == "" && c.ToolArgs == nil && !c.ToolFailed
}

// managedCounterparts matches folded native tool rows to exact visible journal positions.
func managedCounterparts(attempt *ManagedAttempt, rows []managedRow) map[int]int64 {
	var facts []subfleetmcp.InvocationFact
	var counterparts []subfleetmcp.CounterpartFact
	var anchors []int64
	for i := range attempt.Calls {
		call := &attempt.Calls[i]
		counterparts = append(counterparts, subfleetmcp.DelegationCounterpart(&call.Action))
		anchors = append(anchors, call.Cursor)
	}
	for i := range attempt.WorkflowCalls {
		call := &attempt.WorkflowCalls[i]
		if !call.Committed {
			continue
		}
		fact := subfleetmcp.CounterpartFact{
			Op:     call.Tool,
			Fields: subfleetmcp.MatchFields{},
		}
		if event, ok := call.Effect.Get(); ok {
			fact = subfleetmcp.WorkflowCounterpart(event)
		}
		counterparts = append(counterparts, fact)
		anchors = append(anchors, call.EffectCursor.OrEmpty())
	}
	for i := range rows {
		row := &rows[i].item
		if !nativeTool(row.Kind) {
			continue
		}
		c := &row.Item
		op := subfleetmcp.WorkflowMutationOp(c.ToolServer, c.Tool)
		if subfleetmcp.IsVerifiedDelegation(c.ToolServer, c.Tool) {
			op = c.Tool
		}
		if op == "" {
			continue
		}
		facts = append(facts, subfleetmcp.InvocationFact{
			Index:  i,
			Op:     op,
			State:  nativeState(row.Kind, c.ToolFailed),
			Fields: subfleetmcp.InvocationFields(op, c.ToolArgs, cmp.Or(c.ToolOutput, c.Text)),
		})
	}
	matched := subfleetmcp.MatchInvocationIndices(facts, counterparts)
	out := make(map[int]int64, len(matched))
	for row, index := range matched {
		out[row] = anchors[index]
	}
	return out
}

// managedBlocks assembles visible text and moves matched native echoes onto their journal rows.
func managedBlocks(attempt *ManagedAttempt, settled bool) []historyBlock {
	rows := foldManaged(attempt.Items)
	matched := managedCounterparts(attempt, rows)
	var blocks []historyBlock
	for i := range attempt.Calls {
		call := &attempt.Calls[i]
		block := actionBlock(&call.Action, call.Cursor, 0, call.Action.InvokedAt)
		blocks = append(blocks, block)
	}
	for i := range rows {
		row := &rows[i]
		if anchor, hidden := matched[i]; hidden {
			if anchor == 0 {
				continue
			} // A committed no-event workflow has no visible jump target.
			row.cursor = anchor
		}
		blocks = append(blocks, managedRowBlocks(row, settled)...)
	}
	return orderBlocks(blocks)
}

// managedRowBlocks maps one rendered managed row to its text categories.
func managedRowBlocks(row *managedRow, settled bool) []historyBlock {
	item := &row.item
	c := &item.Item
	if wf, ok := item.Workflow.Get(); ok {
		return []historyBlock{makeBlock(memory.BlockToolCall, workflowText(wf), row.cursor, 0, row.stamp)}
	}
	if nativeTool(item.Kind) {
		marker, output := toolContent(
			c.ToolServer,
			c.Tool,
			c.ToolSubject,
			c.ToolArgs,
			c.ToolOutput,
			c.Text,
			nativeState(item.Kind, c.ToolFailed),
		)
		blocks := []historyBlock{makeBlock(memory.BlockToolCall, marker, row.cursor, 0, row.stamp)}
		if item.Kind == execution.EventKind(execution.ToolResult) &&
			(!settled || subfleetmcp.MemoryOp(c.ToolServer, c.Tool) == "") {
			blocks = append(
				blocks,
				makeBlock(memory.BlockToolOutput, joinText(output, c.Diagnostic), row.cursor, 0, row.stamp),
			)
		}
		return blocks
	}
	var kind memory.BlockKind
	text := c.Text
	switch item.Kind {
	case execution.InputQueued, execution.InputSent, execution.TurnAccepted, execution.TurnSteered,
		execution.OrdinaryPosted, execution.SteerPosted:
		kind = memory.BlockUser
	case execution.EventKind(execution.Text):
		kind = memory.BlockAssistant
	case execution.EventKind(execution.Thinking):
		kind = memory.BlockThinking
	case execution.TurnFinished:
		kind = memory.BlockOutcome
		if text != "" && item.Outcome.OrEmpty() == execution.Completed {
			kind = memory.BlockAssistant
		}
		text = cmp.Or(text, c.Diagnostic, string(item.Outcome.OrEmpty()))
	case execution.SessionCreated, execution.BackendBound, execution.Output, execution.SteeringFailed,
		execution.ObservationLost, execution.ProcessExited, execution.SessionSuspended, execution.SubmissionFailed,
		execution.LaunchBound, execution.RuntimeBound, execution.RuntimeReleased, execution.CheckpointSaved,
		execution.InterruptIntent, execution.RuntimeCleanupBlocked, execution.RuntimeReleaseFailed, execution.WorkflowEvent,
		execution.SteerAdmitted, execution.OutgoingChange:
		return nil
	default:
		return nil
	}
	return []historyBlock{makeBlock(kind, text, row.cursor, 0, row.stamp)}
}

// actionBlock emits a verified journal marker and a child reference for a started subagent.
func actionBlock(action *delegation.Action, cursor int64, slot int, stamp time.Time) historyBlock {
	local := action.TargetLocalID.OrEmpty()
	block := makeBlock(memory.BlockToolCall, joinText(action.Tool, local), cursor, slot, stamp)
	if id, ok := action.TargetID.Get(); ok && subfleetmcp.IsVerifiedDelegation(client.SubfleetServerKey, action.Tool) &&
		action.Tool == delegation.Start {
		block.child = mo.Some(memory.EncodeRef(id, true))
	}
	return block
}
