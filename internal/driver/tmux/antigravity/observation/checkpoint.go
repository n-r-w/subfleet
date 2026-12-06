package observation

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/driver/common"
	"github.com/n-r-w/subfleet/internal/driver/tmux"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/status"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/transcript"
)

const (
	recordSourceModel  = "MODEL"            // recordSourceModel marks model-emitted transcript records.
	recordSourceSystem = "SYSTEM"           // recordSourceSystem marks runtime-emitted transcript records.
	recordTypePlanner  = "PLANNER_RESPONSE" // recordTypePlanner carries model text, thinking, and tool calls.
	recordTypeGeneric  = "GENERIC"          // recordTypeGeneric carries per-tool execution status.
	recordTypeSysMsg   = "SYSTEM_MESSAGE"   // recordTypeSysMsg carries asynchronous background task notifications.
	recordTypeSysError = "ERROR_MESSAGE"    // recordTypeSysError carries system-level turn errors.

	retryAPIErrorPrefix = "API error (attempt "
	missingErrorMessage = "Antigravity reported an error without a message"
	killedDefaultDetail = "Antigravity marked the conversation as killed"
)

// checkpoint is the durable native evidence belonging to the accepted turn.
type checkpoint struct {
	ID                      string                    `json:"conversation_id"`
	Transcript              string                    `json:"transcript_identity"`
	Offset                  int64                     `json:"offset"`
	Size                    int64                     `json:"size"`
	LogOffset               int64                     `json:"log_offset,omitempty"`
	Summary                 mo.Option[status.Summary] `json:"summary"`
	LastStep                *int64                    `json:"last_step_index,omitempty"`
	ErrorStep               *int64                    `json:"error_step_index,omitempty"`
	Progressed              bool                      `json:"progressed"`
	Killed                  bool                      `json:"killed"`
	Interrupted             bool                      `json:"interrupted"`
	TerminalBeforeInterrupt bool                      `json:"terminal_before_interrupt,omitempty"`
	Answer                  string                    `json:"answer,omitempty"`
	Error                   string                    `json:"error,omitempty"`
	PendingCalls            []pendingCall             `json:"pending_calls,omitempty"`
	BackgroundTasks         []backgroundTask          `json:"background_tasks,omitempty"`
}

// recordStep advances the highest attributed native step index observed for this turn.
func (c *checkpoint) recordStep(step *int64) {
	if step == nil {
		return
	}
	if c.LastStep == nil || *step > *c.LastStep {
		value := *step
		c.LastStep = &value
	}
}

// applyTerminalError records a terminal native conversation database error, overriding any partial answer.
func (c *checkpoint) applyTerminalError(detail status.TerminalError) {
	c.TerminalBeforeInterrupt = false
	c.Answer = ""
	c.Error = detail.Message
	step := detail.StepIndex
	c.ErrorStep = &step
	c.recordStep(&step)
}

// observeSummary records progress from the shared native summary table and rejects a missing previously known row.
func (c *checkpoint) observeSummary(row status.Summary, found bool) error {
	prior, known := c.Summary.Get()
	if !found {
		if known {
			return fmt.Errorf("native Antigravity conversation %q summary disappeared", c.ID)
		}
		return nil
	}
	c.Progressed = c.Progressed || !known || row.StepCount > prior.StepCount || row.Busy() && !prior.Busy()
	c.Killed = c.Killed || row.Killed > 0 && prior.Killed == 0
	if known && row.StepCount < prior.StepCount {
		row.StepCount = prior.StepCount
	}
	c.Summary = mo.Some(row)
	return nil
}

// settle separates native failure and interruption from a confirmed answer without mutating checkpoint state.
func (c *checkpoint) settle(idle bool) mo.Option[tmux.Result] {
	if c.Killed {
		detail := c.Error
		if detail == "" {
			detail = killedDefaultDetail
		}
		return mo.Some(tmux.Result{
			Failure:      errors.New(detail),
			Response:     "",
			Stopped:      false,
			NonResumable: false,
			Progress:     c.closingBackgroundProgress(),
		})
	}
	if !idle {
		return mo.None[tmux.Result]()
	}
	if c.Interrupted && !c.TerminalBeforeInterrupt {
		hasProgress := c.Progressed || len(c.BackgroundTasks) > 0
		return mo.TupleToOption(tmux.Result{
			Failure:      nil,
			Response:     "",
			Stopped:      true,
			NonResumable: false,
			Progress:     c.closingBackgroundProgress(),
		}, hasProgress)
	}
	// The attributed terminal record and a fresh full-idle sample are sufficient for natural settlement.
	if c.Error != "" {
		return mo.Some(tmux.Result{
			Failure:      errors.New(c.Error),
			Response:     "",
			Stopped:      false,
			NonResumable: false,
			Progress:     c.closingBackgroundProgress(),
		})
	}
	return mo.TupleToOption(tmux.Result{
		Failure:      nil,
		Response:     c.Answer,
		Stopped:      false,
		NonResumable: false,
		Progress:     c.closingBackgroundProgress(),
	}, c.Answer != "")
}

