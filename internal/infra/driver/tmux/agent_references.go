package tmux

import (
	"encoding/json/v2"
	"fmt"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/manageddef"
)

// referencedPaths interprets current terminal roles and the terminal driver's selected and saved bindings.
func (s *Service) referencedPaths(cfg config.Config, retained []driver.AgentReference) (map[string]struct{}, error) {
	paths := make(map[string]struct{})
	for name := range cfg.Agents {
		backend := cfg.Backends[cfg.Agents[name].Backend]
		if backend.Driver != driver.TmuxSession {
			continue
		}
		if data := cfg.ManagedAgents[name]; data != "" {
			if err := addGeneratedPath(paths, data); err != nil {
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

// retainRole protects a native name without claiming ownership of it or materializing anything.
func (s *Service) retainRole(paths map[string]struct{}, backend config.Backend, roleSettings []byte) error {
	profileSettings, err := decodeProfileBackendSettings(backend.Settings)
	if err != nil {
		return err
	}
	return s.retainNative(paths, backend.Profile, profileSettings, roleSettings, backend.ExtraArgs)
}

// retainLaunch reads the immutable native selection when there was no generated definition to save.
func (s *Service) retainLaunch(paths map[string]struct{}, ref driver.AgentReference) error {
	if ref.Definition != "" {
		return addGeneratedPath(paths, ref.Definition)
	}
	var launch launchSnapshot
	if err := json.Unmarshal([]byte(ref.Launch), &launch); err != nil {
		return fmt.Errorf("decode retained terminal selection: %w", err)
	}
	return s.retainNative(paths, launch.Profile, launch.Backend.ProfileSettings, launch.RoleSettings, launch.ExtraArgs)
}

// retainNative keeps local file names separately from owned generated content.
func (s *Service) retainNative(
	paths map[string]struct{}, kind driver.ProfileKind, backendSettings, roleSettings []byte, args []string,
) error {
	reg, ok := s.profiles[kind]
	if !ok {
		return fmt.Errorf("unknown terminal profile %q in retained agent selection", kind)
	}
	profile, ok := reg.Compatibility.Default()
	if !ok {
		return fmt.Errorf("terminal profile %q has no compatibility routes in retained agent selection", kind)
	}
	mdp, ok := profile.(ManagedDefinitionProfile)
	if !ok {
		return nil
	}
	ext := mdp.DefinitionExtension()
	if !manageddef.ValidDefinitionExtension(ext) {
		return fmt.Errorf("invalid terminal definition extension %q in retained agent selection", ext)
	}
	dir, err := mdp.AgentsDir(backendSettings)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("invalid terminal managed definitions directory %q in retained agent selection", dir)
	}
	for _, name := range mdp.AgentNames(roleSettings, args) {
		if filepath.IsLocal(name) && filepath.Base(name) == name {
			paths[filepath.Join(dir, name+ext)] = struct{}{}
		}
	}
	return nil
}

// addGeneratedPath keeps the materialized target from an opaque terminal definition.
func addGeneratedPath(paths map[string]struct{}, data string) error {
	d, err := decodeDefinition(data)
	if err != nil {
		return err
	}
	paths[d.Path()] = struct{}{}
	return nil
}
