package watch

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
	"github.com/n-r-w/subfleet/internal/usecase/transcript"
)

// Transcript heading and status format templates.
const (
	promptHeading         = "▸  Prompt · Turn %d"               // promptHeading labels the recorded prompt and its turn.
	answerHeading         = "●  Assistant"                      // answerHeading labels Markdown output.
	thinkingHeading       = "∴  Thinking"                       // thinkingHeading labels backend reasoning.
	diagnosticHeading     = "×  Error"                          // diagnosticHeading labels backend diagnostic errors.
	toolWaiting           = "○  %s"                             // toolWaiting marks a tool without a recorded result.
	toolSucceeded         = "✓  %s"                             // toolSucceeded marks a completed tool call.
	toolFailed            = "×  %s failed"                      // toolFailed marks a failed tool call.
	sessionStartedHeading = "•  Session started"                // sessionStartedHeading marks session creation.
	sessionSuspendHeading = "■  Session suspended"              // sessionSuspendHeading marks handle suspension.
	turnFailedHeading     = "×  Turn %d failed"                 // turnFailedHeading labels a failed turn settlement.
	turnFinishedHeading   = "■  Turn %d %s"                     // turnFinishedHeading labels other turn settlements.
	finishedFallback      = "finished"                          // finishedFallback labels an empty turn outcome.
	interruptDiagHeading  = "×  Interrupt diagnostic · Turn %d" // interruptDiagHeading labels an interrupt fault.
	lifecycleFailHeading  = "×  %s"                             // lifecycleFailHeading labels lifecycle failure events.
	unknownEventHeading   = "•  Event: %s"                      // unknownEventHeading labels unrecognized event kinds.
)

// history delegates transcript projection to transcript.Projector and adapts semantic entries to viewdata.
type history struct {
	projector transcript.Projector // Semantic transcript projector tracking revisions and subagent roles.
	entries   []viewdata.Entry     // Projected viewdata entries kept in arrival order.
}

// Snapshot returns the current projected transcript entries, learned roles, and mutation counters.
func (h *history) Snapshot() viewdata.HistorySnapshot {
	return viewdata.HistorySnapshot{
		Entries:        h.entries,
		SubagentRoles:  h.projector.SubagentRoles(),
		Revision:       h.projector.Revision(),
		ReflowRevision: h.projector.ReflowRevision(),
	}
}

// Entries returns the projected entries in arrival order.
func (h *history) Entries() []viewdata.Entry { return h.entries }

// SubagentRoles returns the session_id -> role mappings learned from projected subagent tool calls.
func (h *history) SubagentRoles() map[string]string { return h.projector.SubagentRoles() }

// Revision increments whenever entries are added or mutated, or when learned subagent roles change.
func (h *history) Revision() uint64 { return h.projector.Revision() }

// ReflowRevision increments whenever an existing entry or learned subagent role is mutated in place.
func (h *history) ReflowRevision() uint64 { return h.projector.ReflowRevision() }

// Apply projects one committed Operator event through transcript.Projector and applies its patches locally.
func (h *history) Apply(event *execution.HistoryEvent) {
	if event == nil {
		return
	}
	res := h.projector.Apply(*event)
	for i := range res.Patches {
		patch := &res.Patches[i]
		mapped := mapTranscriptEntry(&patch.Entry)
		switch patch.Op {
		case transcript.PatchAppend:
			h.entries = append(h.entries, mapped)
		case transcript.PatchUpdate:
			h.entries[patch.Entry.Index] = mapped
		}
	}
}

