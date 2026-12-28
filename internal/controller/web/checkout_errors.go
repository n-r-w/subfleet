package web

import (
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// noWorkingDirectoryDiagnostic preserves the public text for a missing recorded directory.
const noWorkingDirectoryDiagnostic = "task has no registered working directory"

// checkoutDiagnostic keeps legacy API diagnostics independent of the domain error vocabulary.
func checkoutDiagnostic(err error) string {
	switch {
	case errors.Is(err, chat.ErrUnknown):
		return ErrUnknownTask.Error()
	case errors.Is(err, workspace.ErrNoWorkingDirectory):
		return noWorkingDirectoryDiagnostic
	default:
		return err.Error()
	}
}

// browserPathDiagnostic includes the path-policy context for a rejected directory.
func browserPathDiagnostic(err error) string {
	if errors.Is(err, workspace.ErrWorkingDirectoryProtected) {
		return errors.Join(ErrBrowserProtectedPath, err).Error()
	}
	return checkoutDiagnostic(err)
}
