package acp

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/manageddef"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
)

// Naming prefix and default frontmatter description for materialized managed orchestrator definitions.
const (
	managedOrchestratorDefinitionPrefix = managedDefinitionPrefix + "orch-"
	managedOrchestratorDescription      = "Subfleet managed orchestrator."
)

// Materialize installs managed agent definition files for ACP profiles that implement ManagedDefinitionProfile.
func (s *Service) Materialize(ctx context.Context, cfg policy.Config) (daemon.ManagedDefinitions, error) {
	agents := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(cfg.Agents)) {
		if err := ctx.Err(); err != nil {
			return daemon.ManagedDefinitions{}, err
		}
		agent := cfg.Agents[name]
		backend := cfg.Backends[agent.Backend]
		if backend.Driver != driver.ACP {
			continue
		}
		dir, mdp, needed, err := s.resolveManagedProfile(agent.Backend, backend, agent.Tools, agent.ExcludeTools)
		if err != nil {
			return daemon.ManagedDefinitions{}, err
		}
		if !needed {
			continue
		}
		body, err := common.ReadInstructions(agent.Instructions, agent.InstructionsFile)
		if err != nil {
			return daemon.ManagedDefinitions{}, fmt.Errorf("agents.%s: read instructions: %w", name, err)
		}
		encoded, err := s.materializeEntry(managedDefinitionPrefix, dir, DefinitionInput{
			Name:         name,
			Description:  agent.Description,
			Body:         body,
			Tools:        agent.Tools,
			ExcludeTools: agent.ExcludeTools,
		}, mdp, "agents."+name)
		if err != nil {
			return daemon.ManagedDefinitions{}, err
		}
		agents[name] = encoded
	}

	orchestrators := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(cfg.ManagedOrchestrators)) {
		if err := ctx.Err(); err != nil {
			return daemon.ManagedDefinitions{}, err
		}
		choice := cfg.ManagedOrchestrators[name]
		backend := cfg.Backends[choice.Backend]
		if backend.Driver != driver.ACP {
			continue
		}
		tools := choice.Tools.OrEmpty()
		excludeTools := choice.ExcludeTools.OrEmpty()
		dir, mdp, needed, err := s.resolveManagedProfile(choice.Backend, backend, tools, excludeTools)
		if err != nil {
			return daemon.ManagedDefinitions{}, err
		}
		if !needed {
			continue
		}
		encoded, err := s.materializeEntry(managedOrchestratorDefinitionPrefix, dir, DefinitionInput{
			Name:         name,
			Description:  managedOrchestratorDescription,
			Body:         choice.Instructions,
			Tools:        tools,
			ExcludeTools: excludeTools,
		}, mdp, "managed."+name)
		if err != nil {
			return daemon.ManagedDefinitions{}, err
		}
		orchestrators[name] = encoded
	}

	return daemon.ManagedDefinitions{
		Agents:        agents,
		Orchestrators: orchestrators,
	}, nil
}

// resolveManagedProfile checks whether backend requires a materialized definition for the given tool filters.
func (s *Service) resolveManagedProfile(
	backendName string,
	backend policy.Backend,
	tools, excludeTools []string,
) (dir string, mdp ManagedDefinitionProfile, needed bool, err error) {
	reg, err := s.lookupProfile(backend.Profile)
	if err != nil {
		return "", nil, false, fmt.Errorf("backends.%s: %w", backendName, err)
	}
	mdp, ok := reg.Profile.(ManagedDefinitionProfile)
	if !ok || !mdp.NeedsManagedDefinition(tools, excludeTools) {
		return "", nil, false, nil
	}
	dir, err = mdp.AgentsDir(backend.Settings)
	if err != nil {
		return "", nil, false, fmt.Errorf("backends.%s: %w", backendName, err)
	}
	return dir, mdp, true, nil
}

// materializeEntry renders, writes, records, and encodes one ACP managed definition.
func (s *Service) materializeEntry(
	prefix, dir string,
	input DefinitionInput,
	mdp ManagedDefinitionProfile,
	scope string,
) (string, error) {
	def, err := captureManagedDefinition(prefix, dir, input, mdp)
	if err != nil {
		return "", fmt.Errorf("%s: %w", scope, err)
	}
	data, err := json.Marshal(def)
	if err != nil {
		return "", fmt.Errorf("encode %s managed definition: %w", scope, err)
	}
	installed, writeErr := def.Materialize()
	if info, created := installed.Get(); created {
		s.installed.Record(def, info)
	}
	if writeErr != nil {
		return "", fmt.Errorf("materialize %s: %w", scope, writeErr)
	}
	return string(data), nil
}

// Prune removes only unchanged ACP-managed files installed by this daemon that are no longer referenced.
func (s *Service) Prune(ctx context.Context, cfg policy.Config, retained []driver.AgentReference) error {
	if s.installed.Empty() {
		return nil
	}
	paths, err := s.referencedPaths(cfg, retained)
	if err != nil {
		return err
	}
	return s.installed.Prune(ctx, paths)
}

