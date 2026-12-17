package webmonitor

import (
	"encoding/json/v2"
	"slices"
	"time"

	"github.com/samber/mo"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/transcript"
)

func mapTranscriptEntry(entry *transcript.Entry) webcontroller.TranscriptEntry {
	var args []webcontroller.TranscriptToolArgument
	if len(entry.ToolArgs) > 0 {
		args = make([]webcontroller.TranscriptToolArgument, 0, len(entry.ToolArgs))
		for _, arg := range entry.ToolArgs {
			args = append(args, webcontroller.TranscriptToolArgument{
				Key:   arg.Key,
				Value: arg.Value,
			})
		}
	}
	var subagent mo.Option[webcontroller.TranscriptSubagentCall]
	if call, ok := entry.Subagent.Get(); ok {
		subagent = mo.Some(mapSubagentCall(&call))
	}
	return webcontroller.TranscriptEntry{
		Index:      entry.Index,
		Kind:       string(entry.Kind),
		Hidden:     entry.Hidden,
		TurnNumber: entry.TurnNumber,
		CreatedAt:  entry.CreatedAt,
		Settlement: entry.Settlement,
		EventKind:  string(entry.EventKind),
		Outcome:    string(entry.Outcome),
		ToolName:   entry.ToolName,
		ToolState:  string(entry.ToolState),
		Text:       entry.Text,
		Detail:     entry.Detail,
		Result:     entry.Result,
		ToolArgs:   args,
		Workflow:   entry.Workflow,
		Subagent:   subagent,
		Status:     string(entry.Status),
	}
}

