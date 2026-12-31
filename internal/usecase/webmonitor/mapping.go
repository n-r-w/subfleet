package webmonitor

import (
	"slices"
	"time"

	"github.com/samber/mo"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/pkg/fileref"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
)

// mapTranscriptEntry converts one semantic transcript entry and its file links into web controller format.
func (s *Service) mapTranscriptEntry(
	entry *transcript.Entry,
	sessionID, sessionCWD string,
) webcontroller.TranscriptEntry {
	origin := webcontroller.FileOrigin{
		Kind: webcontroller.FileOriginSession,
		ID:   sessionID,
	}
	var args []webcontroller.TranscriptToolArgument
	if len(entry.ToolArgs) > 0 {
		args = make([]webcontroller.TranscriptToolArgument, 0, len(entry.ToolArgs))
		for _, arg := range entry.ToolArgs {
			var links []webcontroller.TranscriptFileLink
			if entry.Kind == transcript.Tool {
				links = s.fileLinks(toolTargets(arg.Key, arg.Value), origin, sessionCWD)
			}
			args = append(args, webcontroller.TranscriptToolArgument{
				FileLinks: links,
				Key:       arg.Key,
				Value:     arg.Value,
			})
		}
	}
	var subagent mo.Option[webcontroller.TranscriptSubagentCall]
	if call, ok := entry.Subagent.Get(); ok {
		subagent = mo.Some(mapSubagentCall(&call))
	}
	var targets []fileref.Target
	switch entry.Kind {
	case transcript.Answer:
		targets = fileref.MarkdownTargets(entry.Text)
	case transcript.Prompt:
		targets = fileref.PlainTargets(entry.Text)
	case transcript.Thinking, transcript.Tool, transcript.Subagent, transcript.Workflow, transcript.Diagnostic,
		transcript.SessionStarted, transcript.SessionSuspended, transcript.TurnFailed, transcript.TurnFinishedOther,
		transcript.InterruptDiagnostic, transcript.LifecycleFailure, transcript.UnknownEvent:
		// Tool links belong only to individual arguments; other entry text is not scanned.
	}
	return webcontroller.TranscriptEntry{
		FileLinks:           s.fileLinks(targets, origin, sessionCWD),
		Index:               entry.Index,
		Kind:                string(entry.Kind),
		Hidden:              entry.Hidden,
		TurnNumber:          entry.TurnNumber,
		CreatedAt:           entry.CreatedAt,
		CompletedAt:         entry.CompletedAt,
		Settlement:          entry.Settlement,
		EventKind:           string(entry.EventKind),
		Outcome:             string(entry.Outcome),
		ToolName:            entry.ToolName,
		ToolServer:          entry.ToolServer,
		ToolState:           string(entry.ToolState),
		ToolBackground:      entry.ToolBackground,
		NestedTools:         entry.NestedTools,
		ToolPreview:         "",
		ToolPayloadDeferred: deferNestedPayload(entry.NestedTools),
		Text:                entry.Text,
		Detail:              entry.Detail,
		Subject:             entry.Subject,
		Result:              displayTranscriptResult(entry),
		ToolArgs:            args,
		Workflow:            entry.Workflow,
		WorkflowCall:        mapWorkflowCall(entry.WorkflowCall),
		Subagent:            subagent,
		Status:              string(entry.Status),
	}
}

