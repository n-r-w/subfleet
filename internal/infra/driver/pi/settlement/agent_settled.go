// Package settlement implements Pi's per-turn message observation and agent_settled outcome calculation.
package settlement

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
)

const (
	roleToolResult = "toolResult" // roleToolResult identifies an executed tool's message.
	blockText      = "text"       // blockText is a model text block.
	blockThinking  = "thinking"   // blockThinking is a reasoning block.
	blockToolCall  = "toolCall"   // blockToolCall identifies a model tool invocation.

	reasonStop    = "stop"    // reasonStop marks successful assistant completion.
	reasonToolUse = "toolUse" // reasonToolUse continues the turn with tools.

)

// Result holds the terminal settlement and failure classification for one Pi turn.
type Result struct {
	Settlement execution.Settlement // Normalized final outcome reported to execution.
	Aborted    bool                 // Whether agent_settled reported an aborted turn.
	HasFailure bool                 // Whether an assistant error occurred independent of abort.
}

// Observation keeps response candidates until Pi emits its settlement marker.
type Observation struct {
	text            string                      // Latest non-empty assistant answer text.
	failure         error                       // Non-abort assistant failure retained until recovery.
	cancellation    error                       // Assistant-reported abort cause retained until recovery.
	calls           map[string]toolState        // Tool identity and whether a turn has emitted its final result.
	results         map[string]framing.Envelope // Delegated MCP execution results retained until the final message.
	backgroundTasks map[string]backgroundTask   // Running commands keyed by native task ID.
}

// Reset clears all observation state for a newly accepted native run.
func (o *Observation) Reset() {
	*o = Observation{}
}

// AdvanceTurn clears delegated turn-local state but retains commands that can complete after steering.
func (o *Observation) AdvanceTurn() {
	o.text, o.failure, o.cancellation, o.results = "", nil, nil, nil
	for id, state := range o.calls {
		if !state.background || state.settled {
			delete(o.calls, id)
		}
	}
	for id, task := range o.backgroundTasks {
		task.priorTurns++
		o.backgroundTasks[id] = task
	}
}

// Observe normalizes a wire record and reports how many steering boundaries precede its originating turn.
func (o *Observation) Observe(record framing.Envelope, managed bool) (progress []execution.Progress, priorTurns int64) {
	switch record.Type {
	case framing.EventToolStart:
		// Delegated direct calls are already published from the assistant message.
		if !managed && record.ParentToolCallID == "" {
			return nil, 0
		}
		progress = o.startTool(record.ToolCallID, record.ToolName, record.Args)
		if record.ParentToolCallID != "" && len(progress) > 0 {
			state, parent := o.calls[record.ToolCallID], o.calls[record.ParentToolCallID]
			state.parentID = cmp.Or(parent.parentID, record.ParentToolCallID)
			state.parentName = cmp.Or(parent.parentName, parent.tool)
			o.rememberTool(record.ToolCallID, state)
			progress[0].Text = string(record.Args)
			return state.nested(progress), 0
		}
		return progress, 0
	case framing.EventToolEnd:
		progress = o.observeToolEnd(record, managed || record.ParentToolCallID != "")
		return o.calls[record.ToolCallID].nested(progress), 0
	case framing.EventEntryAppended:
		progress, priorTurns = o.finishBackground(record.Entry)
		if len(progress) > 0 {
			progress = o.calls[progress[0].ToolID].nested(progress)
		}
		return progress, priorTurns
	case framing.EventMessageEnd:
		var m message
		if json.Unmarshal(record.Message, &m) == nil {
			return o.observeMessage(m, string(record.Message), managed), 0
		}
	}
	return nil, 0
}

// observeToolEnd distinguishes native launch receipts from foreground tool results in either stream mode.
func (o *Observation) observeToolEnd(record framing.Envelope, managed bool) []execution.Progress {
	var result toolOutput
	decodeErr := json.Unmarshal(record.Result, &result)
	if decodeErr != nil {
		result = toolOutput{}
	}
	id := record.ToolCallID
	taskID := decodeBackgroundID(result.StructuredContent)
	if id != "" && taskID != "" && !record.IsError && !result.IsError {
		return o.launchBackground(id, record.ToolName, taskID, result)
	}
	if managed || taskID != "" {
		return o.finishTool(id, record.ToolName, string(record.Result), result, record.IsError)
	}
	if decodeErr == nil {
		o.retainExecutionResult(record, result)
	}
	return nil
}

// Settle computes the terminal turn outcome from accumulated observations and the agent_settled flag.
func (o *Observation) Settle(flag *bool) Result {
	aborted := flag != nil && *flag
	failure := o.failure
	if failure == nil {
		failure = o.cancellation
		if failure == nil && aborted {
			failure = errors.New("backend Pi reported an aborted turn")
		}
	}
	return Result{
		Settlement: execution.Settlement{
			Response:     o.text,
			Failure:      failure,
			Stopped:      false,
			NonResumable: false,
		},
		Aborted:    aborted,
		HasFailure: o.failure != nil,
	}
}

