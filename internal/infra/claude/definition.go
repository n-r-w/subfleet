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
	Name            string
	Description     string
	Tools           *[]string
	DisallowedTools []string
	Model           mo.Option[string]
	Effort          mo.Option[string]
	PermissionMode  mo.Option[string]
	HeaderComment   string
	Body            string
}

// frontMatter is Claude Code's native agent definition YAML header.
type frontMatter struct {
	Name            string    `yaml:"name"`
	Description     string    `yaml:"description"`
	Tools           *[]string `yaml:"tools,omitempty"`
	DisallowedTools []string  `yaml:"disallowedTools,omitempty"`
	Model           string    `yaml:"model,omitempty"`
	Effort          string    `yaml:"effort,omitempty"`
	PermissionMode  string    `yaml:"permissionMode,omitempty"`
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
