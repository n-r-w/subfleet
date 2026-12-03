// Package logging configures the daemon's private rotating diagnostic file.
package logging

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/natefinch/lumberjack.v2"
)

const (
	fileName = "subfleet.log" // fileName is the active operator diagnostic file.
	fileMode = 0o600          // fileMode keeps new diagnostic files private to the daemon owner.
	dirMode  = 0o700          // dirMode keeps new daemon state private.
)

// New checks the log destination before startup and lets lumberjack own all rotation.
func New(stateDir string, maxSizeMiB, maxArchives int) (*lumberjack.Logger, error) {
	if err := os.MkdirAll(stateDir, dirMode); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}
	path := filepath.Join(stateDir, fileName)
	// Lumberjack opens lazily; opening once reports startup I/O failures before slog can discard them.
	//nolint:gosec // The operator owns state_dir.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, fileMode)
	if err != nil {
		return nil, fmt.Errorf("open daemon log: %w", err)
	}
	// Lumberjack inherits the existing file mode when it rotates the file.
	if checkErr := errors.Join(file.Chmod(fileMode), file.Close()); checkErr != nil {
		return nil, fmt.Errorf("prepare private daemon log: %w", checkErr)
	}
	return &lumberjack.Logger{
		Filename:   path,
		MaxSize:    maxSizeMiB,
		MaxAge:     0,
		MaxBackups: maxArchives,
		LocalTime:  false,
		Compress:   false,
	}, nil
}
