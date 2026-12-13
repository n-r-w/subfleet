package mcp

import (
	"encoding/json/v2"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// WorkflowError separates agent guidance from a runtime diagnostic.
type WorkflowError struct {
	Advice  string
	Cause   error
	Current mo.Option[workflow.Run]
}

// Error keeps the original operator diagnostic.
func (e WorkflowError) Error() string {
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return e.Advice
}

// Unwrap preserves the cause of an unsuccessful workflow operation.
func (e WorkflowError) Unwrap() error { return e.Cause }

// message provides the actual stage and choices only for an authorized refusal.
func (e WorkflowError) message() string {
	// Mask the diagnostic before adding the workflow author's stage content.
	e.Advice = session.MaskBearers(e.Advice)
	run, ok := e.Current.Get()
	if !ok {
		return e.Advice
	}
	if run.Status != workflow.Active {
		const closed = "Change refused: %s. Run %s is %s at revision %d."
		text := fmt.Sprintf(closed, e.Advice, run.ID, run.Status, run.Revision)
		if next, exists := run.Successor.Get(); exists {
			const successor = "%s Use workflow_inspect with successor run_id=%s."
			return fmt.Sprintf(successor, text, next)
		}
		return text
	}
	const current = "Change refused: %s. Current revision %d, stage: %s"
	// Only validated strings, arrays and booleans are serialized.
	data, _ := json.Marshal(stageResult(run, false))
	return fmt.Sprintf(current, e.Advice, run.Revision, data)
}

// FormatActivation presents the same full activation to a newly assigned subagent as to a manual caller.
func FormatActivation(run workflow.Run) (string, error) {
	data, err := json.Marshal(describeRun(run, true, true))
	if err != nil {
		return "", fmt.Errorf("encode workflow activation: %w", err)
	}
	return string(data), nil
}

// runOutput presents explicit selection and any authorized instructions.
type runOutput struct {
	RunID        string       `json:"run_id"`
	WorkflowID   string       `json:"workflow_id"`
	Revision     int64        `json:"revision"`
	Status       string       `json:"status"`
	Stage        stageOutput  `json:"stage"`
	SharedPrompt string       `json:"shared_prompt,omitempty"`
	Map          *graphOutput `json:"map,omitempty"`
	Guidance     string       `json:"guidance,omitempty"`
	SuccessorID  string       `json:"successor_id,omitempty"`
	Reason       string       `json:"reason,omitempty"`
}

// stageOutput describes the current stage and only the eligible moves.
type stageOutput struct {
	ID          string       `json:"id"`
	Goal        string       `json:"goal,omitempty"`
	Prompt      string       `json:"prompt,omitempty"`
	Final       bool         `json:"final"`
	Transitions []edgeOutput `json:"transitions"`
}

// graphOutput gives the complete authored map at activation.
type graphOutput struct {
	Stages      []stageLabel `json:"stages"`
	Transitions []edgeOutput `json:"transitions"`
}

// stageLabel identifies a stage on the map independently of its instructions.
type stageLabel struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
	Initial     bool   `json:"initial"`
	Final       bool   `json:"final"`
}

// edgeOutput lists the alternatives for one move.
type edgeOutput struct {
	From    string         `json:"from,omitempty"`
	To      string         `json:"to"`
	Type    string         `json:"type"`
	Grounds []groundOutput `json:"grounds"`
}

// groundOutput pairs a local ID with its selection criterion.
type groundOutput struct {
	ID   string `json:"id"`
	When string `json:"when"`
}

// describeRun adds full guidance on demand, on activation and on first entry.
func describeRun(run workflow.Run, full, activation bool) runOutput {
	const (
		inspect = "Use workflow_inspect for full instructions."
		exit    = "Call workflow_exit with a reason when finished."
	)
	out := runOutput{
		RunID:        run.ID,
		Revision:     run.Revision,
		WorkflowID:   run.Definition.ID,
		Status:       run.Status,
		Stage:        stageResult(run, full),
		SuccessorID:  run.Successor.OrEmpty(),
		Reason:       run.Reason.OrEmpty(),
		SharedPrompt: "",
		Guidance:     "",
		Map:          nil,
	}
	if run.Status != workflow.Active {
		return out
	}
	if full {
		out.SharedPrompt = run.Definition.Prompt.OrEmpty()
	} else {
		out.Guidance = inspect
	}
	if run.Stage().Final {
		if out.Guidance != "" {
			out.Guidance += " "
		}
		out.Guidance += exit
	}
	if activation {
		d := run.Definition
		stages := make([]stageLabel, 0, len(d.Order))
		for _, id := range d.Order {
			stage := d.Stages[id]
			stages = append(stages, stageLabel{
				ID:          id,
				Description: stage.Description.OrEmpty(),
				Initial:     stage.Initial,
				Final:       stage.Final,
			})
		}
		out.Map = &graphOutput{
			Stages:      stages,
			Transitions: edgeResults(d.Transitions, true),
		}
	}
	return out
}

// stageResult retains the last stage after closure without instructions.
func stageResult(run workflow.Run, full bool) stageOutput {
	stage := run.Stage()
	result := stageOutput{
		ID:          stage.ID,
		Goal:        "",
		Prompt:      "",
		Final:       stage.Final,
		Transitions: edgeResults(run.Eligible(), false),
	}
	if run.Status == workflow.Active {
		result.Goal = stage.Goal
		if full {
			result.Prompt = stage.Prompt
		}
	}
	return result
}

// edgeResults preserves transition and ground order in guidance and refusals.
func edgeResults(edges []workflow.Transition, includeFrom bool) []edgeOutput {
	result := make([]edgeOutput, 0, len(edges))
	for _, edge := range edges {
		item := edgeOutput{
			From:    "",
			To:      edge.To,
			Type:    edge.Type,
			Grounds: make([]groundOutput, 0, len(edge.Grounds)),
		}
		if includeFrom {
			item.From = edge.From
		}
		for _, g := range edge.Grounds {
			item.Grounds = append(item.Grounds, groundOutput{
				ID:   g.ID,
				When: g.When,
			})
		}
		result = append(result, item)
	}
	return result
}
