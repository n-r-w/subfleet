// Package codex implements filesystem, TOML/JSON, and codex app-server RPC adapters for Codex setup.
package codex

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/mo"

	codexconfig "github.com/n-r-w/subfleet/internal/infra/codex/config"
	infrasetup "github.com/n-r-w/subfleet/internal/infra/setup"
	codexuc "github.com/n-r-w/subfleet/internal/usecase/setup/codex"
)

const (
	// HomeEnvVar is the environment variable overriding Codex CLI's home directory.
	HomeEnvVar = "CODEX_HOME"

	// defaultConfigRelDir is Codex CLI's default home directory under the user's home.
	defaultConfigRelDir = ".codex"

	// dryRunTempDirPattern names disposable CODEX_HOME directories created for dry-run RPC previews.
	dryRunTempDirPattern = "subfleet-codex-dryrun-*"
)

// Store implements filesystem, config decoding, and TOML/JSON codecs for Codex setup.
type Store struct {
	// codexHome is the captured CODEX_HOME fallback used when no explicit override is passed.
	codexHome string
}

var _ codexuc.Store = (*Store)(nil)

// NewStore constructs a Codex setup store adapter with an optional injected CODEX_HOME fallback.
func NewStore(codexHome string) *Store {
	return &Store{codexHome: codexHome}
}

// ResolveConfigDir resolves --config-dir, then injected CODEX_HOME, then ~/.codex, expanding ~/ prefixes.
func (s *Store) ResolveConfigDir(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return infrasetup.ExpandHomePath(trimmed)
	}
	if envHome := strings.TrimSpace(s.codexHome); envHome != "" {
		return infrasetup.ExpandHomePath(envHome)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, defaultConfigRelDir), nil
}

// DirExists reports whether path exists on disk.
func (*Store) DirExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
	return true, nil
}

// EnsureDir creates path and any missing parent directories.
func (*Store) EnsureDir(path string) error {
	if err := os.MkdirAll(path, infrasetup.DefaultDirPerm); err != nil {
		return fmt.Errorf("create directory %s: %w", path, err)
	}
	return nil
}

// DecodeSettings unmarshals Codex orchestrator client settings into usecase Settings.
func (*Store) DecodeSettings(raw mo.Option[[]byte]) (codexuc.Settings, error) {
	decoded, err := codexconfig.DecodeSettings(raw)
	if err != nil {
		return codexuc.Settings{}, err
	}
	return codexuc.Settings{
		SandboxMode:    decoded.SandboxMode,
		ApprovalPolicy: decoded.ApprovalPolicy,
		WebSearch:      decoded.WebSearch,
		ShellTool:      decoded.ShellTool,
	}, nil
}

// InspectFile performs os.Lstat on path and reads its bytes when it is a regular file.
func (*Store) InspectFile(path string) (codexuc.FileState, error) {
	info, statErr := os.Lstat(path)
	switch {
	case statErr == nil:
		if !info.Mode().IsRegular() {
			return codexuc.FileState{
				Exists:  true,
				Regular: false,
				Content: nil,
			}, nil
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // Path is within resolved Codex config dir.
		if readErr != nil {
			return codexuc.FileState{}, fmt.Errorf("read %s: %w", path, readErr)
		}
		return codexuc.FileState{
			Exists:  true,
			Regular: true,
			Content: data,
		}, nil
	case errors.Is(statErr, os.ErrNotExist):
		return codexuc.FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil
	default:
		return codexuc.FileState{}, fmt.Errorf("stat %s: %w", path, statErr)
	}
}

// ListProfileFiles returns sorted regular *.config.toml files in configDir (excluding config.toml).
func (*Store) ListProfileFiles(configDir string) ([]codexuc.ProfileFile, error) {
	entries, err := os.ReadDir(configDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", configDir, err)
	}
	files := make([]codexuc.ProfileFile, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if name == configFileName || !strings.HasSuffix(name, profileFileSuffix) || !entry.Type().IsRegular() {
			continue
		}
		candidate := filepath.Join(configDir, name)
		data, readErr := os.ReadFile(candidate) //nolint:gosec // Direct child of resolved Codex configDir.
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", candidate, readErr)
		}
		files = append(files, codexuc.ProfileFile{
			Path:    candidate,
			Content: data,
		})
	}
	return files, nil
}

// WriteFile writes data to path atomically, creating parent directories and preserving file permissions.
func (*Store) WriteFile(path string, data []byte) error {
	return infrasetup.AtomicWriteFile(path, data, infrasetup.DefaultFilePerm)
}

// RemoveFile deletes the file at path.
func (*Store) RemoveFile(path string) error {
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// CreateDryRunTempDir creates a disposable temporary CODEX_HOME directory with a cleanup callback.
func (*Store) CreateDryRunTempDir() (tmpDir, canonTmpDir string, cleanup func(), err error) {
	tmpDir, err = os.MkdirTemp("", dryRunTempDirPattern)
	if err != nil {
		return "", "", nil, fmt.Errorf("create dry-run temp dir: %w", err)
	}
	return tmpDir, evalSymlinksOrClean(tmpDir), func() {
		_ = os.RemoveAll(tmpDir)
	}, nil
}

// CanonicalHooksPath resolves symlinks for hooksPath when present to match Codex canonical keys.
func (*Store) CanonicalHooksPath(hooksPath string) string {
	if resolved, err := filepath.EvalSymlinks(hooksPath); err == nil {
		return resolved
	}
	return filepath.Join(evalSymlinksOrClean(filepath.Dir(hooksPath)), filepath.Base(hooksPath))
}

// evalSymlinksOrClean returns filepath.EvalSymlinks(path) if resolvable, else filepath.Clean(path).
func evalSymlinksOrClean(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
