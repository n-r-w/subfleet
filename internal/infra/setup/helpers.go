// Package setup provides shared filesystem and shell helpers for host-client setup adapters.
package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultDirPerm creates missing client configuration directories for the current user.
	DefaultDirPerm os.FileMode = 0o750

	// DefaultFilePerm sets owner-only read/write permissions for newly created configuration files.
	DefaultFilePerm os.FileMode = 0o600

	// tempFilePattern creates same-directory temp files for atomic config replacement.
	tempFilePattern = ".subfleet-setup-*.tmp"

	// shellSpecialChars lists characters that require single-quoting a binary path in shell commands.
	shellSpecialChars = " \t\n'\"\\$`!&;|<>()?*[]{}~#"
)

// AtomicWriteFile creates parent directories and replaces path via a same-directory temporary file,
// preserving the existing file mode or falling back to defaultPerm.
func AtomicWriteFile(path string, data []byte, defaultPerm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, DefaultDirPerm); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	perm := defaultPerm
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

// ShellCommand preserves argument boundaries for hooks executed by a shell.
func ShellCommand(binaryPath string, args []string) string {
	var cmd strings.Builder
	cmd.WriteString(ShellQuoteCommand(binaryPath))
	for _, arg := range args {
		cmd.WriteByte(' ')
		cmd.WriteString(ShellQuoteCommand(arg))
	}
	return cmd.String()
}

// ShellQuoteCommand quotes a command word containing shell metacharacters or whitespace.
func ShellQuoteCommand(binaryPath string) string {
	if !strings.ContainsAny(binaryPath, shellSpecialChars) {
		return binaryPath
	}
	return "'" + strings.ReplaceAll(binaryPath, "'", `'\''`) + "'"
}

// ExpandHomePath expands a leading "~" or "~/" against the current user's home directory.
func ExpandHomePath(path string) (string, error) {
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

// ResolveExecutablePath returns the absolute path of the current executable, resolving symlinks when possible.
func ResolveExecutablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil {
		return resolved, nil
	}
	return exe, nil
}
