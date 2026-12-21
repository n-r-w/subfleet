package webmonitor

import (
	"cmp"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// attemptProjection holds display decisions indexed by the native observation or journal call.
type attemptProjection struct {
	tools         map[string]int   // Tool IDs map to the first observation's index in the attempt.
	unkeyed       map[int64]int    // Cursor identity when the driver supplied no tool ID.
	matched       map[int]bool     // Matched invocation positions in the attempt.
	failedJournal map[string]bool  // Diagnostic call IDs with a corresponding native result.
	diagnostics   map[int64]string // Distinct operator diagnostic text keyed by native result cursor.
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
	// Diagnostic pairing is independent of suppression of successful calls. Pair at most one journal failure per echo.
	for _, fact := range facts {
		if fact.State != subfleetmcp.Failed || len(failed[fact.Op]) == 0 {
			continue
		}
		call := failed[fact.Op][0]
		failed[fact.Op] = failed[fact.Op][1:]
		echo := &native[fact.Index]
		out.failedJournal[call.ID] = true
		if distinctDiagnostic(&echo.Item, call.Diagnostic) {
			out.diagnostics[echo.Cursor] = call.Diagnostic
		}
	}
	return out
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
	return detail != strings.TrimSpace(item.Diagnostic) && detail != strings.TrimSpace(item.Text) &&
		detail != strings.TrimSpace(payload) && detail != strings.TrimSpace(subfleetmcp.ToolErrorMessage(payload))
}

// projectTaskPage is the common visibility owner for snapshot, pagination, and live delivery.
func (s *Service) projectTaskPage(
	task string,
	page ActivityPage,
) (rows []web.TaskActivity, attempts map[int64]attemptProjection) {
	attempts = make(map[int64]attemptProjection, len(page.Attempts))
	for id, evidence := range page.Attempts {
		attempts[id] = projectAttempt(evidence)
	}
	rows = make([]web.TaskActivity, 0, len(page.Rows))
	for i := range page.Rows {
		row := &page.Rows[i]
		item := s.taskActivity(task, row)
		attempt := attempts[row.AttemptID]
		applyTaskProjection(&item, attempt)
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
	c.ToolArgs = subfleetmcp.SanitizeToolArgs(c.ToolArgs)
	row.Chat = mo.Some(c)
}

// applyNativeToolProjection projects the structured result, operator diagnostic and visibility of a native tool.
func applyNativeToolProjection(row *web.TaskActivity, c *chat.Item, attempt attemptProjection) {
	row.Hidden = !c.ToolFailed && (c.ToolServer == "" || subfleetmcp.IsSubfleet(c.ToolServer)) &&
		attempt.hidden(c.ToolID, row.Cursor)
	if detail := attempt.diagnostics[row.Cursor]; detail != "" {
		if c.Diagnostic == "" {
			c.Diagnostic = detail
		} else {
			c.Diagnostic += "\n" + detail
		}
	}
	if op := subfleetmcp.WorkflowReadOp(c.ToolServer, c.Tool); op != "" {
		call := subfleetmcp.ParseWorkflowCall(
			op, observedToolState(row.Kind, c.ToolFailed), c.ToolArgs, cmp.Or(c.ToolOutput, c.Text),
		)
		row.WorkflowCall = mapWorkflowCall(mo.Some(call))
	}
}
