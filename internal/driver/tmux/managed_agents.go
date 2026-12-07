package tmux

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// Materialize installs generated definitions and records only successful exclusive creations.
func (s *Service) Materialize(ctx context.Context, cfg config.Config) (map[string]string, error) {
	managed := make(map[string]string)
	for _, name := range slices.Sorted(maps.Keys(cfg.Agents)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		agent := cfg.Agents[name]
		backend := cfg.Backends[agent.Backend]
		if backend.Driver != driver.TmuxSession || !definesAgent(agent) {
			continue
		}
		reg, ok := s.profiles[backend.Profile]
		if !ok {
			return nil, fmt.Errorf("backends.%s: unknown terminal profile %q", agent.Backend, backend.Profile)
		}
		profile, ok := reg.Compatibility.Default()
		if !ok {
			return nil, fmt.Errorf(
				"backends.%s: terminal profile %q has no compatibility routes",
				agent.Backend,
				backend.Profile,
			)
		}
		dir, err := agentDirectory(backend)
		if err != nil {
			return nil, fmt.Errorf("backends.%s: %w", agent.Backend, err)
		}
		d, err := captureDefinition(name, dir, agent, profile)
		if err != nil {
			return nil, fmt.Errorf("agents.%s: %w", name, err)
		}
		data, err := json.Marshal(d)
		if err != nil {
			return nil, fmt.Errorf("encode agents.%s managed definition: %w", name, err)
		}
		installed, writeErr := d.Materialize()
		if info, created := installed.Get(); created {
			s.installed.Record(d, info)
		}
		if writeErr != nil {
			return nil, fmt.Errorf("materialize agents.%s: %w", name, writeErr)
		}
		managed[name] = string(data)
	}
	return managed, nil
}

// agentDirectory reads the already validated directory for one terminal installation.
func agentDirectory(backend config.Backend) (string, error) {
	var options backendSettings
	if err := json.Unmarshal(backend.Settings, &options); err != nil {
		return "", fmt.Errorf("decode terminal backend: %w", err)
	}
	return options.AgentsDir, nil
}
