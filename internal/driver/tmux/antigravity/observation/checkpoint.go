package observation

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux/antigravity/status"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux/antigravity/transcript"
)

// checkpoint is the durable native evidence belonging to the accepted turn.
type checkpoint struct {
	ID                      string                    `json:"conversation_id"`
	Transcript              string                    `json:"transcript_identity"`
	Offset                  int64                     `json:"offset"`
	Size                    int64                     `json:"size"`
	Summary                 mo.Option[status.Summary] `json:"summary"`
	Progressed              bool                      `json:"progressed"`
	Killed                  bool                      `json:"killed"`
	Interrupted             bool                      `json:"interrupted"`
	TerminalBeforeInterrupt bool                      `json:"terminal_before_interrupt,omitempty"`
	Answer                  string                    `json:"answer,omitempty"`
	Error                   string                    `json:"error,omitempty"`
	Calls                   []string                  `json:"pending_calls,omitempty"`
}

// observeSummary records only progress after the pre-input sample and rejects regressing evidence.
func (c *checkpoint) observeSummary(row status.Summary, found bool) error {
	prior, known := c.Summary.Get()
	if !found {
		if known {
			return fmt.Errorf("native Antigravity conversation %q summary disappeared", c.ID)
		}
		return nil
	}
	if known && row.StepCount < prior.StepCount {
		return fmt.Errorf(
			"native Antigravity conversation %q step count shrank from %d to %d",
			c.ID,
			prior.StepCount,
			row.StepCount,
		)
	}
	c.Progressed = c.Progressed || !known || row.StepCount > prior.StepCount || row.Busy() && !prior.Busy()
	c.Killed = c.Killed || row.Killed > 0 && prior.Killed == 0
	c.Summary = mo.Some(row)
	return nil
}

// settle separates native failure and interruption from a confirmed answer.
func (c *checkpoint) settle(idle bool) mo.Option[tmux.Result] {
	if c.Killed {
		detail := c.Error
		if detail == "" {
			detail = "Antigravity marked the conversation as killed"
		}
		return mo.Some(tmux.Result{
			Failure:  errors.New(detail),
			Response: "",
			Stopped:  false,
		})
	}
	if !idle {
		return mo.None[tmux.Result]()
	}
	if c.Interrupted && !c.TerminalBeforeInterrupt {
		return mo.TupleToOption(tmux.Result{
			Failure:  nil,
			Response: "",
			Stopped:  true,
		}, c.Progressed)
	}
	// The attributed terminal record and a fresh full-idle sample are sufficient for natural settlement.
	if c.Error != "" {
		return mo.Some(tmux.Result{
			Failure:  errors.New(c.Error),
			Response: "",
			Stopped:  false,
		})
	}
	return mo.TupleToOption(tmux.Result{
		Failure:  nil,
		Response: c.Answer,
		Stopped:  false,
	}, c.Answer != "")
}

// applyRecord normalizes only records after the acknowledged input and keeps the latest candidate answer.
func (c *checkpoint) applyRecord(r transcript.RecordBody, at int64, progress *[]state.Progress) (bool, error) {
	const model, system, done, failed = "MODEL", "SYSTEM", "DONE", "ERROR"
	const planner, generic, systemError = "PLANNER_RESPONSE", "GENERIC", "ERROR_MESSAGE"
	switch {
	case r.Type == planner && r.Source == model:
		return c.applyPlanner(r, at, progress)
	case r.Type == generic && r.Source == model && len(c.Calls) != 0 && (r.Status == done || r.Status == failed):
		id := c.Calls[0]
		c.Calls = c.Calls[1:]
		*progress = append(*progress, state.Progress{
			Kind:    state.ToolResult,
			Text:    transcript.DiagnosticText(r.Error),
			Tool:    "",
			ToolID:  id,
			Subject: "",
			Args:    nil,
			Failed:  r.Status == failed,
		})
	case r.Type == systemError && r.Source == system:
		c.TerminalBeforeInterrupt = false
		c.Error = transcript.DiagnosticText(r.Error)
		if c.Error == "" {
			c.Error = transcript.DiagnosticText(r.Content)
		}
		if c.Error == "" {
			const missingMessage = "Antigravity reported an error without a message"
			c.Error = missingMessage
		}
		*progress = append(
			*progress,
			state.Progress{
				Kind:    state.Diagnostic,
				Text:    c.Error,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			},
		)
		return true, nil
	}
	return false, nil
}

// applyPlanner decodes text strictly and treats a tool request as progress rather than an answer.
func (c *checkpoint) applyPlanner(r transcript.RecordBody, at int64, progress *[]state.Progress) (bool, error) {
	var text string
	if len(r.Content) != 0 {
		if err := json.Unmarshal(r.Content, &text); err != nil {
			return false, fmt.Errorf("decode Antigravity planner content at byte %d: %w", at, err)
		}
	}
	c.TerminalBeforeInterrupt = false
	c.Answer, c.Error = "", ""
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
		c.Calls = append(c.Calls, id)
		args := common.ToolArguments(call.Args)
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