// captureManagedDefinition renders and hashes one ACP managed definition under prefix.
func captureManagedDefinition(
	prefix, dir string, input DefinitionInput, mdp ManagedDefinitionProfile,
) (manageddef.ManagedDefinition, error) {
	ext := mdp.DefinitionExtension()
	if !manageddef.ValidDefinitionExtension(ext) {
		return manageddef.ManagedDefinition{}, fmt.Errorf("invalid ACP definition extension %q", ext)
	}
	if !filepath.IsAbs(dir) {
		return manageddef.ManagedDefinition{}, fmt.Errorf("invalid ACP managed definitions directory %q", dir)
	}
	unsigned, err := mdp.RenderDefinition(input)
	if err != nil {
		return manageddef.ManagedDefinition{}, fmt.Errorf("render managed definition metadata: %w", err)
	}
	name := manageddef.ManagedDefinitionName(prefix, input.Name, []byte(unsigned))
	signedInput := input
	signedInput.Name = name
	content, err := mdp.RenderDefinition(signedInput)
	if err != nil {
		return manageddef.ManagedDefinition{}, fmt.Errorf("render managed definition content: %w", err)
	}
	return manageddef.ManagedDefinition{
		Dir:       dir,
		Name:      name,
		Extension: ext,
		Content:   content,
	}, nil
}

// referencedPaths collects all active and retained managed definition file paths owned by ACP.
func (s *Service) referencedPaths(cfg policy.Config, retained []driver.AgentReference) (map[string]struct{}, error) {
	paths := make(map[string]struct{})
	for name := range cfg.Agents {
		backend := cfg.Backends[cfg.Agents[name].Backend]
		if backend.Driver != driver.ACP {
			continue
		}
		if data := cfg.ManagedAgents[name]; data != "" {
			if err := addManagedPath(paths, data); err != nil {
				return nil, fmt.Errorf("active agents.%s: %w", name, err)
			}
			continue
		}
		if err := s.retainRole(paths, backend, cfg.Agents[name].Settings); err != nil {
			return nil, fmt.Errorf("active agents.%s: %w", name, err)
		}
	}
	for name := range cfg.ManagedOrchestrators {
		backend := cfg.Backends[cfg.ManagedOrchestrators[name].Backend]
		if backend.Driver != driver.ACP {
			continue
		}
		if data := cfg.ManagedOrchestratorAgents[name]; data != "" {
			if err := addManagedPath(paths, data); err != nil {
				return nil, fmt.Errorf("active managed.%s: %w", name, err)
			}
			continue
		}
		if err := s.retainRole(paths, backend, nil); err != nil {
			return nil, fmt.Errorf("active managed.%s: %w", name, err)
		}
	}
	for _, ref := range retained {
		if err := s.retainLaunch(paths, ref); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

// retainRole preserves native named agent files referenced by an active ACP role.
func (s *Service) retainRole(paths map[string]struct{}, backend policy.Backend, rawRole []byte) error {
	reg, err := s.lookupProfile(backend.Profile)
	if err != nil {
		return err
	}
	mdp, ok := reg.Profile.(ManagedDefinitionProfile)
	if !ok {
		return nil
	}
	var opts agentSettings
	if len(rawRole) != 0 {
		if err = json.Unmarshal(rawRole, &opts); err != nil {
			return fmt.Errorf("decode ACP role settings: %w", err)
		}
	}
	dir, err := mdp.AgentsDir(backend.Settings)
	if err != nil {
		return err
	}
	return retainNativeNames(paths, mdp, dir, opts.ProfileSettings, backend.ExtraArgs)
}

// retainLaunch preserves managed or native agent files referenced by a retained session launch.
func (s *Service) retainLaunch(paths map[string]struct{}, ref driver.AgentReference) error {
	if ref.Definition != "" {
		return addManagedPath(paths, ref.Definition)
	}
	var snapshot LaunchSnapshot
	if err := json.Unmarshal([]byte(ref.Launch), &snapshot); err != nil {
		return fmt.Errorf("decode retained ACP launch: %w", err)
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return err
	}
	mdp, ok := reg.Profile.(ManagedDefinitionProfile)
	if !ok {
		return nil
	}
	dir, err := mdp.AgentsDir(snapshot.BackendSettings)
	if err != nil {
		return err
	}
	return retainNativeNames(paths, mdp, dir, snapshot.RoleSettings, snapshot.ExtraArgs)
}

// retainNativeNames records local file paths corresponding to named agents referenced by a profile.
func retainNativeNames(
	paths map[string]struct{}, mdp ManagedDefinitionProfile, dir string, roleSettings []byte, extraArgs []string,
) error {
	ext := mdp.DefinitionExtension()
	if !manageddef.ValidDefinitionExtension(ext) {
		return fmt.Errorf("invalid ACP definition extension %q", ext)
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("invalid ACP managed definitions directory %q", dir)
	}
	for _, name := range mdp.AgentNames(roleSettings, extraArgs) {
		if filepath.IsLocal(name) && filepath.Base(name) == name {
			paths[filepath.Join(dir, name+ext)] = struct{}{}
		}
	}
	return nil
}

// addManagedPath decodes one ACP managed definition payload and records its full path.
func addManagedPath(paths map[string]struct{}, data string) error {
	def, err := manageddef.DecodeManagedDefinition(managedDefinitionPrefix, data)
	if err != nil {
		return err
	}
	paths[def.Path()] = struct{}{}
	return nil
}