// mapTranscriptEntry converts one semantic transcript entry into a watch viewdata entry.
func mapTranscriptEntry(e *transcript.Entry) viewdata.Entry {
	out := viewdata.Entry{
		Kind:         viewdata.PlainEntry,
		Title:        "",
		ToolServer:   e.ToolServer,
		Settlement:   e.Settlement,
		Detail:       e.Detail,
		Result:       e.Result,
		Args:         nil,
		Workflow:     mo.None[viewdata.WorkflowEvent](),
		WorkflowCall: mo.None[viewdata.WorkflowCall](),
		Subagent:     mo.None[viewdata.SubagentCall](),
		Hidden:       e.Hidden,
		Status:       mapEntryStatus(e.Status),
	}
	switch e.Kind {
	case transcript.Prompt:
		out.Kind = viewdata.PromptEntry
		out.Title = fmt.Sprintf(promptHeading, e.TurnNumber)
		out.Detail = e.Text
	case transcript.Answer:
		out.Kind = viewdata.AnswerEntry
		out.Title = answerHeading
		out.Detail = e.Text
	case transcript.Tool:
		out.Kind = viewdata.ToolEntry
		out.Title = formatToolTitle(e)
		out.Args = mapToolArgs(e.ToolArgs)
	case transcript.Subagent:
		out.Kind = viewdata.SubagentEntry
		out.Subagent = mapSubagentCallOption(e.Subagent)
	case transcript.Workflow:
		out.Kind = viewdata.WorkflowEntry
		out.Workflow = mapDomainWorkflowOption(e.Workflow)
		out.WorkflowCall = mapWorkflowCall(e.WorkflowCall)
	case transcript.Thinking,
		transcript.Diagnostic,
		transcript.SessionStarted,
		transcript.SessionSuspended,
		transcript.TurnFailed,
		transcript.TurnFinishedOther,
		transcript.InterruptDiagnostic,
		transcript.LifecycleFailure,
		transcript.UnknownEvent:
		out.Title, out.Detail = mapPlainEntryContent(e)
	}
	return out
}

// mapPlainEntryContent resolves the heading and detail text for non-structured transcript entries.
func mapPlainEntryContent(e *transcript.Entry) (title, detail string) {
	switch e.Kind {
	case transcript.Thinking:
		return thinkingHeading, e.Text
	case transcript.Diagnostic:
		return diagnosticHeading, e.Text
	case transcript.SessionStarted:
		return sessionStartedHeading, ""
	case transcript.SessionSuspended:
		return sessionSuspendHeading, e.Detail
	case transcript.TurnFailed:
		return fmt.Sprintf(turnFailedHeading, e.TurnNumber), e.Detail
	case transcript.TurnFinishedOther:
		outcome := cmp.Or(collapseWhitespace(string(e.Outcome)), finishedFallback)
		return fmt.Sprintf(turnFinishedHeading, e.TurnNumber, outcome), ""
	case transcript.InterruptDiagnostic:
		return fmt.Sprintf(interruptDiagHeading, e.TurnNumber), e.Detail
	case transcript.LifecycleFailure:
		return fmt.Sprintf(lifecycleFailHeading, eventLabel(e.EventKind)), e.Detail
	case transcript.UnknownEvent:
		return fmt.Sprintf(unknownEventHeading, collapseWhitespace(string(e.EventKind))), e.Detail
	case transcript.Prompt, transcript.Answer, transcript.Tool, transcript.Subagent, transcript.Workflow:
		return "", e.Detail
	default:
		return "", e.Detail
	}
}

// formatToolTitle formats the tool row heading according to its execution state.
func formatToolTitle(e *transcript.Entry) string {
	const qualifiedTool = "%s/%s"
	name := e.ToolName
	if e.ToolServer != "" && !subfleetmcp.IsSubfleet(e.ToolServer) {
		name = fmt.Sprintf(qualifiedTool, e.ToolServer, name)
	}
	switch e.ToolState {
	case transcript.ToolSucceeded:
		return fmt.Sprintf(toolSucceeded, name)
	case transcript.ToolFailed:
		return fmt.Sprintf(toolFailed, name)
	case transcript.ToolPending:
		return fmt.Sprintf(toolWaiting, name)
	}
	return fmt.Sprintf(toolWaiting, name)
}