// mapSubagentCall converts a semantic subagent call payload into web controller format.
func mapSubagentCall(call *transcript.SubagentCall) webcontroller.TranscriptSubagentCall {
	var waitResults []webcontroller.TranscriptSubagentWaitResult
	if len(call.WaitResults) > 0 {
		waitResults = make([]webcontroller.TranscriptSubagentWaitResult, 0, len(call.WaitResults))
		for _, item := range call.WaitResults {
			waitResults = append(waitResults, webcontroller.TranscriptSubagentWaitResult{
				ID:        item.ID,
				Outcome:   item.Outcome,
				StoppedBy: item.StoppedBy,
				Response:  item.Response,
			})
		}
	}
	var sessions []webcontroller.TranscriptSubagentStatusSession
	if len(call.Sessions) > 0 {
		sessions = make([]webcontroller.TranscriptSubagentStatusSession, 0, len(call.Sessions))
		for _, item := range call.Sessions {
			sessions = append(sessions, webcontroller.TranscriptSubagentStatusSession{
				ID:          item.ID,
				Subagent:    item.Subagent,
				Description: item.Description,
				Status:      item.Status,
				Outcome:     item.Outcome,
			})
		}
	}
	return webcontroller.TranscriptSubagentCall{
		Op:                     string(call.Op),
		State:                  string(call.State),
		TargetRole:             call.TargetRole,
		TargetSessionID:        call.TargetSessionID,
		SessionIDs:             slices.Clone(call.SessionIDs),
		CWD:                    call.CWD,
		Description:            call.Description,
		Prompt:                 call.Prompt,
		Message:                call.Message,
		TimeoutSeconds:         call.TimeoutSeconds,
		RawResult:              call.RawResult,
		ErrorText:              call.ErrorText,
		ListParsed:             call.ListParsed,
		StartedID:              call.StartedID,
		WaitParsed:             call.WaitParsed,
		WaitTimeout:            call.WaitTimeout,
		StatusParsed:           call.StatusParsed,
		StopOutcome:            call.StopOutcome,
		WaitResults:            waitResults,
		WaitInactiveSessionIDs: call.WaitInactiveSessionIDs,
		Sessions:               sessions,
		InitSubagents:          mapSubagentListItems(call.InitSubagents),
		ListItems:              mapSubagentListItems(call.ListItems),
		AvailableWorkflows:     mapSubagentWorkflowItems(call.AvailableWorkflows),
	}
}

// mapSubagentListItems converts semantic subagent list items into web controller format.
func mapSubagentListItems(items []transcript.SubagentListItem) []webcontroller.TranscriptSubagentListItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]webcontroller.TranscriptSubagentListItem, 0, len(items))
	for _, item := range items {
		out = append(out, webcontroller.TranscriptSubagentListItem{
			Name:        item.Name,
			Description: item.Description,
		})
	}
	return out
}

// mapSubagentWorkflowItems converts semantic subagent workflow items into web controller format.
func mapSubagentWorkflowItems(items []transcript.SubagentWorkflowItem) []webcontroller.TranscriptSubagentWorkflowItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]webcontroller.TranscriptSubagentWorkflowItem, 0, len(items))
	for _, item := range items {
		out = append(out, webcontroller.TranscriptSubagentWorkflowItem{
			ID:          item.ID,
			Description: item.Description,
		})
	}
	return out
}

// mapTranscriptPatches converts a slice of semantic transcript patches into web controller format.
func (s *Service) mapTranscriptPatches(
	patches []transcript.Patch,
	sessionID, sessionCWD string,
) []webcontroller.TranscriptPatch {
	out := make([]webcontroller.TranscriptPatch, 0, len(patches))
	for i := range patches {
		out = append(out, webcontroller.TranscriptPatch{
			Op:    string(patches[i].Op),
			Entry: s.mapTranscriptEntry(&patches[i].Entry, sessionID, sessionCWD),
		})
	}
	return out
}

// normalizedFailure holds only comparable scalar fields for deterministic summary comparison.
type normalizedFailure struct {
	Code           string // Machine-readable failure classification code.
	Message        string // Rendered failure message text.
	Uncertain      bool   // Reports whether the execution outcome is uncertain.
	MayHaveEffects bool   // Reports whether the failure may have caused side effects.
}

// normalizedSessionBase holds wire-visible SessionSummary fields in comparable value form.
type normalizedSessionBase struct {
	MemoryEligible     bool                              // Whether the session can expose a memory reference when enabled.
	TranscriptCursor   int64                             // Highest cursor affecting session history.
	Waiting            bool                              // Active wait flag on the session.
	ID                 string                            // Operator session identifier.
	LocalID            string                            // Backend-local session identifier.
	OrchestratorID     string                            // Direct owning orchestrator identifier.
	RootOrchestratorID string                            // Top-level orchestrator identifier.
	ParentSessionID    mo.Option[string]                 // Optional parent session identifier.
	Agent              string                            // Configured subagent role name.
	Initiator          string                            // Identity that initiated the session.
	CWD                string                            // Requested working directory path.
	PhysicalCWD        string                            // Resolved canonical working directory path.
	Status             execution.Status                  // Effective session lifecycle status.
	Outcome            mo.Option[execution.Outcome]      // Latest turn outcome, when settled.
	StoppedBy          mo.Option[string]                 // Identity that stopped the session, when stopped.
	Description        string                            // Short session task description.
	HasWriteFault      bool                              // Reports whether a write fault affects the session.
	WriteFault         mo.Option[normalizedFailure]      // Normalized live or stored write fault.
	Failure            mo.Option[normalizedFailure]      // Normalized execution failure diagnostic.
	ContextUsage       mo.Option[execution.ContextUsage] // Latest reported context window footprint.
	SessionUsage       mo.Option[execution.SessionUsage] // Cumulative backend-reported token usage and cost.
	CreatedAt          string                            // RFC3339Nano UTC creation timestamp.
	UpdatedAt          string                            // RFC3339Nano UTC last update timestamp.
	LastTurnAt         mo.Option[string]                 // Optional RFC3339Nano UTC last turn timestamp.
	LastActivityAt     mo.Option[string]                 // Optional RFC3339Nano UTC last activity timestamp.
	LatestActivityAt   string                            // RFC3339Nano UTC combined latest activity timestamp.
}

