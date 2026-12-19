// Package claude encodes Claude Code Markdown agent definitions with YAML frontmatter.
package claude

import (
	"fmt"
	"slices"
	"strings"

	"github.com/samber/mo"
	"go.yaml.in/yaml/v3"
)

const (
	// DefinitionExtension is the filename suffix of Claude Code agent definition files.
	DefinitionExtension = ".md"

	// BuiltinAgentToolName is Claude Code's built-in subagent tool name disallowed for Subfleet orchestrators.
	BuiltinAgentToolName = "Agent"

	frontMatterDelimiter = "---\n"
)

// AgentDefinition describes a Claude Code Markdown agent file to render.
type AgentDefinition struct {
	Name            string            // Name is the agent identifier written to frontmatter.
	Description     string            // Description summarizes the agent's role.
	Tools           *[]string         // Tools is the optional allowlist; nil omits the key and empty writes [].
	DisallowedTools []string          // DisallowedTools lists tools denied to the agent.
	Model           mo.Option[string] // Model is the optional Claude model name.
	Effort          mo.Option[string] // Effort is the optional reasoning effort level.
	PermissionMode  mo.Option[string] // PermissionMode is the optional permission mode.
	HeaderComment   string            // HeaderComment is placed directly after the closing frontmatter delimiter.
	Body            string            // Body is the optional Markdown instruction body.
}

// frontMatter is Claude Code's native agent definition YAML header.
type frontMatter struct {
	Name            string    `yaml:"name"`                      // Name is the agent identifier.
	Description     string    `yaml:"description"`               // Description summarizes the agent's role.
	Tools           *[]string `yaml:"tools,omitempty"`           // Tools is the optional tools allowlist.
	DisallowedTools []string  `yaml:"disallowedTools,omitempty"` // DisallowedTools lists denied tools.
	Model           string    `yaml:"model,omitempty"`           // Model is the optional model override.
	Effort          string    `yaml:"effort,omitempty"`          // Effort is the optional effort level.
	PermissionMode  string    `yaml:"permissionMode,omitempty"`  // PermissionMode is the optional permission mode.
}

// RenderAgentDefinition renders a Claude Code Markdown agent file with YAML frontmatter on line 1,
// ensuring BuiltinAgentToolName is present in disallowedTools, followed by an optional header comment and body.
func RenderAgentDefinition(def AgentDefinition) (string, error) {
	matter := frontMatter{
		Name:            def.Name,
		Description:     def.Description,
		Tools:           def.Tools,
		DisallowedTools: ensureDisallowedAgent(def.DisallowedTools),
		Model:           def.Model.OrEmpty(),
		Effort:          def.Effort.OrEmpty(),
		PermissionMode:  def.PermissionMode.OrEmpty(),
	}
	header, err := yaml.Marshal(matter)
	if err != nil {
		return "", fmt.Errorf("encode Claude agent definition header: %w", err)
	}
	content := frontMatterDelimiter + string(header) + frontMatterDelimiter
	if def.HeaderComment != "" {
		content += def.HeaderComment + "\n"
	}
	if def.Body != "" {
		content += "\n" + def.Body + "\n"
	}
	return content, nil
}

// ensureDisallowedAgent normalizes disallowed tools, preserves first-seen order without duplicates,
// and appends BuiltinAgentToolName if absent.
func ensureDisallowedAgent(tools []string) []string {
	result := make([]string, 0, len(tools)+1)
	for _, raw := range tools {
		name := strings.TrimSpace(raw)
		if name == "" || slices.Contains(result, name) {
			continue
		}
		result = append(result, name)
	}
	if !slices.Contains(result, BuiltinAgentToolName) {
		result = append(result, BuiltinAgentToolName)
	}
	return result
}
