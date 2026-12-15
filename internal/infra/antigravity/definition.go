// Package antigravity encodes Antigravity Markdown agent definitions with YAML frontmatter.
package antigravity

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// DefinitionExtension is the filename suffix of Antigravity agent definition files.
	DefinitionExtension = ".md"

	// builtinToolNames lists Antigravity's built-in tool names used when computing exclusions.
	builtinToolNames = "read_file write_file edit_file run_command manage_task search_web schedule"

	frontMatterDelimiter = "---\n"
)

// AgentDefinition describes an Antigravity Markdown agent file to render.
type AgentDefinition struct {
	Name          string
	Description   string
	Tools         *[]string
	HeaderComment string
	Body          string
}

// frontMatter is Antigravity's native agent definition YAML header.
type frontMatter struct {
	Name        string    `yaml:"name"`
	Description string    `yaml:"description"`
	MainAgent   bool      `yaml:"mainAgent"`
	Subagent    bool      `yaml:"subagent"`
	Tools       *[]string `yaml:"tools,omitempty"`
}

// RenderAgentDefinition renders an Antigravity Markdown agent file with YAML frontmatter,
// an optional header comment immediately after the closing delimiter, and an optional body.
func RenderAgentDefinition(def AgentDefinition) (string, error) {
	matter := frontMatter{
		Name:        def.Name,
		Description: def.Description,
		MainAgent:   true,
		Subagent:    false,
		Tools:       def.Tools,
	}
	header, err := yaml.Marshal(matter)
	if err != nil {
		return "", fmt.Errorf("encode Antigravity agent definition header: %w", err)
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

// EffectiveTools computes the effective Antigravity tools allowlist from include and exclude lists.
func EffectiveTools(include, exclude []string) *[]string {
	if include == nil && exclude == nil {
		return nil
	}
	base := include
	if base == nil {
		base = strings.Fields(builtinToolNames)
	}
	tools := make([]string, 0, len(base))
	for _, tool := range base {
		if !slices.Contains(exclude, tool) {
			tools = append(tools, tool)
		}
	}
	return &tools
}