func mapSubagentCall(call *transcript.SubagentCall) webcontroller.TranscriptSubagentCall {
	var waitResults []webcontroller.TranscriptSubagentWaitResult
	if len(call.WaitResults) > 0 {
		waitResults = make([]webcontroller.TranscriptSubagentWaitResult, 0, len(call.WaitResults))
		for _, item := range call.WaitResults {
			waitResults = append(waitResults, webcontroller.TranscriptSubagentWaitResult{
				ID:       item.ID,
				Outcome:  item.Outcome,
				Response: item.Response,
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
		Op:                 string(call.Op),
		State:              string(call.State),
		TargetRole:         call.TargetRole,
		TargetSessionID:    call.TargetSessionID,
		SessionIDs:         slices.Clone(call.SessionIDs),
		CWD:                call.CWD,
		Description:        call.Description,
		Prompt:             call.Prompt,
		Message:            call.Message,
		Mode:               call.Mode,
		TimeoutSeconds:     call.TimeoutSeconds,
		RawResult:          call.RawResult,
		ErrorText:          call.ErrorText,
		ListParsed:         call.ListParsed,
		StartedID:          call.StartedID,
		WaitParsed:         call.WaitParsed,
		WaitTimeout:        call.WaitTimeout,
		StatusParsed:       call.StatusParsed,
		StopOutcome:        call.StopOutcome,
		WaitResults:        waitResults,
		Sessions:           sessions,
		InitSubagents:      mapSubagentListItems(call.InitSubagents),
		ListItems:          mapSubagentListItems(call.ListItems),
		AvailableWorkflows: mapSubagentWorkflowItems(call.AvailableWorkflows),
	}
}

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

func mapTranscriptPatches(patches []transcript.Patch) []webcontroller.TranscriptPatch {
	out := make([]webcontroller.TranscriptPatch, 0, len(patches))
	for i := range patches {
		out = append(out, webcontroller.TranscriptPatch{
			Op:    string(patches[i].Op),
			Entry: mapTranscriptEntry(&patches[i].Entry),
		})
	}
	return out
}

// normalizedFailure holds only comparable scalar fields for deterministic JSON summary comparison.
type normalizedFailure struct {
	Code           string `json:"code"`
	Message        string `json:"message"`
	Uncertain      bool   `json:"uncertain"`
	MayHaveEffects bool   `json:"may_have_effects"`
}

// normalizedSessionSummary holds all wire-visible SessionDetail fields in deterministic JSON form.
type normalizedSessionSummary struct {
	ID               string             `json:"id"`
	LocalID          string             `json:"local_id"`
	Agent            string             `json:"agent"`
	Initiator        string             `json:"initiator"`
	CWD              string             `json:"cwd"`
	PhysicalCWD      string             `json:"physical_cwd"`
	Status           state.Status       `json:"status"`
	Outcome          *state.Outcome     `json:"outcome,omitempty"`
	Description      string             `json:"description"`
	HasWriteFault    bool               `json:"has_write_fault"`
	WriteFault       *normalizedFailure `json:"write_fault,omitempty"`
	Failure          *normalizedFailure `json:"failure,omitempty"`
	CreatedAt        string             `json:"created_at"`
	UpdatedAt        string             `json:"updated_at"`
	LastTurnAt       *string            `json:"last_turn_at,omitempty"`
	LastActivityAt   *string            `json:"last_activity_at,omitempty"`
	LatestActivityAt string             `json:"latest_activity_at"`
	OrchestratorID   string             `json:"orchestrator_id"`
	Backend          string             `json:"backend"`
	Driver           string             `json:"driver"`
	Model            *string            `json:"model,omitempty"`
	Thinking         *string            `json:"thinking,omitempty"`
	LastEventSeq     int64              `json:"last_event_seq"`
	HasRuntime       bool               `json:"has_runtime"`
	Response         *string            `json:"response,omitzero"`
	TurnStartedAt    *string            `json:"turn_started_at,omitempty"`
}

// canonicalSessionSummaryBytes encodes SessionDetail into canonical JSON for safe change detection.
func canonicalSessionSummaryBytes(detail *webcontroller.SessionDetail) ([]byte, error) {
	s := &detail.Summary
	normalized := normalizedSessionSummary{
		ID:               s.ID,
		LocalID:          s.LocalID,
		Agent:            s.Agent,
		Initiator:        s.Initiator,
		CWD:              s.CWD,
		PhysicalCWD:      s.PhysicalCWD,
		Status:           s.Status,
		Outcome:          s.Outcome.ToPointer(),
		Description:      s.Description,
		HasWriteFault:    s.HasWriteFault,
		WriteFault:       normalizeFailure(s.WriteFault),
		Failure:          normalizeFailure(s.Failure),
		CreatedAt:        s.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:        s.UpdatedAt.UTC().Format(time.RFC3339Nano),
		LastTurnAt:       formatOptionalTime(s.LastTurnAt),
		LastActivityAt:   formatOptionalTime(s.LastActivityAt),
		LatestActivityAt: s.LatestActivityAt.UTC().Format(time.RFC3339Nano),
		OrchestratorID:   detail.OrchestratorID,
		Backend:          detail.Backend,
		Driver:           detail.Driver,
		Model:            detail.Model.ToPointer(),
		Thinking:         detail.Thinking.ToPointer(),
		LastEventSeq:     detail.LastEventSeq,
		HasRuntime:       detail.HasRuntime,
		Response:         detail.Response.ToPointer(),
		TurnStartedAt:    formatOptionalTime(detail.TurnStartedAt),
	}
	return json.Marshal(normalized)
}

func normalizeFailure(failure mo.Option[state.FailureError]) *normalizedFailure {
	val, ok := failure.Get()
	if !ok {
		return nil
	}
	return &normalizedFailure{
		Code:           val.Code,
		Message:        val.Error(),
		Uncertain:      val.Uncertain,
		MayHaveEffects: val.MayHaveEffects,
	}
}

func formatOptionalTime(value mo.Option[time.Time]) *string {
	ts, ok := value.Get()
	if !ok {
		return nil
	}
	return new(ts.UTC().Format(time.RFC3339Nano))
}
