package config

import (
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// WorkflowCatalog binds the definitions and permissions from one publication.
type WorkflowCatalog struct {
	Definitions map[string]workflow.Definition
	Agents      map[string]Agent
}

// Enabled distinguishes a configured empty directory from omission.
func (c WorkflowCatalog) Enabled() bool { return c.Definitions != nil }

// Lookup checks current eligibility and the agent's own grant.
func (c WorkflowCatalog) Lookup(name string, delegated bool, id string) (workflow.Definition, bool) {
	agent := c.Agents[name]
	if !agent.Type.Eligible(delegated) || !agent.Workflows.Allows(id) {
		return workflow.Definition{}, false
	}
	d, ok := c.Definitions[id]
	return d, ok
}

// List returns permitted definitions in prompt order.
func (c WorkflowCatalog) List(name string, delegated bool) []workflow.Definition {
	var defs []workflow.Definition
	for _, id := range slices.Sorted(maps.Keys(c.Definitions)) {
		if d, ok := c.Lookup(name, delegated, id); ok {
			defs = append(defs, d)
		}
	}
	return defs
}
