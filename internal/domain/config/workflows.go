package config

import (
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// WorkflowCatalog binds the definitions and permissions from one publication.
type WorkflowCatalog struct {
	// Definitions maps workflow IDs to compiled definitions; nil disables workflows.
	Definitions map[string]workflow.Definition
	// Agents maps role names to their validated configurations and grants.
	Agents map[string]Agent
	// Orchestrator holds grants for the external orchestrator caller.
	Orchestrator Permissions
}

// PermissionsFor selects only the current grants of a verified caller.
func (c WorkflowCatalog) PermissionsFor(name string) (Permissions, bool) {
	if name == Orchestrator {
		return c.Orchestrator, true
	}
	role, ok := c.Agents[name]
	return role.Permissions, ok
}

// Enabled distinguishes a configured empty directory from omission.
func (c WorkflowCatalog) Enabled() bool { return c.Definitions != nil }

// Lookup checks current eligibility and the agent's own grant.
func (c WorkflowCatalog) Lookup(name, id string) (workflow.Definition, bool) {
	grants, ok := c.PermissionsFor(name)
	if !ok || !grants.Workflows.Allows(id) {
		return workflow.Definition{}, false
	}
	d, ok := c.Definitions[id]
	return d, ok
}

// List returns permitted definitions in prompt order.
func (c WorkflowCatalog) List(name string) []workflow.Definition {
	var defs []workflow.Definition
	for _, id := range slices.Sorted(maps.Keys(c.Definitions)) {
		if d, ok := c.Lookup(name, id); ok {
			defs = append(defs, d)
		}
	}
	return defs
}
