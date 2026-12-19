// Package workflow defines the graph and route rules for a durable workflow.
package workflow

import (
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"
)

// Definition keeps the authored order alongside stage and edge lookup.
type Definition struct {
	// ID is the workflow identifier; Description summarizes its purpose.
	ID, Description string
	// Prompt holds optional shared instructions applied across all stages.
	Prompt mo.Option[string]
	// Initial is the ID of the unique starting stage.
	Initial string
	// Stages maps stage IDs to their definitions and indexed outgoing edges.
	Stages map[string]Stage
	// Order preserves the authored declaration order of stage IDs.
	Order []string
	// Transitions holds all directed edges declared by the workflow.
	Transitions []Transition
}

// Start opens a new task at the initial stage.
func (d Definition) Start() Run {
	return Run{
		ID:              rand.Text(),
		TaskDescription: "",
		Definition:      d,
		Revision:        1,
		Status:          Active,
		Route:           []string{d.Initial},
		Visited:         map[string]bool{d.Initial: true},
		LastGround:      mo.None[string](),
		LastBasis:       mo.None[string](),
		Reason:          mo.None[string](),
		Successor:       mo.None[string](),
		UpdatedAt:       time.Now().UTC(),
	}
}

// Stage describes one goal and the instructions for reaching it.
type Stage struct {
	// ID identifies the stage; Goal states its objective; Prompt provides its detailed instructions.
	ID, Goal, Prompt string
	// Description holds an optional short summary preferred over Goal in history references.
	Description mo.Option[string]
	// Initial marks the entry stage; Final marks a terminal stage that cannot advance.
	Initial, Final bool
	// Outgoing maps destination stage IDs to indices in Definition.Transitions.
	Outgoing map[string]int
}

// Transition identifies an allowed move and any reasons for taking it.
type Transition struct {
	// From is the source stage ID; To is the destination stage ID.
	From, To string
	// Type is advance or rework.
	Type string
	// Grounds lists the valid reasons required when choosing among branches or reworking.
	Grounds []Ground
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
			return ground, ErrMissingGround
		}
	}
	for _, g := range e.Grounds {
		if g.ID == id {
			return ground, nil
		}
	}
	if len(e.Grounds) == 0 {
		return ground, ErrUnexpectedGround
	}
	return ground, ErrUnknownGround
}

// Ground distinguishes reasons for a move to one destination.
type Ground struct {
	// ID is the machine-readable ground identifier; When explains when this ground applies.
	ID, When string
}

// Transition types determine how a move affects the route.
const (
	advance = "advance"
	rework  = "rework"
)

// Compile validates all components and indexes a definition before publication.
func Compile(id, description string, prompt mo.Option[string], stages []Stage, edges []Transition) (Definition, error) {
	d := Definition{
		ID:          id,
		Description: description,
		Prompt:      prompt,
		Initial:     "",
		Stages:      make(map[string]Stage, len(stages)),
		Order:       make([]string, 0, len(stages)),
		Transitions: edges,
	}
	final := false
	for _, stage := range stages {
		if _, exists := d.Stages[stage.ID]; exists {
			return Definition{}, fmt.Errorf("duplicate stage %q", stage.ID)
		}
		if stage.Initial {
			if d.Initial != "" {
				return Definition{}, errors.New("expected exactly one initial stage")
			}
			d.Initial = stage.ID
		}
		final = final || stage.Final
		stage.Outgoing = make(map[string]int)
		d.Stages[stage.ID] = stage
		d.Order = append(d.Order, stage.ID)
	}
	if d.Initial == "" {
		return Definition{}, errors.New("missing initial stage")
	}
	if !final {
		return Definition{}, errors.New("missing final stage")
	}
	for i, edge := range edges {
		if err := d.indexEdge(edge, i); err != nil {
			return Definition{}, fmt.Errorf("transitions[%d] %q -> %q: %w", i, edge.From, edge.To, err)
		}
	}
	if err := d.validateGraph(); err != nil {
		return Definition{}, err
	}
	return d, nil
}

// indexEdge requires each destination to select exactly one valid edge.
func (d Definition) indexEdge(edge Transition, index int) error {
	stage, ok := d.Stages[edge.From]
	if !ok {
		return errors.New("unknown source stage")
	}
	if _, found := d.Stages[edge.To]; !found {
		return errors.New("unknown target stage")
	}
	if _, found := stage.Outgoing[edge.To]; found {
		return errors.New("duplicate destination")
	}
	switch edge.Type {
	case advance:
		if stage.Final {
			return errors.New("final stage cannot advance")
		}
	case rework:
		if len(edge.Grounds) == 0 {
			return errors.New("rework requires grounds")
		}
	default:
		return fmt.Errorf("unknown transition type %q", edge.Type)
	}
	seen := make(map[string]bool, len(edge.Grounds))
	for _, g := range edge.Grounds {
		if seen[g.ID] {
			return fmt.Errorf("duplicate ground %q", g.ID)
		}
		seen[g.ID] = true
	}
	stage.Outgoing[edge.To] = index
	return nil
}

// validateGraph checks every stage, including cycles outside the initial component.
func (d Definition) validateGraph() error {
	visiting, done := make(map[string]bool), make(map[string]bool)

	if err := d.walk(d.Initial, visiting, done); err != nil {
		return err
	}
	for _, id := range d.Order {
		if done[id] {
			continue
		}
		if err := d.walk(id, visiting, done); err != nil {
			return err
		}
		return fmt.Errorf("unreachable stage %q", id)
	}
	for _, e := range d.Transitions {
		if e.Type == rework && !d.precedes(e.To, e.From, make(map[string]bool)) {
			return fmt.Errorf("rework %q -> %q must target a strict advance ancestor", e.From, e.To)
		}
	}
	return nil
}

// walk validates the advance graph while distinguishing active recursion from a completed branch.
func (d Definition) walk(id string, visiting, done map[string]bool) error {
	if visiting[id] {
		return fmt.Errorf("advance cycle through stage %q", id)
	}
	if done[id] {
		return nil
	}
	visiting[id] = true
	count := 0
	unconditional := false
	for to, index := range d.Stages[id].Outgoing {
		edge := d.Transitions[index]
		if edge.Type == rework {
			continue
		}
		count++
		unconditional = unconditional || len(edge.Grounds) == 0
		if err := d.walk(to, visiting, done); err != nil {
			return err
		}
	}
	if count == 0 && !d.Stages[id].Final {
		return fmt.Errorf("stage %q requires an advance", id)
	}
	if count > 1 && unconditional {
		return fmt.Errorf("stage %q requires grounds for every advance branch", id)
	}
	delete(visiting, id)
	done[id] = true
	return nil
}

// precedes checks positive-length advance paths only.
func (d Definition) precedes(from, to string, seen map[string]bool) bool {
	if seen[from] {
		return false
	}
	seen[from] = true
	for next, index := range d.Stages[from].Outgoing {
		if d.Transitions[index].Type == advance && (next == to || d.precedes(next, to, seen)) {
			return true
		}
	}
	return false
}