// observeMessage normalizes final messages in block order and tracks assistant retries.
func (o *Observation) observeMessage(m message, raw string, managed bool) []execution.Progress {
	switch m.Role {
	case roleToolResult:
		id := m.toolID()
		if state, tracked := o.calls[id]; tracked && (managed || state.background) {
			// Managed invocations and background receipts use the execution stream, not the model-facing result.
			return nil
		}
		return o.finishTool(id, m.ToolName, raw, m.toolOutput, false)
	case framing.RoleAssistant:
		return o.observeAssistant(m, managed)
	default:
		return nil
	}
}

// observeAssistant clears failed-attempt text when a later successful message establishes recovery.
func (o *Observation) observeAssistant(m message, managed bool) []execution.Progress {
	var blocks []block
	if len(m.Content) != 0 && json.Unmarshal(m.Content, &blocks) != nil {
		return nil
	}
	progress := make([]execution.Progress, 0, len(blocks))
	var text []string
	valid, tools := true, false
	for _, b := range blocks {
		switch b.Type {
		case blockText:
			progress = append(
				progress,
				execution.Progress{
					NestedTools: nil,
					Background:  false,
					ToolServer:  "",
					ToolOutput:  "",
					Kind:        execution.Text,
					Text:        b.Text,
					Tool:        "",
					ToolID:      "",
					Subject:     "",
					Args:        nil,
					Failed:      false,
				},
			)
			text = append(text, b.Text)
		case blockThinking:
			progress = append(
				progress,
				execution.Progress{
					NestedTools: nil,
					Background:  false,
					ToolServer:  "",
					ToolOutput:  "",
					Kind:        execution.Thinking,
					Text:        b.Thinking,
					Tool:        "",
					ToolID:      "",
					Subject:     "",
					Args:        nil,
					Failed:      false,
				},
			)
		case blockToolCall:
			tools = true
			progress = append(progress, o.observeToolBlock(b, managed, m.failed())...)
		default:
			valid = false
		}
	}
	switch {
	case m.failed():
		cause := errors.New(cmp.Or(m.ErrorMessage, "Pi did not complete the assistant message"))
		if m.StopReason == framing.ReasonAborted {
			o.cancellation = cause
		} else {
			o.failure, o.cancellation = cause, nil
		}
		progress = append(
			progress,
			execution.Progress{
				NestedTools: nil,
				Background:  false,
				ToolServer:  "",
				ToolOutput:  "",
				Kind:        execution.Diagnostic,
				Text:        cause.Error(),
				Tool:        "",
				ToolID:      "",
				Subject:     "",
				Args:        nil,
				Failed:      true,
			},
		)
	case m.recovers(valid, tools):
		if o.failure != nil || o.cancellation != nil {
			o.text = ""
		}
		o.failure, o.cancellation = nil, nil
	}
	if answer := strings.Join(text, "\n"); answer != "" {
		o.text = answer
	}
	return progress
}

// observeToolBlock handles calls that have no separate execution-start notification.
func (o *Observation) observeToolBlock(b block, managed, failed bool) []execution.Progress {
	// Successful managed calls start at execution, with the actual arguments.
	if managed && !failed {
		return nil
	}
	progress := o.startTool(b.ID, b.Name, b.Arguments)
	if failed {
		const unexecutedTool = "Pi did not execute the tool"
		progress = append(progress, o.finishTool(b.ID, b.Name, unexecutedTool, toolOutput{}, true)...)
	}
	return progress
}

// startTool records and emits the first observation of a tool invocation.
func (o *Observation) startTool(id, name string, rawArgs jsontext.Value) []execution.Progress {
	if _, seen := o.calls[id]; seen {
		return nil
	}
	state := toolStateFromName(name)
	o.rememberTool(id, state)
	args := common.ToolArguments(rawArgs)
	return []execution.Progress{{
		NestedTools: nil,
		Background:  false,
		Kind:        execution.ToolCall, ToolID: id, ToolServer: state.server, Tool: state.tool,
		Args: args, Subject: common.DefaultToolSubject(args), Text: "", ToolOutput: "", Failed: false,
	}}
}

// retainExecutionResult keeps the full MCP result before Pi emits its model-facing message.
func (o *Observation) retainExecutionResult(record framing.Envelope, result toolOutput) {
	id := record.ToolCallID
	if id == "" || o.calls[id].settled {
		return
	}
	if o.calls[id].resolve(record.ToolName, result.decodeDetails()).server == "" {
		return
	}
	if o.results == nil {
		o.results = make(map[string]framing.Envelope)
	}
	o.results[id] = record
}

