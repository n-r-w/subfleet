// Package pi implements filesystem, JSON, and managed TypeScript extension adapters for Pi CLI setup.
package pi

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/mo"

	piconfig "github.com/n-r-w/subfleet/internal/infra/pi/config"
	infrasetup "github.com/n-r-w/subfleet/internal/infra/setup"
	piuc "github.com/n-r-w/subfleet/internal/usecase/setup/pi"
)

const (
	// HomeEnvVar names the environment variable overriding Pi's default agent configuration directory.
	HomeEnvVar = "PI_CODING_AGENT_DIR"

	// defaultConfigRelDir is Pi's default configuration directory under the user's home.
	defaultConfigRelDir = ".pi/agent"
)

// Store implements Pi filesystem, settings decoding, mcp.json planning, and extension rendering for setup.
type Store struct {
	// envConfigDir is the captured PI_CODING_AGENT_DIR value used when no explicit override is passed.
	envConfigDir string
}

var _ piuc.Store = (*Store)(nil)

// NewStore constructs a Pi setup store adapter with the captured PI_CODING_AGENT_DIR value.
func NewStore(envConfigDir string) *Store {
	return &Store{
		envConfigDir: envConfigDir,
	}
}

// ResolveConfigDir resolves the Pi agent config dir via override -> PI_CODING_AGENT_DIR -> ~/.pi/agent.
func (s *Store) ResolveConfigDir(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return infrasetup.ExpandHomePath(trimmed)
	}
	if trimmed := strings.TrimSpace(s.envConfigDir); trimmed != "" {
		return infrasetup.ExpandHomePath(trimmed)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, defaultConfigRelDir), nil
}

// DecodeSettings unmarshals orchestrator.clients.pi settings into usecase Settings.
func (*Store) DecodeSettings(raw mo.Option[[]byte]) (piuc.Settings, error) {
	decoded, err := piconfig.DecodeSettings(raw)
	if err != nil {
		return piuc.Settings{}, err
	}
	return piuc.Settings{
		Tools:               decoded.Tools,
		ExcludeTools:        decoded.ExcludeTools,
		ReplaceSystemPrompt: decoded.ReplaceSystemPrompt,
	}, nil
}

// InspectFile performs os.Lstat on path and reads its bytes when it is a regular file.
func (*Store) InspectFile(path string) (piuc.FileState, error) {
	info, statErr := os.Lstat(path)
	switch {
	case statErr == nil:
		if !info.Mode().IsRegular() {
			return piuc.FileState{
				Exists:  true,
				Regular: false,
				Content: nil,
			}, nil
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // Path is within resolved Pi config dir.
		if readErr != nil {
			return piuc.FileState{}, fmt.Errorf("read %s: %w", path, readErr)
		}
		return piuc.FileState{
			Exists:  true,
			Regular: true,
			Content: data,
		}, nil
	case errors.Is(statErr, os.ErrNotExist):
		return piuc.FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil
	default:
		return piuc.FileState{}, fmt.Errorf("stat %s: %w", path, statErr)
	}
}

// WriteFile writes content to path atomically, creating parent directories and preserving permissions.
func (*Store) WriteFile(path string, content []byte) error {
	return infrasetup.AtomicWriteFile(path, content, infrasetup.DefaultFilePerm)
}

// RemoveFile deletes the file at path.
func (*Store) RemoveFile(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}
