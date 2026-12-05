// Package agents renders Antigravity managed agent definition files.
package agents

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet-go/internal/driver/tmux"
)

// definitionExtension is the filename suffix of Antigravity managed agent files.
const definitionExtension = ".md"

// frontMatter is Antigravity's native agent definition header.
type frontMatter struct {
	Name        string    `yaml:"name"`
	Description string    `yaml:"description"`
	MainAgent   bool      `yaml:"mainAgent"`
	Subagent    bool      `yaml:"subagent"`
	Tools       *[]string `yaml:"tools,omitempty"`
}

// DefinitionExtension returns Antigravity's managed agent file suffix.
func DefinitionExtension() string { return definitionExtension }

// RenderDefinition renders an Antigravity Markdown file with YAML frontmatter.
func RenderDefinition(input tmux.DefinitionInput) (string, error) {
	matter := frontMatter{
		Name:        input.Name,
		Description: input.Description,
		MainAgent:   true,
		Subagent:    false,
		Tools:       effectiveTools(input.Tools, input.ExcludeTools),
	}
	header, err := yaml.Marshal(matter)
	if err != nil {
		return "", fmt.Errorf("encode Antigravity definition header: %w", err)
	}
	const delimiter = "---\n"
	content := delimiter + string(header) + delimiter
	if input.Body != "" {
		content += "\n" + input.Body + "\n"
	}
	return content, nil
}

// effectiveTools distinguishes absent tool settings from an explicitly empty allowlist.
func effectiveTools(include, exclude []string) *[]string {
	if include == nil && exclude == nil {
		return nil
	}
	base := include
	if base == nil {
		base = strings.Fields("read_file write_file edit_file run_command manage_task search_web schedule")
	}
	tools := make([]string, 0, len(base))
	for _, tool := range base {
		if !slices.Contains(exclude, tool) {
			tools = append(tools, tool)
		}
	}
	return &tools
}
