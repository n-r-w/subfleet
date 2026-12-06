package tmux

import (
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/driver/common"
)

// managedDefinitionPrefix namespaces generated tmux agent definitions.
const managedDefinitionPrefix = "subfleet-"

// definition aliases the shared managed definition file descriptor for terminal launches.
type definition = common.ManagedDefinition

// decodeDefinition checks the path components before using an opaque saved definition.
func decodeDefinition(data string) (definition, error) {
	return common.DecodeManagedDefinition(managedDefinitionPrefix, data)
}

// definesAgent reports whether the role generates a native definition.
func definesAgent(role config.Agent) bool {
	return role.Instructions != "" || role.InstructionsFile != "" || role.Tools != nil || role.ExcludeTools != nil
}

// captureDefinition freezes the instructions and effective tools for a role using the profile's renderer.
func captureDefinition(name, dir string, role config.Agent, profile Profile) (definition, error) {
	ext := profile.DefinitionExtension()
	if !common.ValidDefinitionExtension(ext) {
		return definition{}, fmt.Errorf("invalid terminal definition extension %q", ext)
	}
	body, err := common.ReadInstructions(role.Instructions, role.InstructionsFile)
	if err != nil {
		return definition{}, fmt.Errorf("read terminal instructions: %w", err)
	}
	unsigned, err := profile.RenderDefinition(DefinitionInput{
		Name:         name,
		Description:  role.Description,
		Body:         body,
		Tools:        role.Tools,
		ExcludeTools: role.ExcludeTools,
	})
	if err != nil {
		return definition{}, fmt.Errorf("render managed definition metadata: %w", err)
	}
	generatedName := common.ManagedDefinitionName(managedDefinitionPrefix, name, []byte(unsigned))
	content, err := profile.RenderDefinition(DefinitionInput{
		Name:         generatedName,
		Description:  role.Description,
		Body:         body,
		Tools:        role.Tools,
		ExcludeTools: role.ExcludeTools,
	})
	if err != nil {
		return definition{}, fmt.Errorf("render managed definition content: %w", err)
	}
	return definition{
		Name:      generatedName,
		Extension: ext,
		Dir:       dir,
		Content:   content,
	}, nil
}