// mapWorkflowCall passes only user-facing structured fields to the terminal renderer.
func mapWorkflowCall(value mo.Option[subfleetmcp.WorkflowCall]) mo.Option[viewdata.WorkflowCall] {
	call, ok := value.Get()
	if !ok {
		return mo.None[viewdata.WorkflowCall]()
	}
	var runs, definitions []viewdata.WorkflowReadItem
	if call.Runs != nil {
		runs = make([]viewdata.WorkflowReadItem, 0, len(call.Runs))
		for _, run := range call.Runs {
			runs = append(runs, viewdata.WorkflowReadItem{
				WorkflowID:  run.WorkflowID,
				StageID:     run.StageID,
				CWD:         run.CWD,
				Description: run.Description,
			})
		}
	}
	if call.Workflows != nil {
		definitions = make([]viewdata.WorkflowReadItem, 0, len(call.Workflows))
		for _, def := range call.Workflows {
			definitions = append(definitions, viewdata.WorkflowReadItem{
				WorkflowID:  def.ID,
				StageID:     "",
				CWD:         "",
				Description: def.Description,
			})
		}
	}
	return mo.Some(viewdata.WorkflowCall{
		Op:           string(call.Op),
		State:        string(call.State),
		WorkflowID:   call.WorkflowID,
		StageID:      call.StageID,
		StageSummary: call.StageSummary,
		RunStatus:    call.RunStatus,
		Reason:       call.Reason,
		CWD:          call.CWD,
		Runs:         runs,
		Workflows:    definitions,
		ErrorText:    call.ErrorText,
		RawResult:    workflowReadFallback(&call),
	})
}

// workflowReadFallback keeps plain result text but leaves opaque mechanics in diagnostic history.
func workflowReadFallback(call *subfleetmcp.WorkflowCall) string {
	const runIDKey, revisionKey = "run_id", "revision"
	const unsupportedResult = "The workflow returned an unrecognized result."
	raw := call.RawResult
	if strings.Contains(raw, runIDKey) || strings.Contains(raw, revisionKey) ||
		(call.RunID != "" && strings.Contains(raw, call.RunID)) {
		return unsupportedResult
	}
	return raw
}

// mapEntryStatus translates a transcript entry status into the corresponding viewdata status.
func mapEntryStatus(status transcript.EntryStatus) viewdata.EntryStatus {
	switch status {
	case transcript.StatusNeutral:
		return viewdata.StatusNeutral
	case transcript.StatusInfo:
		return viewdata.StatusInfo
	case transcript.StatusAssistant:
		return viewdata.StatusAssistant
	case transcript.StatusSuccess:
		return viewdata.StatusSuccess
	case transcript.StatusWarning:
		return viewdata.StatusWarning
	case transcript.StatusFailure:
		return viewdata.StatusFailure
	default:
		return viewdata.StatusNeutral
	}
}

// mapToolArgs converts transcript tool arguments into viewdata key-value pairs.
func mapToolArgs(args []transcript.ToolArgument) []viewdata.ToolArgument {
	if args == nil {
		return nil
	}
	out := make([]viewdata.ToolArgument, len(args))
	for i, arg := range args {
		out[i] = viewdata.ToolArgument{
			Key:   arg.Key,
			Value: arg.Value,
		}
	}
	return out
}

// mapDomainWorkflowOption converts an optional domain workflow event into viewdata format.
func mapDomainWorkflowOption(src mo.Option[workflow.Event]) mo.Option[viewdata.WorkflowEvent] {
	ev, ok := src.Get()
	if !ok {
		return mo.None[viewdata.WorkflowEvent]()
	}
	return mo.Some(viewdata.WorkflowEvent{
		RunID:               ev.RunID,
		WorkflowID:          ev.WorkflowID,
		Revision:            ev.Revision,
		Kind:                viewdata.WorkflowEventKind(ev.Kind),
		From:                mapDomainStageRef(ev.From),
		To:                  mapDomainStageRef(ev.To),
		Ground:              ev.Ground,
		Basis:               ev.Basis,
		Reason:              ev.Reason,
		SuccessorID:         ev.SuccessorID,
		SuccessorWorkflowID: ev.SuccessorWorkflow,
		SuccessorStage:      mapDomainStageRef(ev.SuccessorStage),
		CreatedAt:           ev.CreatedAt,
	})
}

// mapDomainStageRef converts an optional domain workflow stage reference into viewdata format.
func mapDomainStageRef(src mo.Option[workflow.StageRef]) mo.Option[viewdata.WorkflowStage] {
	st, ok := src.Get()
	if !ok {
		return mo.None[viewdata.WorkflowStage]()
	}
	return mo.Some(viewdata.WorkflowStage{
		ID:      st.ID,
		Summary: st.Summary,
	})
}

