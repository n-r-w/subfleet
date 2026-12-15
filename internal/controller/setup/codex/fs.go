package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// defaultConfigRelDir is Codex CLI's default home directory under the user's home.
	defaultConfigRelDir = ".codex"

	// Filesystem permissions and temp file patterns.
	configDirPerm        os.FileMode = 0o750
	configFilePerm       os.FileMode = 0o600
	tempFilePattern                  = ".subfleet-setup-*.tmp"
	dryRunTempDirPattern             = "subfleet-codex-dryrun-*"
)

// resolveConfigDir resolves --config-dir, then $CODEX_HOME, then ~/.codex, expanding ~/ prefixes.
func resolveConfigDir(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return expandHomePath(trimmed)
	}
	if envHome := strings.TrimSpace(os.Getenv(codexHomeEnvVar)); envHome != "" {
		return expandHomePath(envHome)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, defaultConfigRelDir), nil
}

// expandHomePath expands a leading "~" or "~/" against the current user's home directory.
func expandHomePath(path string) (string, error) {
	if path == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		return home, nil
	}
	if rel, ok := strings.CutPrefix(path, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		return filepath.Join(home, rel), nil
	}
	return filepath.Clean(path), nil
}

// atomicWriteFile creates parent directories and replaces path via a same-directory temporary file.
func atomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, configDirPerm); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	perm := configFilePerm
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, tempFilePattern)
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if chmodErr := tmp.Chmod(perm); chmodErr != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file %s: %w", tmpPath, chmodErr)
	}
	if _, writeErr := tmp.Write(data); writeErr != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file %s: %w", tmpPath, writeErr)
	}
	if closeErr := tmp.Close(); closeErr != nil {
		return fmt.Errorf("close temp file %s: %w", tmpPath, closeErr)
	}
	if renameErr := os.Rename(tmpPath, path); renameErr != nil {
		return fmt.Errorf("replace %s: %w", path, renameErr)
	}
	cleanup = false
	return nil
}
