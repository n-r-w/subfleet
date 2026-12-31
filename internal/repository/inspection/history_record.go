package inspection

import (
	"encoding/json/v2"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/jsonopts"
)

// savedHistoryRecord reads optional members without changing the existing event writer's omission rules.
type savedHistoryRecord struct {
	// BackendID stores the backend-native session identifier when recorded.
	BackendID *string `json:"backend_session_id"`
	// Prompt stores the submitted user or turn prompt text.
	Prompt *string `json:"prompt"`
	// Kind classifies an assistant or tool output event.
	Kind *execution.OutputKind `json:"kind"`
	// Text stores output or status message content.
	Text *string `json:"text"`
	// Tool stores the invoked tool name.
	Tool *string `json:"tool"`
	// ToolServer records the canonical MCP server.
	ToolServer *string `json:"tool_server"`
	// ToolOutput records normalized payload text separately from raw Text.
	ToolOutput *string `json:"tool_output"`
	// ToolID stores the backend call identifier for a tool event.
	ToolID *string `json:"tool_id"`
	// ToolSubject stores the human-readable target summary of a tool call.
	ToolSubject *string `json:"tool_subject"`
	// ToolArgs stores decoded JSON arguments passed to the tool.
	ToolArgs map[string]any `json:"tool_args"`
	// NestedTools contains child observations on the parent event.
	NestedTools execution.NestedTools `json:"nested_tools"`
	// Background marks a tool invocation that moved to the background, when recorded.
	Background *bool `json:"background"`
	// Failed reports whether the event or tool call ended in error.
	Failed *bool `json:"is_error"`
	// StoppedBy identifies the actor or mechanism that terminated the turn or session.
	StoppedBy *string `json:"stopped_by"`
	// Outcome records the terminal outcome of a turn or session.
	Outcome *execution.Outcome `json:"outcome"`
	// Response stores the final assistant response captured on completion.
	Response *string `json:"response"`
	// Failure stores structured diagnostic details for a failed event.
	Failure *savedHistoryFailure `json:"failure"`
	// Detail stores auxiliary diagnostic or state-transition context.
	Detail *string `json:"detail"`
	// PaneScreen stores a captured terminal screen snapshot when available.
	PaneScreen *string `json:"pane_screen"`
	// HandlerID identifies the driver handler that executed the session.
	HandlerID *string `json:"handler_id"`
	// InstalledVersion records the detected backend CLI version.
	InstalledVersion *string `json:"installed_version"`
}

// savedHistoryFailure reads the original diagnostic and retains the presence of its optional classification.
type savedHistoryFailure struct {
	// Code is the machine-readable failure classification.
	Code string `json:"code"`
	// Message is the human-readable failure text.
	Message string `json:"message"`
	// Uncertain reports whether the failure leaves execution state ambiguous.
	Uncertain bool `json:"uncertain"`
	// MayHaveEffects reports whether the failed operation might have produced side effects.
	MayHaveEffects *bool `json:"may_have_effects"`
}

// decodeHistoryFacts converts the persisted representation to neutral values for inspection.
func decodeHistoryFacts(data []byte) (execution.HistoryFacts, error) {
	var record savedHistoryRecord
	if err := json.Unmarshal(data, &record, jsonopts.PreserveNumbers()); err != nil {
		return execution.HistoryFacts{}, err
	}
	var failure mo.Option[execution.HistoryFailure]
	if saved := record.Failure; saved != nil {
		failure = mo.Some(execution.HistoryFailure{
			Code:           saved.Code,
			Message:        saved.Message,
			Uncertain:      saved.Uncertain,
			MayHaveEffects: mo.PointerToOption(saved.MayHaveEffects),
		})
	}

	return execution.HistoryFacts{
		NestedTools:      record.NestedTools,
		ToolBackground:   mo.PointerToOption(record.Background),
		BackendID:        mo.PointerToOption(record.BackendID),
		Prompt:           mo.PointerToOption(record.Prompt),
		OutputKind:       mo.PointerToOption(record.Kind),
		Text:             mo.PointerToOption(record.Text),
		ToolName:         mo.PointerToOption(record.Tool),
		ToolServer:       mo.PointerToOption(record.ToolServer),
		ToolOutput:       mo.PointerToOption(record.ToolOutput),
		ToolCallID:       mo.PointerToOption(record.ToolID),
		ToolSubject:      mo.PointerToOption(record.ToolSubject),
		ToolArgs:         record.ToolArgs,
		Failed:           mo.PointerToOption(record.Failed),
		Outcome:          mo.PointerToOption(record.Outcome),
		StoppedBy:        mo.PointerToOption(record.StoppedBy),
		Response:         mo.PointerToOption(record.Response),
		Failure:          failure,
		Detail:           mo.PointerToOption(record.Detail),
		PaneScreen:       mo.PointerToOption(record.PaneScreen),
		HandlerID:        mo.PointerToOption(record.HandlerID),
		InstalledVersion: mo.PointerToOption(record.InstalledVersion),
		Workflow:         mo.None[workflow.Event](),
	}, nil
}