// mapSubagentCallOption converts an optional semantic subagent call into viewdata format.
func mapSubagentCallOption(src mo.Option[transcript.SubagentCall]) mo.Option[viewdata.SubagentCall] {
	c, ok := src.Get()
	if !ok {
		return mo.None[viewdata.SubagentCall]()
	}
	return mo.Some(viewdata.SubagentCall{
		Op:             viewdata.SubagentOp(c.Op),
		State:          mapSubagentCallState(c.State),
		Subagent:       c.TargetRole,
		SessionID:      c.TargetSessionID,
		SessionIDs:     c.SessionIDs,
		Description:    c.Description,
		CWD:            c.CWD,
		Prompt:         c.Prompt,
		Message:        c.Message,
		Mode:           c.Mode,
		TimeoutSeconds: c.TimeoutSeconds,
		RawResult:      c.RawResult,
		ErrorText:      c.ErrorText,
		InitSubagents:  mapSubagentListItems(c.InitSubagents),
		InitWorkflows:  mapSubagentWorkflowItems(c.AvailableWorkflows),
		ListParsed:     c.ListParsed,
		ListItems:      mapSubagentListItems(c.ListItems),
		StartedID:      c.StartedID,
		WaitParsed:     c.WaitParsed,
		WaitTimeout:    c.WaitTimeout,
		WaitResults:    mapSubagentWaitResults(c.WaitResults),
		StatusParsed:   c.StatusParsed,
		Sessions:       mapSubagentStatusSessions(c.Sessions),
		StopOutcome:    c.StopOutcome,
	})
}

// mapSubagentCallState translates a semantic subagent call state into viewdata format.
func mapSubagentCallState(state transcript.SubagentCallState) viewdata.SubagentCallState {
	switch state {
	case transcript.SubagentPending:
		return viewdata.SubagentPending
	case transcript.SubagentSucceeded:
		return viewdata.SubagentSucceeded
	case transcript.SubagentFailed:
		return viewdata.SubagentFailed
	default:
		return viewdata.SubagentPending
	}
}

// mapSubagentListItems converts subagent role list entries into viewdata format.
func mapSubagentListItems(items []transcript.SubagentListItem) []viewdata.SubagentListItem {
	if items == nil {
		return nil
	}
	out := make([]viewdata.SubagentListItem, len(items))
	for i, item := range items {
		out[i] = viewdata.SubagentListItem{
			Name:        item.Name,
			Description: item.Description,
		}
	}
	return out
}

// mapSubagentWorkflowItems converts available workflow entries into viewdata format.
func mapSubagentWorkflowItems(items []transcript.SubagentWorkflowItem) []viewdata.SubagentWorkflowItem {
	if items == nil {
		return nil
	}
	out := make([]viewdata.SubagentWorkflowItem, len(items))
	for i, item := range items {
		out[i] = viewdata.SubagentWorkflowItem{
			ID:          item.ID,
			Description: item.Description,
		}
	}
	return out
}

// mapSubagentWaitResults converts subagent wait outcomes into viewdata format.
func mapSubagentWaitResults(items []transcript.SubagentWaitResult) []viewdata.SubagentWaitResult {
	if items == nil {
		return nil
	}
	out := make([]viewdata.SubagentWaitResult, len(items))
	for i, item := range items {
		out[i] = viewdata.SubagentWaitResult{
			ID:       item.ID,
			Outcome:  item.Outcome,
			Response: item.Response,
		}
	}
	return out
}

// mapSubagentStatusSessions converts subagent status session summaries into viewdata format.
func mapSubagentStatusSessions(items []transcript.SubagentStatusSession) []viewdata.SubagentStatusSession {
	if items == nil {
		return nil
	}
	out := make([]viewdata.SubagentStatusSession, len(items))
	for i, item := range items {
		out[i] = viewdata.SubagentStatusSession{
			ID:          item.ID,
			Subagent:    item.Subagent,
			Description: item.Description,
			Status:      item.Status,
			Outcome:     item.Outcome,
		}
	}
	return out
}

// eventLabel turns an Operator event name into a readable diagnostic heading.
func eventLabel(kind execution.EventKind) string {
	return collapseWhitespace(strings.ReplaceAll(string(kind), "_", " "))
}

// collapseWhitespace normalizes line endings and collapses consecutive whitespace into single spaces.
func collapseWhitespace(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(text, "\r\n", "\n")), " ")
}
