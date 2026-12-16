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
)

// Materialize installs managed agent definition files for ACP profiles that implement ManagedDefinitionProfile.
func (s *Service) Materialize(ctx context.Context, cfg policy.Config) (map[string]string, error) {
	managed := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(cfg.Agents)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		agent := cfg.Agents[name]
		backend := cfg.Backends[agent.Backend]
		if backend.Driver != driver.ACP {
			continue
		}
		reg, err := s.lookupProfile(backend.Profile)
		if err != nil {
			return nil, fmt.Errorf("backends.%s: %w", agent.Backend, err)
		}
		mdp, ok := reg.Profile.(ManagedDefinitionProfile)
		if !ok || !mdp.NeedsManagedDefinition(agent) {
			continue
		}
		dir, err := mdp.AgentsDir(backend.Settings)
		if err != nil {
			return nil, fmt.Errorf("backends.%s: %w", agent.Backend, err)
		}
		def, err := captureManagedDefinition(name, dir, agent, mdp)
		if err != nil {
			return nil, fmt.Errorf("agents.%s: %w", name, err)
		}
		data, err := json.Marshal(def)
		if err != nil {
			return nil, fmt.Errorf("encode agents.%s managed definition: %w", name, err)
		}
		installed, writeErr := def.Materialize()
		if info, created := installed.Get(); created {
			s.installed.Record(def, info)
		}
		if writeErr != nil {
			return nil, fmt.Errorf("materialize agents.%s: %w", name, writeErr)
		}
		managed[name] = string(data)
	}
	return managed, nil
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

// captureManagedDefinition renders and hashes one ACP managed definition with the subfleet-acp- prefix.
func captureManagedDefinition(
	role, dir string, agent policy.Agent, mdp ManagedDefinitionProfile,
) (manageddef.ManagedDefinition, error) {
	ext := mdp.DefinitionExtension()
	if !manageddef.ValidDefinitionExtension(ext) {
		return manageddef.ManagedDefinition{}, fmt.Errorf("invalid ACP definition extension %q", ext)
	}
	if !filepath.IsAbs(dir) {
		return manageddef.ManagedDefinition{}, fmt.Errorf("invalid ACP managed definitions directory %q", dir)
	}
	body, err := common.ReadInstructions(agent.Instructions, agent.InstructionsFile)
	if err != nil {
		return manageddef.ManagedDefinition{}, fmt.Errorf("read instructions: %w", err)
	}
	unsigned, err := mdp.RenderDefinition(DefinitionInput{
		Name:         role,
		Description:  agent.Description,
		Body:         body,
		Tools:        agent.Tools,
		ExcludeTools: agent.ExcludeTools,
	})
	if err != nil {
		return manageddef.ManagedDefinition{}, fmt.Errorf("render managed definition metadata: %w", err)
	}
	name := manageddef.ManagedDefinitionName(managedDefinitionPrefix, role, []byte(unsigned))
	content, err := mdp.RenderDefinition(DefinitionInput{
		Name:         name,
		Description:  agent.Description,
		Body:         body,
		Tools:        agent.Tools,
		ExcludeTools: agent.ExcludeTools,
	})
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
