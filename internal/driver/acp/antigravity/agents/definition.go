// Package agents renders Antigravity ACP managed agent definition files.
package agents

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/driver/acp"
)

const (
	// definitionExtension is the filename suffix of Antigravity managed agent files.
	definitionExtension = ".md"

	// builtinToolNames lists Antigravity's built-in tool names used when computing exclusions.
	builtinToolNames = "read_file write_file edit_file run_command manage_task search_web schedule"

	frontMatterDelimiter = "---\n"
)

// frontMatter is Antigravity's native agent definition YAML header.
type frontMatter struct {
	Name        string    `yaml:"name"`
	Description string    `yaml:"description"`
	MainAgent   bool      `yaml:"mainAgent"`
	Subagent    bool      `yaml:"subagent"`
	Tools       *[]string `yaml:"tools,omitempty"`
}

// DefinitionExtension returns Antigravity's managed agent file suffix.
func DefinitionExtension() string {
	return definitionExtension
}

// RenderDefinition renders an Antigravity Markdown file with YAML frontmatter and optional instruction body.
func RenderDefinition(input acp.DefinitionInput) (string, error) {
	matter := frontMatter{
		Name:        input.Name,
		Description: input.Description,
		MainAgent:   true,
		Subagent:    false,
		Tools:       effectiveTools(input.Tools, input.ExcludeTools),
	}
	header, err := yaml.Marshal(matter)
	if err != nil {
		return "", fmt.Errorf("encode Antigravity ACP definition header: %w", err)
	}
	content := frontMatterDelimiter + string(header) + frontMatterDelimiter
	if input.Body != "" {
		content += "\n" + input.Body + "\n"
	}
	return content, nil
}

// effectiveTools computes the effective Antigravity tools allowlist from include and exclude lists.
func effectiveTools(include, exclude []string) *[]string {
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
