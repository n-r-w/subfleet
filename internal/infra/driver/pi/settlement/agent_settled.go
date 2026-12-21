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
	roleAssistant  = "assistant"  // roleAssistant identifies a model message.
	roleToolResult = "toolResult" // roleToolResult identifies an executed tool's message.
	blockText      = "text"       // blockText is a model text block.
	blockThinking  = "thinking"   // blockThinking is a reasoning block.
	blockToolCall  = "toolCall"   // blockToolCall identifies a model tool invocation.
	reasonError    = "error"      // reasonError marks a failed assistant attempt.
	reasonStop     = "stop"       // reasonStop marks successful assistant completion.
	reasonToolUse  = "toolUse"    // reasonToolUse continues the turn with tools.
	reasonAborted  = "aborted"    // reasonAborted marks an assistant attempt terminated by Pi.
)

// Result holds the terminal settlement and failure classification for one Pi turn.
type Result struct {
	Settlement execution.Settlement // Normalized final outcome reported to execution.
	Aborted    bool                 // Whether agent_settled reported an aborted turn.
	HasFailure bool                 // Whether an assistant error occurred independent of abort.
}

// Observation keeps response candidates until Pi emits its settlement marker.
type Observation struct {
	text         string // Latest non-empty assistant answer text.
	failure      error  // Non-abort assistant failure retained until recovery.
	cancellation error  // Assistant-reported abort cause retained until recovery.
}

// message contains the final assistant or tool-result fields used by the adapter.
type message struct {
	Role         string         `json:"role"`         // Message sender role (assistant or toolResult).
	StopReason   string         `json:"stopReason"`   // Assistant stop reason classification.
	ErrorMessage string         `json:"errorMessage"` // Native error message on failed attempts.
	toolOutput                  // Embedded content and details payload.
	ToolCallID   jsontext.Value `json:"toolCallId"` // Raw JSON tool call identifier (string or number).
	IsError      bool           `json:"isError"`    // Whether a toolResult represents a tool failure.
}

// toolOutput retains Pi's content and optional details independently of the message envelope.
type toolOutput struct {
	Content jsontext.Value `json:"content,omitzero"` // Raw content block array JSON.
	Details jsontext.Value `json:"details,omitzero"` // Optional structured tool metadata JSON.
}

// text joins plain text blocks and leaves structured or annotated output as JSON.
func (r toolOutput) text() string {
	if len(r.Details) != 0 && r.Details.Kind() != jsontext.KindNull {
		return r.structuredText()
	}
	if len(r.Content) == 0 || r.Content.Kind() == jsontext.KindNull {
		return ""
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(r.Content, &blocks, json.RejectUnknownMembers(true)); err != nil {
		return r.structuredText()
	}
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if b.Type != blockText {
			return r.structuredText()
		}
		parts = append(parts, b.Text)
	}
	return strings.Join(parts, "\n")
}

// structuredText keeps the native block boundaries and details together for the operator.
func (r toolOutput) structuredText() string {
	encoded, err := json.Marshal(r)
	if err != nil {
		return string(r.Content) + "\n" + string(r.Details)
	}
	return string(encoded)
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

// Reset clears the turn observation state for a newly accepted or steered turn.
func (o *Observation) Reset() {
	*o = Observation{}
}

// Observe normalizes tool execution snapshots and final messages in block order.
func (o *Observation) Observe(record framing.Envelope) []execution.Progress {
	if record.Type == framing.EventToolEnd || record.Type == framing.EventToolUpdate {
		data := record.Result
		if record.Type == framing.EventToolUpdate {
			data = record.PartialResult
		}
		var result toolOutput
		if json.Unmarshal(data, &result) != nil {
			return nil
		}
		return []execution.Progress{{
			Kind: execution.ToolResult, ToolID: record.ToolCallID, Tool: record.ToolName,
			Text: result.text(), Failed: record.IsError, Subject: "", Args: nil, ToolServer: "", ToolOutput: "",
		}}
	}
	var m message
	if err := json.Unmarshal(record.Message, &m); err != nil {
		return nil
	}
	return o.observeMessage(m)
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
func (o *Observation) observeMessage(m message) []execution.Progress {
	switch m.Role {
	case roleToolResult:
		var id string
		if err := json.Unmarshal(m.ToolCallID, &id); err != nil && m.ToolCallID.Kind() == '0' {
			id = string(m.ToolCallID)
		}
		return []execution.Progress{
			{
				Kind:       execution.ToolResult,
				Text:       m.text(),
				Tool:       "",
				ToolID:     id,
				Subject:    "",
				Args:       nil,
				Failed:     m.IsError,
				ToolServer: "",
				ToolOutput: "",
			},
		}
	case roleAssistant:
		return o.observeAssistant(m)
	default:
		return nil
	}
}

// observeAssistant clears failed-attempt text when a later successful message establishes recovery.
func (o *Observation) observeAssistant(m message) []execution.Progress {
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
					ToolServer: "",
					ToolOutput: "",
					Kind:       execution.Text,
					Text:       b.Text,
					Tool:       "",
					ToolID:     "",
					Subject:    "",
					Args:       nil,
					Failed:     false,
				},
			)
			text = append(text, b.Text)
		case blockThinking:
			progress = append(
				progress,
				execution.Progress{
					ToolServer: "",
					ToolOutput: "",
					Kind:       execution.Thinking,
					Text:       b.Thinking,
					Tool:       "",
					ToolID:     "",
					Subject:    "",
					Args:       nil,
					Failed:     false,
				},
			)
		case blockToolCall:
			tools = true
			args := common.ToolArguments(b.Arguments)
			subject := common.DefaultToolSubject(args)
			progress = append(progress, execution.Progress{
				ToolServer: "",
				ToolOutput: "",
				Kind:       execution.ToolCall,
				Text:       "",
				Tool:       b.Name,
				ToolID:     b.ID,
				Subject:    subject,
				Args:       args,
				Failed:     false,
			})
			if m.failed() {
				progress = append(
					progress,
					execution.Progress{
						ToolServer: "",
						ToolOutput: "",
						Kind:       execution.ToolResult,
						Text:       "Pi did not execute the tool",
						Tool:       "",
						ToolID:     b.ID,
						Subject:    "",
						Args:       nil,
						Failed:     true,
					},
				)
			}
		default:
			valid = false
		}
	}
	switch {
	case m.failed():
		cause := errors.New(cmp.Or(m.ErrorMessage, "Pi did not complete the assistant message"))
		if m.StopReason == reasonAborted {
			o.cancellation = cause
		} else {
			o.failure, o.cancellation = cause, nil
		}
		progress = append(
			progress,
			execution.Progress{
				ToolServer: "",
				ToolOutput: "",
				Kind:       execution.Diagnostic,
				Text:       cause.Error(),
				Tool:       "",
				ToolID:     "",
				Subject:    "",
				Args:       nil,
				Failed:     true,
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

// failed reports that this assistant message ended unsuccessfully.
func (m message) failed() bool { return m.StopReason == reasonError || m.StopReason == reasonAborted }

// recovers reports that this message proves the backend continued after a failed attempt.
func (m message) recovers(valid, tools bool) bool {
	return valid && m.ErrorMessage == "" && (m.StopReason == reasonStop || (m.StopReason == reasonToolUse && tools))
}
