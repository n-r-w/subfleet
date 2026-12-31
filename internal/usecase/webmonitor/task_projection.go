package webmonitor

import (
	"cmp"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// attemptProjection holds display decisions indexed by the native observation or journal call.
type attemptProjection struct {
	tools         map[string]int   // Tool IDs map to the first observation's index in the attempt.
	unkeyed       map[int64]int    // Cursor identity when the driver supplied no tool ID.
	matched       map[int]bool     // Matched invocation positions in the attempt.
	failedJournal map[string]bool  // Diagnostic call IDs with a corresponding native result.
	diagnostics   map[int64]string // Complete display diagnostic keyed by failed workflow result cursor.
}

// projectAttempt folds native observations and correlates them against verified journal facts.
func projectAttempt(evidence AttemptEvidence) attemptProjection {
	out := attemptProjection{
		tools:         make(map[string]int),
		unkeyed:       make(map[int64]int),
		matched:       nil,
		failedJournal: make(map[string]bool),
		diagnostics:   make(map[int64]string),
	}
	counterparts := make([]subfleetmcp.CounterpartFact, 0, len(evidence.Delegations)+len(evidence.Calls))
	for i := range evidence.Delegations {
		counterparts = append(counterparts, subfleetmcp.DelegationCounterpart(&evidence.Delegations[i]))
	}
	failed := make(map[string][]*AttemptCall)
	for i := range evidence.Calls {
		call := &evidence.Calls[i]
		if subfleetmcp.WorkflowMutationOp(client.SubfleetServerKey, call.Tool) == "" {
			continue
		}
		if call.Committed {
			counterpart := subfleetmcp.CounterpartFact{
				Op:     call.Tool,
				Fields: subfleetmcp.MatchFields{},
			}
			if event, ok := call.Effect.Get(); ok {
				counterpart = subfleetmcp.WorkflowCounterpart(event)
			}
			counterparts = append(counterparts, counterpart)
		} else if call.Diagnostic != "" {
			failed[call.Tool] = append(failed[call.Tool], call)
		}
	}

	facts, native := out.foldTools(evidence.Native)
	out.matched = subfleetmcp.MatchInvocations(facts, counterparts)
	out.pairFailedCalls(facts, native, failed)
	return out
}

// pairFailedCalls pairs diagnostics by result order, excluding echoes that preceded admission.
func (p attemptProjection) pairFailedCalls(
	facts []subfleetmcp.InvocationFact, native []AttemptNativeTool, failed map[string][]*AttemptCall,
) {
	slices.SortFunc(facts, func(a, b subfleetmcp.InvocationFact) int {
		return cmp.Compare(native[a.Index].Cursor, native[b.Index].Cursor)
	})
	for _, fact := range facts {
		echo := &native[fact.Index]
		if echo.Kind != execution.EventKind(execution.ToolResult) || fact.State != subfleetmcp.Failed ||
			subfleetmcp.WorkflowMutationOp(echo.Item.ToolServer, echo.Item.Tool) == "" {
			continue
		}
		detail := echo.Item.Diagnostic
		if calls := failed[fact.Op]; len(calls) != 0 && calls[0].Admission < echo.Cursor {
			call := calls[0]
			failed[fact.Op] = calls[1:]
			p.failedJournal[call.ID] = true
			if distinctDiagnostic(&echo.Item, call.Diagnostic) {
				if detail != "" {
					detail += "\n"
				}
				detail += call.Diagnostic
			}
		}
		p.diagnostics[echo.Cursor] = detail
	}
}

// foldTools keeps one invocation per tool ID when available, retaining the settled result's evidence.
func (p *attemptProjection) foldTools(
	rows []AttemptNativeTool,
) (facts []subfleetmcp.InvocationFact, native []AttemptNativeTool) {
	for n := range rows {
		row := &rows[n]
		id := row.Item.ToolID
		if i, found := p.tools[id]; found {
			if row.Kind == execution.EventKind(execution.ToolResult) {
				native[i] = *row
			}
			continue
		}
		if id == "" {
			p.unkeyed[row.Cursor] = len(native)
		} else {
			p.tools[id] = len(native)
		}
		native = append(native, *row)
	}
	facts = make([]subfleetmcp.InvocationFact, 0, len(native))
	for i := range native {
		row := &native[i]
		c := &row.Item
		op := subfleetmcp.WorkflowMutationOp(c.ToolServer, c.Tool)
		if subfleetmcp.IsVerifiedDelegation(c.ToolServer, c.Tool) {
			op = c.Tool
		}
		facts = append(facts, subfleetmcp.InvocationFact{
			Index:  i,
			Op:     op,
			State:  observedToolState(row.Kind, c.ToolFailed),
			Fields: subfleetmcp.InvocationFields(op, c.ToolArgs, cmp.Or(c.ToolOutput, c.Text)),
		})
	}
	return facts, native
}

// hidden reports whether a matched counterpart represents this native observation.
func (p attemptProjection) hidden(id string, cursor int64) bool {
	index, found := p.tools[id]
	if id == "" {
		index, found = p.unkeyed[cursor]
	}
	return found && p.matched[index]
}

// observedToolState converts a native call or result to shared projection state.
func observedToolState(kind execution.EventKind, failed bool) subfleetmcp.WorkflowCallState {
	if failed {
		return subfleetmcp.Failed
	}
	if kind == execution.EventKind(execution.ToolResult) {
		return subfleetmcp.Succeeded
	}
	return subfleetmcp.Pending
}

// distinctDiagnostic avoids showing the same diagnostic as both tool output and journal context.
func distinctDiagnostic(item *chat.Item, diagnostic string) bool {
	detail := strings.TrimSpace(diagnostic)
	payload := cmp.Or(item.ToolOutput, item.Text)
	display := subfleetmcp.DisplayToolResult(item.ToolServer, item.Tool, item.ToolOutput, item.Text, subfleetmcp.Failed)
	return detail != strings.TrimSpace(item.Diagnostic) && detail != strings.TrimSpace(item.Text) &&
		detail != strings.TrimSpace(payload) && detail != strings.TrimSpace(subfleetmcp.ToolErrorMessage(payload)) &&
		!subfleetmcp.ContainsToolDiagnostic(display, detail)
}

// projectTaskPage is the common visibility owner for snapshot, pagination, and live delivery.
func projectTaskPage(page ActivityPage) (rows []web.TaskActivity, attempts map[int64]attemptProjection) {
	attempts = make(map[int64]attemptProjection, len(page.Attempts))
	for id, evidence := range page.Attempts {
		attempts[id] = projectAttempt(evidence)
	}
	rows = make([]web.TaskActivity, 0, len(page.Rows))
	for i := range page.Rows {
		row := &page.Rows[i]
		item := taskActivity(row)
		attempt := attempts[row.AttemptID]
		applyTaskProjection(&item, attempt)
		// Correlate visibility and diagnostics before applying known terminal evidence.
		if fact, ok := item.Chat.Get(); ok && row.ToolCompletedAt.IsSome() && genericTaskTool(&item) {
			item.CompletedAt = row.ToolCompletedAt
			fact.ToolFailed = row.ToolResultFailed
			item.Chat = mo.Some(fact)
		}
		rows = append(rows, item)
	}
	return rows, attempts
}

// applyTaskProjection attaches read data and visibility without changing durable evidence.
func applyTaskProjection(row *web.TaskActivity, attempt attemptProjection) {
	c, ok := row.Chat.Get()
	if !ok {
		return
	}
	switch {
	case c.CallID != "":
		row.Hidden = attempt.failedJournal[c.CallID]
		if row.Kind == execution.EventKind(execution.ToolResult) && c.Diagnostic != "" {
			c.ToolFailed = true
		}
	case row.Kind == execution.EventKind(execution.ToolCall), row.Kind == execution.EventKind(execution.ToolResult):
		applyNativeToolProjection(row, &c, attempt)
	}
	c.ToolArgs = subfleetmcp.DisplayToolArgs(c.ToolServer, c.Tool, c.ToolArgs)
	row.Chat = mo.Some(c)
}

// applyNativeToolProjection projects the structured result, operator diagnostic and visibility of a native tool.
func applyNativeToolProjection(row *web.TaskActivity, c *chat.Item, attempt attemptProjection) {
	row.Hidden = !c.ToolFailed && (c.ToolServer == "" || subfleetmcp.IsSubfleet(c.ToolServer)) &&
		attempt.hidden(c.ToolID, row.Cursor)
	if detail, found := attempt.diagnostics[row.Cursor]; found {
		c.Diagnostic = detail
	}
	state := observedToolState(row.Kind, c.ToolFailed)
	payload := cmp.Or(c.ToolOutput, c.Text)
	if op := subfleetmcp.WorkflowReadOp(c.ToolServer, c.Tool); op != "" {
		call := subfleetmcp.ParseWorkflowCall(op, state, c.ToolArgs, payload)
		row.WorkflowCall = mapWorkflowCall(mo.Some(call))
		return
	}
	if call, ok := transcript.ParseSubagentCall(
		c.ToolServer, c.Tool, transcript.SubagentCallState(state), c.ToolArgs, payload,
	); ok {
		row.Subagent = mo.Some(mapSubagentCall(&call))
		// Structured calls own the display payload; raw setup output can contain the issued credential.
		c.Text = ""
		return
	}
	c.Text = subfleetmcp.DisplayToolResult(c.ToolServer, c.Tool, c.ToolOutput, c.Text, state)
}
