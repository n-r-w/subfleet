package workflow

import (
	"cmp"
	"strings"
	"time"

	"github.com/samber/mo"
)

// EventKind identifies one workflow lifecycle mutation recorded by the server.
type EventKind string

// Workflow lifecycle event kinds recorded on runs and delegated sessions.
const (
	EventInitialWorkflow EventKind = "initial_workflow" // EventInitialWorkflow records automatic initial assignment.
	EventActivate        EventKind = "activate"         // EventActivate records an explicit workflow_activate start.
	EventTransition      EventKind = "transition"       // EventTransition records a workflow_transition stage move.
	EventReplace         EventKind = "replace"          // EventReplace records replacing one run with another workflow.
	EventExit            EventKind = "exit"             // EventExit records an explicit workflow_exit closure.
)

// StageRef snapshots one stage's identifier and human-readable summary.
type StageRef struct {
	// ID is the stage identifier.
	ID string
	// Summary is the trimmed stage description or goal text.
	Summary string
}

// Summary returns the stage description when authored, otherwise its goal.
func (s Stage) Summary() string {
	return cmp.Or(strings.TrimSpace(s.Description.OrEmpty()), strings.TrimSpace(s.Goal))
}

// Ref builds a StageRef snapshot for this stage.
func (s Stage) Ref() StageRef {
	return StageRef{
		ID:      s.ID,
		Summary: s.Summary(),
	}
}

// Event captures the complete structured facts of one workflow lifecycle change.
type Event struct {
	// RunID is the identifier of the affected workflow run.
	RunID string
	// WorkflowID is the identifier of the run's workflow definition.
	WorkflowID string
	// Revision is the run revision produced by this event.
	Revision int64
	// Kind classifies the lifecycle change.
	Kind EventKind
	// From holds the stage snapshot before the change, when applicable.
	From mo.Option[StageRef]
	// To holds the stage snapshot entered by the change, when applicable.
	To mo.Option[StageRef]
	// Ground holds the selected transition ground for EventTransition.
	Ground mo.Option[string]
	// Basis holds the transition rationale text for EventTransition.
	Basis mo.Option[string]
	// Reason holds the exit reason text for EventExit.
	Reason mo.Option[string]
	// SuccessorID holds the replacement run ID for EventReplace.
	SuccessorID mo.Option[string]
	// SuccessorWorkflow holds the replacement workflow ID for EventReplace.
	SuccessorWorkflow mo.Option[string]
	// SuccessorStage holds the replacement run's initial stage snapshot for EventReplace.
	SuccessorStage mo.Option[StageRef]
	// CreatedAt is the UTC timestamp of the lifecycle change.
	CreatedAt time.Time
}

// NewStartEvent constructs an initial_workflow or activate event for a newly started run.
func NewStartEvent(run Run, kind EventKind) Event {
	return Event{
		RunID:             run.ID,
		WorkflowID:        run.Definition.ID,
		Revision:          run.Revision,
		Kind:              kind,
		From:              mo.None[StageRef](),
		To:                mo.Some(run.Stage().Ref()),
		Ground:            mo.None[string](),
		Basis:             mo.None[string](),
		Reason:            mo.None[string](),
		SuccessorID:       mo.None[string](),
		SuccessorWorkflow: mo.None[string](),
		SuccessorStage:    mo.None[StageRef](),
		CreatedAt:         run.UpdatedAt,
	}
}

// NewTransitionEvent constructs a transition event capturing both endpoints and rationale.
func NewTransitionEvent(run Run, from Stage) Event {
	return Event{
		RunID:             run.ID,
		WorkflowID:        run.Definition.ID,
		Revision:          run.Revision,
		Kind:              EventTransition,
		From:              mo.Some(from.Ref()),
		To:                mo.Some(run.Stage().Ref()),
		Ground:            run.LastGround,
		Basis:             run.LastBasis,
		Reason:            mo.None[string](),
		SuccessorID:       mo.None[string](),
		SuccessorWorkflow: mo.None[string](),
		SuccessorStage:    mo.None[StageRef](),
		CreatedAt:         run.UpdatedAt,
	}
}

// NewReplaceEvent constructs a replace event linking the replaced run to its successor.
func NewReplaceEvent(replaced, successor Run) Event {
	return Event{
		RunID:             replaced.ID,
		WorkflowID:        replaced.Definition.ID,
		Revision:          replaced.Revision,
		Kind:              EventReplace,
		From:              mo.Some(replaced.Stage().Ref()),
		To:                mo.None[StageRef](),
		Ground:            mo.None[string](),
		Basis:             mo.None[string](),
		Reason:            mo.None[string](),
		SuccessorID:       mo.Some(successor.ID),
		SuccessorWorkflow: mo.Some(successor.Definition.ID),
		SuccessorStage:    mo.Some(successor.Stage().Ref()),
		CreatedAt:         replaced.UpdatedAt,
	}
}

// NewExitEvent constructs an exit event capturing the final reached stage and exit reason.
func NewExitEvent(run Run) Event {
	return Event{
		RunID:             run.ID,
		WorkflowID:        run.Definition.ID,
		Revision:          run.Revision,
		Kind:              EventExit,
		From:              mo.Some(run.Stage().Ref()),
		To:                mo.None[StageRef](),
		Ground:            mo.None[string](),
		Basis:             mo.None[string](),
		Reason:            run.Reason,
		SuccessorID:       mo.None[string](),
		SuccessorWorkflow: mo.None[string](),
		SuccessorStage:    mo.None[StageRef](),
		CreatedAt:         run.UpdatedAt,
	}
}