// applyRecord normalizes only records after the acknowledged input and keeps the latest candidate answer.
func (c *checkpoint) applyRecord(r transcript.RecordBody, at int64, progress *[]state.Progress) (bool, error) {
	c.recordStep(r.StepIndex)
	switch {
	case r.Type == recordTypePlanner && r.Source == recordSourceModel:
		return c.applyPlanner(r, at, progress)
	case r.Type == recordTypeGeneric && r.Source == recordSourceModel:
		c.applyGeneric(r, progress)
	case r.Type == recordTypeSysMsg && r.Source == recordSourceSystem:
		c.applySystemMessage(r, progress)
	case r.Type == recordTypeSysError && r.Source == recordSourceSystem:
		return c.applySystemError(r, progress), nil
	}
	return false, nil
}

// applyPlanner decodes text strictly and records step-indexed pending tool calls.
func (c *checkpoint) applyPlanner(r transcript.RecordBody, at int64, progress *[]state.Progress) (bool, error) {
	var text string
	if len(r.Content) != 0 {
		if err := json.Unmarshal(r.Content, &text); err != nil {
			return false, fmt.Errorf("decode Antigravity planner content at byte %d: %w", at, err)
		}
	}
	c.TerminalBeforeInterrupt = false
	c.Answer, c.Error, c.ErrorStep = "", "", nil
	if r.Thinking != "" {
		*progress = append(
			*progress,
			state.Progress{
				Kind:    state.Thinking,
				Text:    r.Thinking,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			},
		)
	}
	for i, call := range r.Calls {
		id := strconv.FormatInt(at, 10) + ":" + strconv.Itoa(i)
		args := common.ToolArguments(call.Args)
		var expectedStep *int64
		if r.StepIndex != nil {
			step := *r.StepIndex + 1 + int64(i)
			expectedStep = &step
		}
		var killTaskID string
		if call.Name == manageTaskToolName {
			if action, _ := args[manageTaskActionKey].(string); action == manageTaskKillAction {
				killTaskID, _ = args[manageTaskIDKey].(string)
			}
		}
		c.PendingCalls = append(c.PendingCalls, pendingCall{
			ToolID:     id,
			Tool:       call.Name,
			StepIndex:  expectedStep,
			KillTaskID: killTaskID,
		})
		subject := common.ToolSubject(args,
			"CommandLine", "command", "Path", "file_path", "path", "symbol_query", "query", "url", "ToolName",
		)
		*progress = append(*progress, state.Progress{
			Kind:    state.ToolCall,
			Text:    "",
			Tool:    call.Name,
			ToolID:  id,
			Subject: subject,
			Args:    args,
			Failed:  false,
		})
	}
	if text != "" {
		*progress = append(
			*progress,
			state.Progress{
				Kind:    state.Text,
				Text:    text,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			},
		)
		if len(r.Calls) == 0 && strings.TrimSpace(text) != "" {
			c.Answer = text
		}
	}
	return c.Answer != "", nil
}

// applySystemError emits retry notices immediately and records terminal errors for settlement finalization.
func (c *checkpoint) applySystemError(r transcript.RecordBody, progress *[]state.Progress) bool {
	detail := transcript.DiagnosticText(r.Error)
	if detail == "" {
		detail = transcript.DiagnosticText(r.Content)
	}
	if detail == "" {
		detail = missingErrorMessage
	}
	if strings.HasPrefix(detail, retryAPIErrorPrefix) {
		*progress = append(
			*progress,
			state.Progress{
				Kind:    state.Diagnostic,
				Text:    detail,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			},
		)
		return false
	}
	c.TerminalBeforeInterrupt = false
	c.Answer = ""
	c.Error = detail
	if r.StepIndex != nil {
		step := *r.StepIndex
		c.ErrorStep = &step
	} else {
		c.ErrorStep = nil
	}
	return true
}
