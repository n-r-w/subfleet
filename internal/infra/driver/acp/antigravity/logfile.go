package antigravity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Permissions and filename template for per-launch diagnostic logs.
const (
	logDirPerm    os.FileMode = 0o700
	logFilePerm   os.FileMode = 0o600
	logFilePrefix             = "antigravity-"
	logFileSuffix             = "-*.log"
)

// prepareLogFile creates a private per-launch diagnostic log file under logsDir and returns its cleanup hook.
func prepareLogFile(logsDir, sessionID string) (logPath string, cleanup func() error, err error) {
	if strings.TrimSpace(logsDir) == "" {
		return "", nil, errors.New("antigravity ACP diagnostic log directory must not be empty")
	}
	if err = os.MkdirAll(logsDir, logDirPerm); err != nil {
		return "", nil, fmt.Errorf("create Antigravity ACP log directory %q: %w", logsDir, err)
	}
	stem := sanitizeStem(sessionID)
	pattern := logFilePrefix + stem + logFileSuffix
	file, err := os.CreateTemp(logsDir, pattern)
	if err != nil {
		return "", nil, fmt.Errorf("create Antigravity ACP log file in %q: %w", logsDir, err)
	}
	logPath = file.Name()
	if chmodErr := file.Chmod(logFilePerm); chmodErr != nil {
		_ = file.Close()
		_ = os.Remove(logPath)
		return "", nil, fmt.Errorf("set Antigravity ACP log file mode %q: %w", logPath, chmodErr)
	}
	if closeErr := file.Close(); closeErr != nil {
		_ = os.Remove(logPath)
		return "", nil, fmt.Errorf("close Antigravity ACP log file %q: %w", logPath, closeErr)
	}
	cleanPath := filepath.Clean(logPath)
	cleanup = func() error {
		if removeErr := os.Remove(cleanPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			return fmt.Errorf("remove Antigravity ACP log file %q: %w", cleanPath, removeErr)
		}
		return nil
	}
	return cleanPath, cleanup, nil
}

// sweepStaleLogs removes leftover Antigravity diagnostic log files in logsDir from previous daemon runs.
func sweepStaleLogs(ctx context.Context, logsDir string) error {
	if strings.TrimSpace(logsDir) == "" {
		return nil
	}
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read Antigravity ACP log directory %q: %w", logsDir, err)
	}
	var errs []error
	for _, entry := range entries {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(logsDir, entry.Name())
		if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			errs = append(errs, removeErr)
		}
	}
	return errors.Join(errs...)
}

// sanitizeStem reduces sessionID to safe filename characters for diagnostic log names.
func sanitizeStem(sessionID string) string {
	var b strings.Builder
	for _, r := range sessionID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "session"
	}
	return b.String()
}
