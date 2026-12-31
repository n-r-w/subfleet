package observation

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/antigravity/mcptool"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/status"
)

// Transcript record discriminators and fallback error messages.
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
	ID         string                    `json:"conversation_id"`      // ID identifies the native conversation.
	Transcript string                    `json:"transcript_identity"`  // Transcript identifies dev:ino of the journal.
	Offset     int64                     `json:"offset"`               // Offset is the last scanned byte offset.
	Size       int64                     `json:"size"`                 // Size is the last verified journal size.
	LogOffset  int64                     `json:"log_offset,omitempty"` // LogOffset bounds turn-scoped log reads.
	Summary    mo.Option[status.Summary] `json:"summary"`              // Summary holds the latest SQLite summary row.
	// LastStep tracks the highest attributed native step index.
	LastStep *int64 `json:"last_step_index,omitempty"`
	// ErrorStep tracks the step index of the latest JSONL error record.
	ErrorStep  *int64 `json:"error_step_index,omitempty"`
	Progressed bool   `json:"progressed"` // Progressed marks observed step or busy advancement.
	Killed     bool   `json:"killed"`     // Killed records a native killed transition.
	// Interrupted marks that an interrupt key may have been delivered.
	Interrupted bool `json:"interrupted"`
	// TerminalBeforeInterrupt preserves a terminal record observed prior to interruption.
	TerminalBeforeInterrupt bool             `json:"terminal_before_interrupt,omitempty"`
	Answer                  string           `json:"answer,omitempty"`           // Answer holds candidate final text.
	Error                   string           `json:"error,omitempty"`            // Error holds terminal error text.
	PendingCalls            []pendingCall    `json:"pending_calls,omitempty"`    // PendingCalls awaits GENERIC records.
	BackgroundTasks         []backgroundTask `json:"background_tasks,omitempty"` // BackgroundTasks tracks open tasks.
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
func (c *checkpoint) applyRecord(r recordBody, at int64, progress *[]execution.Progress) (bool, error) {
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
func (c *checkpoint) applyPlanner(r recordBody, at int64, progress *[]execution.Progress) (bool, error) {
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
			execution.Progress{
				NestedTools: nil,
				Background:  false,
				ToolServer:  "",
				ToolOutput:  "",
				Kind:        execution.Thinking,
				Text:        r.Thinking,
				Tool:        "",
				ToolID:      "",
				Subject:     "",
				Args:        nil,
				Failed:      false,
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
		server, tool, subject, args, mcp := plannerTool(call.Name, args)
		c.PendingCalls = append(c.PendingCalls, pendingCall{
			ToolID:     id,
			ToolServer: server,
			Tool:       tool,
			StepIndex:  expectedStep,
			KillTaskID: killTaskID,
			MCP:        mcp,
		})
		*progress = append(*progress, execution.Progress{
			NestedTools: nil,
			Background:  false,
			ToolServer:  server,
			ToolOutput:  "",
			Kind:        execution.ToolCall,
			Text:        "",
			Tool:        tool,
			ToolID:      id,
			Subject:     subject,
			Args:        args,
			Failed:      false,
		})
	}
	if text != "" {
		*progress = append(
			*progress,
			execution.Progress{
				NestedTools: nil,
				Background:  false,
				ToolServer:  "",
				ToolOutput:  "",
				Kind:        execution.Text,
				Text:        text,
				Tool:        "",
				ToolID:      "",
				Subject:     "",
				Args:        nil,
				Failed:      false,
			},
		)
		if len(r.Calls) == 0 && strings.TrimSpace(text) != "" {
			c.Answer = text
		}
	}
	return c.Answer != "", nil
}

// plannerTool normalizes MCP invocation data without changing native tool argument summaries.
func plannerTool(name string, args map[string]any) (server, tool, subject string, flat map[string]any, mcp bool) {
	if lazyServer, lazyTool, lazyArgs, ok := mcptool.UnwrapLazy(name, args); ok {
		return lazyServer, lazyTool, mcptool.Subject(lazyArgs), lazyArgs, true
	}
	if title, ok := strings.CutPrefix(name, mcptool.LazyTitlePrefix); ok {
		return "", strings.TrimSpace(title), mcptool.Subject(args), args, true
	}
	if eagerServer, eagerTool, ok := mcptool.EagerIdentity(name); ok {
		return eagerServer, eagerTool, mcptool.Subject(args), args, true
	}
	subject = common.ToolSubject(args,
		"CommandLine", "command", "Path", "file_path", "path", "symbol_query", "query", "url", "ToolName",
	)
	return "", name, subject, args, false
}

// applySystemError emits retry notices immediately and records terminal errors for settlement finalization.
func (c *checkpoint) applySystemError(r recordBody, progress *[]execution.Progress) bool {
	detail := diagnosticText(r.Error)
	if detail == "" {
		detail = diagnosticText(r.Content)
	}
	if detail == "" {
		detail = missingErrorMessage
	}
	if strings.HasPrefix(detail, retryAPIErrorPrefix) {
		*progress = append(
			*progress,
			execution.Progress{
				NestedTools: nil,
				Background:  false,
				ToolServer:  "",
				ToolOutput:  "",
				Kind:        execution.Diagnostic,
				Text:        detail,
				Tool:        "",
				ToolID:      "",
				Subject:     "",
				Args:        nil,
				Failed:      false,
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
