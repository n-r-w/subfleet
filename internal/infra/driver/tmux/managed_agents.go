package tmux

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
)

// Materialize installs generated definitions for profiles supporting ManagedDefinitionProfile.
func (s *Service) Materialize(ctx context.Context, cfg config.Config) (daemon.ManagedDefinitions, error) {
	managed := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(cfg.Agents)) {
		if err := ctx.Err(); err != nil {
			return daemon.ManagedDefinitions{}, err
		}
		agent := cfg.Agents[name]
		backend := cfg.Backends[agent.Backend]
		if backend.Driver != driver.TmuxSession {
			continue
		}
		reg, ok := s.profiles[backend.Profile]
		if !ok {
			return daemon.ManagedDefinitions{}, fmt.Errorf(
				"backends.%s: unknown terminal profile %q", agent.Backend, backend.Profile,
			)
		}
		profile, ok := reg.Compatibility.Default()
		if !ok {
			return daemon.ManagedDefinitions{}, fmt.Errorf(
				"backends.%s: terminal profile %q has no compatibility routes",
				agent.Backend,
				backend.Profile,
			)
		}
		mdp, ok := profile.(ManagedDefinitionProfile)
		if !ok || !mdp.NeedsManagedDefinition(agent) {
			continue
		}
		profileSettings, err := decodeProfileBackendSettings(backend.Settings)
		if err != nil {
			return daemon.ManagedDefinitions{}, fmt.Errorf("backends.%s: %w", agent.Backend, err)
		}
		dir, err := mdp.AgentsDir(profileSettings)
		if err != nil {
			return daemon.ManagedDefinitions{}, fmt.Errorf("backends.%s: %w", agent.Backend, err)
		}
		d, err := captureDefinition(name, dir, agent, mdp)
		if err != nil {
			return daemon.ManagedDefinitions{}, fmt.Errorf("agents.%s: %w", name, err)
		}
		data, err := json.Marshal(d)
		if err != nil {
			return daemon.ManagedDefinitions{}, fmt.Errorf("encode agents.%s managed definition: %w", name, err)
		}
		installed, writeErr := d.Materialize()
		if info, created := installed.Get(); created {
			s.installed.Record(d, info)
		}
		if writeErr != nil {
			return daemon.ManagedDefinitions{}, fmt.Errorf("materialize agents.%s: %w", name, writeErr)
		}
		managed[name] = string(data)
	}
	return daemon.ManagedDefinitions{
		Agents:        managed,
		Orchestrators: nil,
	}, nil
}

// decodeProfileBackendSettings unmarshals backend settings and returns the opaque profile payload.
func decodeProfileBackendSettings(raw []byte) ([]byte, error) {
	var options backendSettings
	if err := json.Unmarshal(raw, &options); err != nil {
		return nil, fmt.Errorf("decode terminal backend: %w", err)
	}
	return options.ProfileSettings, nil
}
