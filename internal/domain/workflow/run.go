package workflow

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/samber/mo"
)

// Run statuses distinguish an explicit exit from a superseded task.
const (
	Active   = "active"
	Failed   = "failed"
	exited   = "exited"
	replaced = "replaced"
)

// Run refusals distinguish invalid input from an unavailable transition.
var (
	ErrBlankBasis       = errors.New("blank transition basis")
	ErrUnavailableMove  = errors.New("transition unavailable on current route")
	ErrMissingGround    = errors.New("missing ground for multiple choices")
	ErrUnexpectedGround = errors.New("ground supplied for transition without grounds")
	ErrUnknownGround    = errors.New("unknown transition ground")
	ErrBlankReason      = errors.New("blank exit reason")
)

// Run binds progress to an immutable expanded definition.
type Run struct {
	// ID is the unique identifier for this workflow run.
	ID string
	// TaskDescription describes the task assigned to this run.
	TaskDescription string
	// Definition is the compiled immutable workflow graph executed by this run.
	Definition Definition
	// Revision increments on every state change for optimistic concurrency.
	Revision int64
	// Status is the current lifecycle status (active, failed, exited, or replaced).
	Status string
	// Route records the active stage path from the initial stage to the current stage.
	Route []string
	// Visited tracks every stage ID entered at least once during this run.
	Visited map[string]bool
	// LastGround and LastBasis record the ground and rationale of the most recent transition.
	LastGround, LastBasis mo.Option[string]
	// Reason holds the exit rationale; Successor holds the replacement run ID when replaced.
	Reason, Successor mo.Option[string]
	// UpdatedAt is the UTC timestamp of the latest state change.
	UpdatedAt time.Time
}

// StageProjection is the transport-agnostic view of a run's current stage and eligible moves.
type StageProjection struct {
	// ID is the current stage identifier.
	ID string
	// Goal is the current stage objective when the run is active.
	Goal string
	// Prompt holds the stage instructions when full projection is requested on an active run.
	Prompt string
	// SharedPrompt holds the workflow-level shared instructions when full projection is requested.
	SharedPrompt string
	// Final reports whether the current stage is marked final in the definition.
	Final bool
	// FinalActive reports whether the run is both active and currently on a final stage.
	FinalActive bool
	// Active reports whether the run is still active.
	Active bool
	// Transitions lists the moves currently permitted from the current stage.
	Transitions []Transition
}

// Stage returns the stage at the tip of the retained route.
func (r Run) Stage() Stage { return r.Definition.Stages[r.Route[len(r.Route)-1]] }

// ActiveStageProjection projects the current stage, gating instructions and transitions on active status.
func (r Run) ActiveStageProjection(full bool) StageProjection {
	stage := r.Stage()
	active := r.Status == Active
	proj := StageProjection{
		ID:           stage.ID,
		Goal:         "",
		Prompt:       "",
		SharedPrompt: "",
		Final:        stage.Final,
		FinalActive:  active && stage.Final,
		Active:       active,
		Transitions:  r.Eligible(),
	}
	if !active {
		return proj
	}
	proj.Goal = stage.Goal
	if full {
		proj.Prompt = stage.Prompt
		proj.SharedPrompt = r.Definition.Prompt.OrEmpty()
	}
	return proj
}

// Eligible reports the authored moves still reachable on this route.
func (r Run) Eligible() []Transition {
	if r.Status != Active {
		return nil
	}
	stage := r.Stage()
	result := make([]Transition, 0, len(stage.Outgoing))
	for _, edge := range r.Definition.Transitions {
		if edge.From == stage.ID && r.permits(edge) {
			result = append(result, edge)
		}
	}
	return result
}

// permits rules out a declared ancestor that is no longer on the route.
func (r Run) permits(edge Transition) bool {
	return edge.Type == advance || slices.Contains(r.Route, edge.To)
}

// Move validates one move and reports whether the target is new to this run.
func (r *Run) Move(to, basis string, ground mo.Option[string]) (bool, error) {
	if strings.TrimSpace(basis) == "" {
		return false, ErrBlankBasis
	}
	index, ok := r.Stage().Outgoing[to]
	if r.Status != Active || !ok || !r.permits(r.Definition.Transitions[index]) {
		return false, ErrUnavailableMove
	}
	edge := r.Definition.Transitions[index]
	choice, err := edge.choose(ground)
	if err != nil {
		return false, err
	}
	if edge.Type == advance {
		r.Route = append(r.Route, to)
	} else {
		r.Route = r.Route[:slices.Index(r.Route, to)+1]
	}
	first := !r.Visited[to]
	r.Visited[to] = true
	r.LastGround, r.LastBasis = choice, mo.Some(basis)
	r.changed()
	return first, nil
}

// Exit ends a run without losing its last stage.
func (r *Run) Exit(reason string) error {
	if strings.TrimSpace(reason) == "" {
		return ErrBlankReason
	}
	r.Status, r.Reason = exited, mo.Some(reason)
	r.changed()
	return nil
}

// CheckReplacement compares workflow identities even across catalog revisions.
func (r Run) CheckReplacement(id string) error {
	if id == r.Definition.ID {
		return ErrSameWorkflow
	}
	return nil
}

// Replace continues the task under a distinct definition, retaining its description unless overridden.
func (r *Run) Replace(next Definition, description mo.Option[string]) (Run, error) {
	if err := r.CheckReplacement(next.ID); err != nil {
		return Run{}, err
	}
	successor := next.Start()
	successor.TaskDescription = cmp.Or(strings.TrimSpace(description.OrEmpty()), r.TaskDescription)
	r.Status, r.Successor = replaced, mo.Some(successor.ID)
	r.changed()
	successor.UpdatedAt = r.UpdatedAt
	return successor, nil
}

// changed advances the optimistic concurrency guard even on a revisit.
func (r *Run) changed() {
	r.Revision++
	r.UpdatedAt = time.Now().UTC()
}