// normalizedSessionSummary holds all wire-visible SessionDetail fields in comparable value form.
type normalizedSessionSummary struct {
	Summary       normalizedSessionBase // Normalized session summary fields shared with task digests.
	Backend       string                // Backend identifier.
	Driver        string                // Driver kind string.
	Model         mo.Option[string]     // Optional selected model name.
	Thinking      mo.Option[string]     // Optional selected thinking level.
	LastEventSeq  int64                 // Last committed event sequence number.
	HasRuntime    bool                  // Reports whether an active runtime handle exists.
	Response      mo.Option[string]     // Optional latest turn response text.
	TurnStartedAt mo.Option[string]     // Optional RFC3339Nano UTC active turn start time.
}

// normalizeSessionBase converts SessionSummary into a comparable value struct.
func normalizeSessionBase(s *webcontroller.SessionSummary) normalizedSessionBase {
	return normalizedSessionBase{
		MemoryEligible:     s.MemoryEligible,
		TranscriptCursor:   s.TranscriptCursor,
		Waiting:            s.Waiting,
		ID:                 s.ID,
		LocalID:            s.LocalID,
		OrchestratorID:     s.OrchestratorID,
		RootOrchestratorID: s.RootOrchestratorID,
		ParentSessionID:    s.ParentSessionID,
		Agent:              s.Agent,
		Initiator:          s.Initiator,
		CWD:                s.CWD,
		PhysicalCWD:        s.PhysicalCWD,
		Status:             s.Status,
		Outcome:            s.Outcome,
		StoppedBy:          s.StoppedBy,
		Description:        s.Description,
		HasWriteFault:      s.HasWriteFault,
		WriteFault:         normalizeFailure(s.WriteFault),
		Failure:            normalizeFailure(s.Failure),
		ContextUsage:       s.ContextUsage,
		SessionUsage:       s.SessionUsage,
		CreatedAt:          s.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:          s.UpdatedAt.UTC().Format(time.RFC3339Nano),
		LastTurnAt:         formatOptionalTime(s.LastTurnAt),
		LastActivityAt:     formatOptionalTime(s.LastActivityAt),
		LatestActivityAt:   s.LatestActivityAt.UTC().Format(time.RFC3339Nano),
	}
}

// normalizeSessionSummary converts SessionDetail into a comparable value struct for safe change detection.
func normalizeSessionSummary(detail *webcontroller.SessionDetail) normalizedSessionSummary {
	return normalizedSessionSummary{
		Summary:       normalizeSessionBase(&detail.Summary),
		Backend:       detail.Backend,
		Driver:        detail.Driver,
		Model:         detail.Model,
		Thinking:      detail.Thinking,
		LastEventSeq:  detail.LastEventSeq,
		HasRuntime:    detail.HasRuntime,
		Response:      detail.Response,
		TurnStartedAt: formatOptionalTime(detail.TurnStartedAt),
	}
}

// normalizeFailure converts an optional FailureError into a comparable scalar struct.
func normalizeFailure(failure mo.Option[execution.FailureError]) mo.Option[normalizedFailure] {
	val, ok := failure.Get()
	if !ok {
		return mo.None[normalizedFailure]()
	}
	return mo.Some(normalizedFailure{
		Code:           val.Code,
		Message:        val.Error(),
		Uncertain:      val.Uncertain,
		MayHaveEffects: val.MayHaveEffects,
	})
}

// formatOptionalTime formats an optional timestamp as UTC RFC3339Nano.
func formatOptionalTime(value mo.Option[time.Time]) mo.Option[string] {
	ts, ok := value.Get()
	if !ok {
		return mo.None[string]()
	}
	return mo.Some(ts.UTC().Format(time.RFC3339Nano))
}
