package tmux

import (
	"fmt"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/manageddef"
)

// managedDefinitionPrefix namespaces generated tmux agent definitions.
const managedDefinitionPrefix = "subfleet-"

// definition aliases the shared managed definition file descriptor for terminal launches.
type definition = manageddef.ManagedDefinition

// decodeDefinition checks the path components before using an opaque saved definition.
func decodeDefinition(data string) (definition, error) {
	return manageddef.DecodeManagedDefinition(managedDefinitionPrefix, data)
}

// captureDefinition freezes the instructions and effective tools for a role using the profile's renderer.
func captureDefinition(name, dir string, role config.Agent, mdp ManagedDefinitionProfile) (definition, error) {
	ext := mdp.DefinitionExtension()
	if !manageddef.ValidDefinitionExtension(ext) {
		return definition{}, fmt.Errorf("invalid terminal definition extension %q", ext)
	}
	if !filepath.IsAbs(dir) {
		return definition{}, fmt.Errorf("invalid terminal managed definitions directory %q", dir)
	}
	body, err := common.ReadInstructions(role.Instructions, role.InstructionsFile)
	if err != nil {
		return definition{}, fmt.Errorf("read terminal instructions: %w", err)
	}
	unsigned, err := mdp.RenderDefinition(DefinitionInput{
		Name:         name,
		Description:  role.Description,
		Body:         body,
		Tools:        role.Tools,
		ExcludeTools: role.ExcludeTools,
	})
	if err != nil {
		return definition{}, fmt.Errorf("render managed definition metadata: %w", err)
	}
	generatedName := manageddef.ManagedDefinitionName(managedDefinitionPrefix, name, []byte(unsigned))
	content, err := mdp.RenderDefinition(DefinitionInput{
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
