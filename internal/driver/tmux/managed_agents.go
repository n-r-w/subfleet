package tmux

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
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
		installed, writeErr := d.materialize()
		if info, created := installed.Get(); created {
			path := d.path()
			if physical, resolveErr := filepath.EvalSymlinks(d.Dir); resolveErr == nil {
				path = filepath.Join(physical, filepath.Base(path))
			}
			s.installed[path] = installedDefinition{
				file:   info,
				digest: sha256.Sum256([]byte(d.Content)),
			}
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

// installedDefinition proves the daemon installed this file with exactly these bytes.
type installedDefinition struct {
	file   os.FileInfo
	digest [sha256.Size]byte
}
