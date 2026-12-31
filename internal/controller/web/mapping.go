package web

import (
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// subagentOpInit identifies init calls whose raw JSON payload is omitted from transcript views.
const subagentOpInit = "init"

// sessionMemoryRef emits a subagent locator only for an eligible conversation.
func sessionMemoryRef(s *SessionSummary, memoryEnabled bool) *string {
	if !memoryEnabled || !s.MemoryEligible {
		return nil
	}
	return new(memory.EncodeRef(s.ID, true))
}

// mapWebSessionSummary converts a domain SessionSummary into the Web API model.
func mapWebSessionSummary(s *SessionSummary, memoryEnabled bool) webapi.WebSessionSummary {
	return webapi.WebSessionSummary{
		MemoryRef:          sessionMemoryRef(s, memoryEnabled),
		TranscriptCursor:   s.TranscriptCursor,
		Waiting:            s.Waiting,
		StoppedBy:          s.StoppedBy.ToPointer(),
		Id:                 s.ID,
		LocalId:            s.LocalID,
		OrchestratorId:     s.OrchestratorID,
		RootOrchestratorId: s.RootOrchestratorID,
		ParentSessionId:    s.ParentSessionID.ToPointer(),
		Agent:              s.Agent,
		Initiator:          s.Initiator,
		Cwd:                s.CWD,
		PhysicalCwd:        s.PhysicalCWD,
		Status:             webapi.WebSessionStatus(s.Status),
		Outcome:            mapOutcome(s.Outcome),
		Description:        s.Description,
		HasWriteFault:      s.HasWriteFault,
		WriteFault:         mapFailure(s.WriteFault),
		Failure:            mapFailure(s.Failure),
		ContextUsage:       mapContextUsage(s.ContextUsage),
		Usage:              mapSessionUsage(s.SessionUsage),
		CreatedAt:          s.CreatedAt,
		UpdatedAt:          s.UpdatedAt,
		LastTurnAt:         s.LastTurnAt.ToPointer(),
		LastActivityAt:     s.LastActivityAt.ToPointer(),
		LatestActivityAt:   s.LatestActivityAt,
	}
}

// mapWebSessionDetail converts a domain SessionDetail into the Web API model.
func mapWebSessionDetail(d *SessionDetail, memoryEnabled bool) webapi.WebSessionDetail {
	s := &d.Summary
	return webapi.WebSessionDetail{
		MemoryRef:          sessionMemoryRef(s, memoryEnabled),
		TranscriptCursor:   s.TranscriptCursor,
		Waiting:            s.Waiting,
		StoppedBy:          s.StoppedBy.ToPointer(),
		Id:                 s.ID,
		LocalId:            s.LocalID,
		OrchestratorId:     s.OrchestratorID,
		RootOrchestratorId: s.RootOrchestratorID,
		ParentSessionId:    s.ParentSessionID.ToPointer(),
		Agent:              s.Agent,
		Initiator:          s.Initiator,
		Cwd:                s.CWD,
		PhysicalCwd:        s.PhysicalCWD,
		Status:             webapi.WebSessionStatus(s.Status),
		Outcome:            mapOutcome(s.Outcome),
		Description:        s.Description,
		HasWriteFault:      s.HasWriteFault,
		WriteFault:         mapFailure(s.WriteFault),
		Failure:            mapFailure(s.Failure),
		ContextUsage:       mapContextUsage(s.ContextUsage),
		Usage:              mapSessionUsage(s.SessionUsage),
		CreatedAt:          s.CreatedAt,
		UpdatedAt:          s.UpdatedAt,
		LastTurnAt:         s.LastTurnAt.ToPointer(),
		LastActivityAt:     s.LastActivityAt.ToPointer(),
		LatestActivityAt:   s.LatestActivityAt,
		Backend:            d.Backend,
		Driver:             d.Driver,
		Model:              d.Model.ToPointer(),
		Thinking:           d.Thinking.ToPointer(),
		LastEventSeq:       d.LastEventSeq,
		HasRuntime:         d.HasRuntime,
		Response:           d.Response.ToPointer(),
		TurnStartedAt:      d.TurnStartedAt.ToPointer(),
	}
}

// mapContextUsage converts an optional domain context window snapshot into its Web API pointer.
func mapContextUsage(usage mo.Option[execution.ContextUsage]) *webapi.WebContextUsage {
	u, known := usage.Get()
	if !known {
		return nil
	}
	return &webapi.WebContextUsage{
		UsedTokens:  u.UsedTokens.ToPointer(),
		LimitTokens: u.LimitTokens,
	}
}

// mapSessionUsage converts an optional cumulative session usage snapshot into its Web API pointer.
func mapSessionUsage(usage mo.Option[execution.SessionUsage]) *webapi.WebSessionUsage {
	u, known := usage.Get()
	if !known || !u.Valid() {
		return nil
	}
	var cost *webapi.WebSessionCost
	if c, ok := u.Cost.Get(); ok {
		cost = &webapi.WebSessionCost{
			Amount:   c.Amount,
			Currency: c.Currency,
		}
	}
	return &webapi.WebSessionUsage{
		TotalTokens:       u.TotalTokens.ToPointer(),
		InputTokens:       u.InputTokens.ToPointer(),
		OutputTokens:      u.OutputTokens.ToPointer(),
		CachedInputTokens: u.CachedInputTokens.ToPointer(),
		Cost:              cost,
	}
}

// mapFailure converts an optional execution failure into its Web API pointer.
func mapFailure(failure mo.Option[execution.FailureError]) *webapi.Failure {
	val, ok := failure.Get()
	if !ok {
		return nil
	}
	return &webapi.Failure{
		Code:           val.Code,
		Message:        val.Error(),
		Uncertain:      val.Uncertain,
		MayHaveEffects: mo.EmptyableToOption(val.MayHaveEffects).ToPointer(),
	}
}

// mapFileLinks converts transcript file links to a slice pointer, returning nil when empty.
func mapFileLinks(links []TranscriptFileLink) *[]webapi.TranscriptFileLink {
	if len(links) == 0 {
		return nil
	}
	result := make([]webapi.TranscriptFileLink, 0, len(links))
	for _, link := range links {
		result = append(result, webapi.TranscriptFileLink{
			RawTarget: link.RawTarget,
			Token:     link.Token,
			LineStart: link.LineStart.ToPointer(),
			LineEnd:   link.LineEnd.ToPointer(),
		})
	}
	return &result
}

// mapToolArgLinks keeps argument keys stable across display ordering.
func mapToolArgLinks(links map[string][]TranscriptFileLink) map[string][]webapi.TranscriptFileLink {
	if len(links) == 0 {
		return nil
	}
	out := make(map[string][]webapi.TranscriptFileLink, len(links))
	for key, group := range links {
		if mapped := mapFileLinks(group); mapped != nil {
			out[key] = *mapped
		}
	}
	return out
}

// mapNestedTools exposes commands and results only on detail reads, not repeated timeline snapshots.
func mapNestedTools(tools execution.NestedTools, detail bool) *[]webapi.NestedTool {
	if len(tools) == 0 {
		return nil
	}
	result := make([]webapi.NestedTool, len(tools))
	for i, child := range tools {
		state := webapi.TranscriptToolPending
		if child.Failed {
			state = webapi.TranscriptToolFailed
		} else if child.Done {
			state = webapi.TranscriptToolSucceeded
		}
		result[i] = webapi.NestedTool{
			Id:      child.ID,
			Name:    child.Name,
			Command: nil,
			State:   state,
			Output:  nil,
		}
		if detail {
			result[i].Command = optionalStringPtr(child.Command)
			result[i].Output = optionalStringPtr(child.Output)
		}
	}
	return &result
}

// mapTranscriptEntry adds the standalone SSE index to the shared entry projection.
func mapTranscriptEntry(e *TranscriptEntry) webapi.TranscriptEntry {
	entry := mapSessionTranscriptEntry(e)
	return webapi.TranscriptEntry{
		Index:               e.Index,
		CompletedAt:         entry.CompletedAt,
		CreatedAt:           entry.CreatedAt,
		Detail:              entry.Detail,
		EventKind:           entry.EventKind,
		FileLinks:           entry.FileLinks,
		Hidden:              entry.Hidden,
		Kind:                entry.Kind,
		Outcome:             entry.Outcome,
		Result:              entry.Result,
		Settlement:          entry.Settlement,
		Status:              entry.Status,
		Subagent:            entry.Subagent,
		Subject:             entry.Subject,
		Text:                entry.Text,
		ToolArgs:            entry.ToolArgs,
		ToolName:            entry.ToolName,
		ToolServer:          entry.ToolServer,
		ToolState:           entry.ToolState,
		ToolBackground:      entry.ToolBackground,
		NestedTools:         entry.NestedTools,
		ToolPreview:         entry.ToolPreview,
		ToolPayloadDeferred: entry.ToolPayloadDeferred,
		TurnNumber:          entry.TurnNumber,
		Workflow:            entry.Workflow,
		WorkflowCall:        entry.WorkflowCall,
	}
}

// mapSessionTranscriptEntry maps the entry fields common to REST and standalone SSE.
func mapSessionTranscriptEntry(e *TranscriptEntry) webapi.SessionTranscriptEntry {
	var settlement *webapi.TranscriptSettlement
	if e.Settlement != "" {
		settlement = new(webapi.TranscriptSettlement(e.Settlement))
	}
	var toolState *webapi.TranscriptToolState
	if e.ToolState != "" {
		toolState = new(webapi.TranscriptToolState(e.ToolState))
	}
	var wf *webapi.WorkflowEvent
	if event, ok := e.Workflow.Get(); ok {
		encoded := mapWorkflowEvent(&event)
		wf = &encoded
	}
	var sub *webapi.TranscriptSubagentCall
	if call, ok := e.Subagent.Get(); ok {
		encoded := mapSubagentCall(&call)
		sub = &encoded
	}
	return webapi.SessionTranscriptEntry{
		Kind:                webapi.TranscriptEntryKind(e.Kind),
		Hidden:              e.Hidden,
		TurnNumber:          e.TurnNumber,
		CreatedAt:           e.CreatedAt,
		CompletedAt:         e.CompletedAt.ToPointer(),
		Status:              webapi.TranscriptEntryStatus(e.Status),
		Settlement:          settlement,
		EventKind:           optionalStringPtr(e.EventKind),
		Outcome:             optionalStringPtr(e.Outcome),
		ToolName:            optionalStringPtr(e.ToolName),
		ToolServer:          optionalStringPtr(e.ToolServer),
		ToolState:           toolState,
		ToolBackground:      mo.EmptyableToOption(e.ToolBackground).ToPointer(),
		NestedTools:         mapNestedTools(e.NestedTools, false),
		ToolPreview:         optionalStringPtr(e.ToolPreview),
		ToolPayloadDeferred: mo.EmptyableToOption(e.ToolPayloadDeferred).ToPointer(),
		Text:                optionalStringPtr(e.Text),
		Detail:              optionalStringPtr(e.Detail),
		Subject:             optionalStringPtr(e.Subject),
		Result:              optionalStringPtr(e.Result),
		ToolArgs:            mapTranscriptToolArguments(e.ToolArgs),
		FileLinks:           mapFileLinks(e.FileLinks),
		Workflow:            wf,
		WorkflowCall:        mapWorkflowCall(e.WorkflowCall),
		Subagent:            sub,
	}
}

// mapTranscriptToolArguments preserves argument order and nested file grants.
func mapTranscriptToolArguments(args []TranscriptToolArgument) *[]webapi.TranscriptToolArgument {
	if len(args) == 0 {
		return nil
	}
	items := make([]webapi.TranscriptToolArgument, 0, len(args))
	for _, arg := range args {
		items = append(items, webapi.TranscriptToolArgument{
			FileLinks: mapFileLinks(arg.FileLinks),
			Key:       arg.Key,
			Value:     arg.Value,
		})
	}
	return &items
}

// mapSubagentCall converts a structured subagent_* or init call into its Web API model.
func mapSubagentCall(c *TranscriptSubagentCall) webapi.TranscriptSubagentCall {
	var rawResult *string
	if c.Op != subagentOpInit {
		rawResult = optionalStringPtr(c.RawResult)
	}
	var sessionIDs *[]string
	if len(c.SessionIDs) > 0 {
		cloned := slices.Clone(c.SessionIDs)
		sessionIDs = &cloned
	}
	var inactiveIDs *[]string
	if len(c.WaitInactiveSessionIDs) > 0 {
		inactiveIDs = new(slices.Clone(c.WaitInactiveSessionIDs))
	}
	var waitResults *[]webapi.TranscriptSubagentWaitResult
	if len(c.WaitResults) > 0 {
		items := make([]webapi.TranscriptSubagentWaitResult, 0, len(c.WaitResults))
		for _, item := range c.WaitResults {
			items = append(items, webapi.TranscriptSubagentWaitResult{
				Id:        item.ID,
				Outcome:   item.Outcome,
				StoppedBy: item.StoppedBy.ToPointer(),
				Response:  item.Response.ToPointer(),
			})
		}
		waitResults = &items
	}
	var sessions *[]webapi.TranscriptSubagentStatusSession
	if len(c.Sessions) > 0 {
		items := make([]webapi.TranscriptSubagentStatusSession, 0, len(c.Sessions))
		for _, item := range c.Sessions {
			items = append(items, webapi.TranscriptSubagentStatusSession{
				Id:          item.ID,
				Subagent:    item.Subagent,
				Description: item.Description,
				Status:      item.Status,
				Outcome:     optionalStringPtr(item.Outcome),
			})
		}
		sessions = &items
	}
	return webapi.TranscriptSubagentCall{
		Op:                     webapi.TranscriptSubagentOp(c.Op),
		State:                  webapi.TranscriptSubagentCallState(c.State),
		TargetRole:             optionalStringPtr(c.TargetRole),
		TargetSessionId:        optionalStringPtr(c.TargetSessionID),
		SessionIds:             sessionIDs,
		Cwd:                    optionalStringPtr(c.CWD),
		Description:            optionalStringPtr(c.Description),
		Prompt:                 optionalStringPtr(c.Prompt),
		Message:                optionalStringPtr(c.Message),
		TimeoutSeconds:         c.TimeoutSeconds.ToPointer(),
		RawResult:              rawResult,
		ErrorText:              optionalStringPtr(c.ErrorText),
		ListParsed:             c.ListParsed,
		StartedId:              optionalStringPtr(c.StartedID),
		WaitParsed:             c.WaitParsed,
		WaitTimeout:            c.WaitTimeout,
		StatusParsed:           c.StatusParsed,
		StopOutcome:            optionalStringPtr(c.StopOutcome),
		WaitResults:            waitResults,
		WaitInactiveSessionIds: inactiveIDs,
		Sessions:               sessions,
		InitSubagents:          mapSubagentListItems(c.InitSubagents),
		ListItems:              mapSubagentListItems(c.ListItems),
		AvailableWorkflows:     mapSubagentWorkflowItems(c.AvailableWorkflows),
	}
}

// mapSubagentListItems converts subagent catalog entries, returning nil when empty.
func mapSubagentListItems(items []TranscriptSubagentListItem) *[]webapi.TranscriptSubagentListItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]webapi.TranscriptSubagentListItem, 0, len(items))
	for _, item := range items {
		out = append(out, webapi.TranscriptSubagentListItem{
			Name:        item.Name,
			Description: item.Description,
		})
	}
	return &out
}

