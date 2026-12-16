// Package agents renders Antigravity managed agent definition files.
package agents

import (
	"github.com/n-r-w/subfleet/internal/infra/antigravity"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
)

// DefinitionExtension returns Antigravity's managed agent file suffix.
func DefinitionExtension() string { return antigravity.DefinitionExtension }

// RenderDefinition renders an Antigravity Markdown file with YAML frontmatter.
func RenderDefinition(input tmux.DefinitionInput) (string, error) {
	return antigravity.RenderAgentDefinition(antigravity.AgentDefinition{
		Name:          input.Name,
		Description:   input.Description,
		Tools:         antigravity.EffectiveTools(input.Tools, input.ExcludeTools),
		HeaderComment: "",
		Body:          input.Body,
	})
}
