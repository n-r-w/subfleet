package mcp

import (
	"encoding/json/v2"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Prompt formatting templates shared by workflow activation and follow-up messages.
const (
	activationInstruction = "This workflow is active. Follow stage.prompt and any shared_prompt: %s | "
	followUpInstruction   = "Before acting, use workflow_inspect with run_id=%s. | "
	finalStageGuidance    = "Call workflow_exit with a reason when finished."
)

// FormatActivation presents the same full activation to a newly assigned subagent as to a manual caller.
func FormatActivation(run workflow.Run) (string, error) {
	data, err := json.Marshal(describeRun(run, true, true))
	if err != nil {
		return "", fmt.Errorf("encode workflow activation: %w", err)
	}
	return fmt.Sprintf(activationInstruction, string(data)), nil
}

// FormatFollowUp presents the reminder to inspect an active workflow before acting on a follow-up turn.
func FormatFollowUp(runID string) string {
	return fmt.Sprintf(followUpInstruction, runID)
}

// runOutput presents explicit selection and any authorized instructions.
type runOutput struct {
	// RunID is the workflow run identifier.
	RunID string `json:"run_id"`
	// WorkflowID is the workflow definition identifier.
	WorkflowID string `json:"workflow_id"`
	// Revision is the run's optimistic concurrency revision.
	Revision int64 `json:"revision"`
	// Status is the run lifecycle state.
	Status string `json:"status"`
	// Stage describes the current (or final closed) stage.
	Stage stageOutput `json:"stage"`
	// SharedPrompt carries workflow-wide instructions when authorized.
	SharedPrompt string `json:"shared_prompt,omitempty"`
	// Map carries the full authored graph at activation.
	Map *graphOutput `json:"map,omitempty"`
	// Guidance gives the next action hint for the caller.
	Guidance string `json:"guidance,omitempty"`
	// SuccessorID identifies the replacement run after replacement.
	SuccessorID string `json:"successor_id,omitempty"`
	// Reason records why the run ended.
	Reason string `json:"reason,omitempty"`
}

// stageOutput describes the current stage and only the eligible moves.
type stageOutput struct {
	// ID is the stage identifier.
	ID string `json:"id"`
	// Goal states the stage objective when included.
	Goal string `json:"goal,omitempty"`
	// Prompt carries the stage instructions when included.
	Prompt string `json:"prompt,omitempty"`
	// Final reports whether the stage is terminal.
	Final bool `json:"final"`
	// Transitions lists the moves available from this stage.
	Transitions []edgeOutput `json:"transitions"`
}

// graphOutput gives the complete authored map at activation.
type graphOutput struct {
	// Stages lists the workflow stages in definition order.
	Stages []stageLabel `json:"stages"`
	// Transitions lists all authored transitions between stages.
	Transitions []edgeOutput `json:"transitions"`
}

// stageLabel identifies a stage on the map independently of its instructions.
type stageLabel struct {
	// ID is the stage identifier.
	ID string `json:"id"`
	// Description summarizes the stage when authored.
	Description string `json:"description,omitempty"`
	// Initial reports whether the stage is the entry point.
	Initial bool `json:"initial"`
	// Final reports whether the stage is terminal.
	Final bool `json:"final"`
}

// edgeOutput lists the alternatives for one move.
type edgeOutput struct {
	// From is the origin stage ID when presenting the full graph.
	From string `json:"from,omitempty"`
	// To is the destination stage ID.
	To string `json:"to"`
	// Type classifies the transition kind.
	Type string `json:"type"`
	// Grounds lists the authored reasons for taking this transition.
	Grounds []groundOutput `json:"grounds"`
}

// groundOutput pairs a local ID with its selection criterion.
type groundOutput struct {
	// ID is the transition ground identifier.
	ID string `json:"id"`
	// When describes the condition for choosing this ground.
	When string `json:"when"`
}

// describeRun adds full guidance on demand, on activation and on first entry.
func describeRun(run workflow.Run, full, activation bool) runOutput {
	const inspect = "Use workflow_inspect for full instructions."
	proj := run.ActiveStageProjection(full)
	out := runOutput{
		RunID:        run.ID,
		Revision:     run.Revision,
		WorkflowID:   run.Definition.ID,
		Status:       run.Status,
		Stage:        stageResult(proj),
		SuccessorID:  run.Successor.OrEmpty(),
		Reason:       run.Reason.OrEmpty(),
		SharedPrompt: proj.SharedPrompt,
		Guidance:     "",
		Map:          nil,
	}
	if !proj.Active {
		return out
	}
	if !full {
		out.Guidance = inspect
	}
	if proj.FinalActive {
		if out.Guidance != "" {
			out.Guidance += " "
		}
		out.Guidance += finalStageGuidance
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
func stageResult(proj workflow.StageProjection) stageOutput {
	return stageOutput{
		ID:          proj.ID,
		Goal:        proj.Goal,
		Prompt:      proj.Prompt,
		Final:       proj.Final,
		Transitions: edgeResults(proj.Transitions, false),
	}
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