// mapSubagentWorkflowItems converts workflow catalog entries, returning nil when empty.
func mapSubagentWorkflowItems(items []TranscriptSubagentWorkflowItem) *[]webapi.TranscriptSubagentWorkflowItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]webapi.TranscriptSubagentWorkflowItem, 0, len(items))
	for _, item := range items {
		out = append(out, webapi.TranscriptSubagentWorkflowItem{
			Id:          item.ID,
			Description: item.Description,
		})
	}
	return &out
}

// mapWorkflowEvent converts a workflow lifecycle event into its Web API model.
func mapWorkflowEvent(event *workflow.Event) webapi.WorkflowEvent {
	return webapi.WorkflowEvent{
		RunId:               event.RunID,
		WorkflowId:          event.WorkflowID,
		Revision:            event.Revision,
		Kind:                webapi.WorkflowEventKind(event.Kind),
		From:                mapWorkflowStage(event.From),
		To:                  mapWorkflowStage(event.To),
		Ground:              event.Ground.ToPointer(),
		Basis:               event.Basis.ToPointer(),
		Reason:              event.Reason.ToPointer(),
		SuccessorId:         event.SuccessorID.ToPointer(),
		SuccessorWorkflowId: event.SuccessorWorkflow.ToPointer(),
		SuccessorStage:      mapWorkflowStage(event.SuccessorStage),
		CreatedAt:           event.CreatedAt,
	}
}

