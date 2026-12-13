package workflow

import (
	"crypto/rand"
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

// Refusals describe how to correct a move without disclosing any private inputs.
const (
	basisRequired   = "basis must not be blank"
	unavailableMove = "only transitions listed for the current stage are available"
	requiredChoice  = "supply one ground ID for this transition"
	noGrounds       = "omit ground for a transition with no grounds"
	badGround       = "use a ground ID listed for this transition"
	reasonRequired  = "reason must not be blank"
)

// Run binds progress to an immutable expanded definition.
type Run struct {
	ID                    string
	Definition            Definition
	Revision              int64
	Status                string
	Route                 []string
	Visited               map[string]bool
	LastGround, LastBasis mo.Option[string]
	Reason, Successor     mo.Option[string]
	UpdatedAt             time.Time
}

// Start opens a new task at the initial stage.
func (d Definition) Start() Run {
	return Run{
		ID:         rand.Text(),
		Definition: d,
		Revision:   1,
		Status:     Active,
		Route:      []string{d.Initial},
		Visited:    map[string]bool{d.Initial: true},
		LastGround: mo.None[string](),
		LastBasis:  mo.None[string](),
		Reason:     mo.None[string](),
		Successor:  mo.None[string](),
		UpdatedAt:  time.Now().UTC(),
	}
}

// Stage returns the stage at the tip of the retained route.
func (r Run) Stage() Stage { return r.Definition.Stages[r.Route[len(r.Route)-1]] }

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
		return false, errors.New(basisRequired)
	}
	index, ok := r.Stage().Outgoing[to]
	if r.Status != Active || !ok || !r.permits(r.Definition.Transitions[index]) {
		return false, errors.New(unavailableMove)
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

// choose resolves an omitted sole ground and rejects inapplicable choices.
func (e Transition) choose(ground mo.Option[string]) (mo.Option[string], error) {
	id, provided := ground.Get()
	if !provided {
		switch len(e.Grounds) {
		case 0:
			return ground, nil
		case 1:
			return mo.Some(e.Grounds[0].ID), nil
		default:
			return ground, errors.New(requiredChoice)
		}
	}
	for _, g := range e.Grounds {
		if g.ID == id {
			return ground, nil
		}
	}
	if len(e.Grounds) == 0 {
		return ground, errors.New(noGrounds)
	}
	return ground, errors.New(badGround)
}

// Exit ends a run without losing its last stage.
func (r *Run) Exit(reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New(reasonRequired)
	}
	r.Status, r.Reason = exited, mo.Some(reason)
	r.changed()
	return nil
}

// Replace links this run to a distinct task on the same workspace.
func (r *Run) Replace(next Definition) Run {
	successor := next.Start()
	r.Status, r.Successor = replaced, mo.Some(successor.ID)
	r.changed()
	successor.UpdatedAt = r.UpdatedAt
	return successor
}

// changed advances the optimistic concurrency guard even on a revisit.
func (r *Run) changed() {
	r.Revision++
	r.UpdatedAt = time.Now().UTC()
}