// finishTool settles a tool once and retains raw evidence alongside any normalized payload.
func (o *Observation) finishTool(id, name, raw string, result toolOutput, failed bool) []execution.Progress {
	state := o.calls[id]
	if state.settled {
		return nil
	}
	details := result.decodeDetails()
	state = state.resolve(name, details)
	output, resultFailed := result.normalize(details, state.server != "")
	if record, ok := o.results[id]; ok {
		delete(o.results, id)
		var full toolOutput
		if json.Unmarshal(record.Result, &full) == nil {
			details = full.decodeDetails()
			state = state.resolve(record.ToolName, details)
			fullOutput, fullFailed := full.normalize(details, state.server != "")
			output = cmp.Or(fullOutput, output)
			resultFailed = resultFailed || record.IsError || fullFailed
			raw = string(record.Result) + "\n" + raw
		}
	}
	state.settled = true
	o.rememberTool(id, state)
	if output == raw {
		output = ""
	}
	return []execution.Progress{{
		NestedTools: nil,
		Background:  false,
		Kind:        execution.ToolResult, ToolID: id, ToolServer: state.server, Tool: state.tool,
		Text: raw, ToolOutput: output, Failed: failed || resultFailed, Subject: "", Args: nil,
	}}
}

// rememberTool retains state only when Pi supplied an invocation identifier.
func (o *Observation) rememberTool(id string, state toolState) {
	if id == "" {
		return
	}
	if o.calls == nil {
		o.calls = make(map[string]toolState)
	}
	o.calls[id] = state
}

// launchBackground records a pending launch and publishes only the change in execution state.
func (o *Observation) launchBackground(id, name, taskID string, result toolOutput) []execution.Progress {
	state := o.calls[id]
	if state.settled || state.background {
		return nil
	}
	state = state.resolve(name, result.decodeDetails())
	state.background = true
	o.rememberTool(id, state)
	if o.backgroundTasks == nil {
		o.backgroundTasks = make(map[string]backgroundTask)
	}
	o.backgroundTasks[taskID] = backgroundTask{
		toolCallID: id,
		priorTurns: 0,
	}
	return []execution.Progress{{
		NestedTools: nil,
		Kind:        execution.ToolCall, ToolID: id, ToolServer: state.server, Tool: state.tool,
		Background: true, Text: "", ToolOutput: "", Failed: false, Subject: "", Args: nil,
	}}
}

// finishBackground emits one terminal observation for a committed command result entry.
func (o *Observation) finishBackground(raw jsontext.Value) (progress []execution.Progress, priorTurns int64) {
	var entry backgroundEntry
	if json.Unmarshal(raw, &entry) != nil || entry.Type != customMessageType ||
		entry.CustomType != backgroundResultType || entry.Details.TaskID == "" {
		return nil, 0
	}
	taskID := entry.Details.TaskID
	task, found := o.backgroundTasks[taskID]
	var state toolState
	if found {
		delete(o.backgroundTasks, taskID)
		state = o.calls[task.toolCallID]
		state.settled = true
		o.rememberTool(task.toolCallID, state)
	} else {
		task.toolCallID = backgroundOrphanPrefix + taskID
		state.tool = cmp.Or(entry.Details.ToolName, backgroundDefaultTool)
	}
	return []execution.Progress{
		{
			NestedTools: nil,
			Kind:        execution.ToolResult,
			ToolID:      task.toolCallID,
			ToolServer:  state.server,
			Tool:        state.tool,
			Background:  false,
			Text:        string(raw),
			ToolOutput:  entry.output(),
			Failed:      entry.Details.Status != backgroundCompleted,
			Subject:     "",
			Args:        nil,
		},
	}, task.priorTurns
}

// message contains the final assistant or tool-result fields used by the adapter.
type message struct {
	Role         string         `json:"role"`         // Message sender role (assistant or toolResult).
	StopReason   string         `json:"stopReason"`   // Assistant stop reason classification.
	ErrorMessage string         `json:"errorMessage"` // Native error message on failed attempts.
	toolOutput                  // Embedded content and details payload.
	ToolCallID   jsontext.Value `json:"toolCallId"` // Raw JSON tool call identifier (string or number).
	ToolName     string         `json:"toolName"`   // Native tool name when repeated on a result message.
}

// toolID retains string and numeric invocation identifiers without converting through float64.
func (m message) toolID() string {
	var id string
	if err := json.Unmarshal(m.ToolCallID, &id); err != nil && m.ToolCallID.Kind() == jsontext.KindNumber {
		return string(m.ToolCallID)
	}
	return id
}

// failed reports that this assistant message ended unsuccessfully.
func (m message) failed() bool { return framing.FailedAssistant(m.StopReason) }

// recovers reports that this message proves the backend continued after a failed attempt.
func (m message) recovers(valid, tools bool) bool {
	return valid && m.ErrorMessage == "" && (m.StopReason == reasonStop || (m.StopReason == reasonToolUse && tools))
}

// block is one Pi message content record.
type block struct {
	Type      string         `json:"type"`      // Content block kind (text, thinking, toolCall).
	Text      string         `json:"text"`      // Plain text payload for text blocks.
	Thinking  string         `json:"thinking"`  // Reasoning text for thinking blocks.
	ID        string         `json:"id"`        // Tool invocation identifier for toolCall blocks.
	Name      string         `json:"name"`      // Tool name for toolCall blocks.
	Arguments jsontext.Value `json:"arguments"` // Raw JSON arguments for toolCall blocks.
}