// mapWorkflowStage converts an optional workflow stage reference to its Web API pointer.
func mapWorkflowStage(stage mo.Option[workflow.StageRef]) *webapi.WorkflowStage {
	ref, ok := stage.Get()
	if !ok {
		return nil
	}
	return &webapi.WorkflowStage{
		Id:      ref.ID,
		Summary: ref.Summary,
	}
}

// mapTaskWorktree exposes recovery availability only for a removed checkout.
func mapTaskWorktree(value mo.Option[TaskWorktree]) *webapi.WebTaskWorktree {
	w, ok := value.Get()
	if !ok {
		return nil
	}
	var ownership *webapi.WebWorktreeOwnership
	if own, present := w.Ownership.Get(); present {
		ownership = new(webapi.WebWorktreeOwnership(own))
	}
	return &webapi.WebTaskWorktree{
		Id:             w.ID.ToPointer(),
		Path:           w.Path,
		Branch:         w.Branch.ToPointer(),
		IsLinked:       w.IsLinked,
		Ownership:      ownership,
		ChatCount:      w.ChatCount,
		Removed:        w.Removed,
		BranchExists:   mo.TupleToOption(w.BranchExists, w.Removed).ToPointer(),
		BranchOccupied: mo.TupleToOption(w.BranchOccupied, w.Removed).ToPointer(),
	}
}

// optionalStringPtr returns nil for an empty string and a pointer otherwise.
func optionalStringPtr(value string) *string {
	if value == "" {
		return nil
	}
	return new(value)
}
