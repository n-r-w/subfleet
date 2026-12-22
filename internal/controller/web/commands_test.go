//go:build !integration

package web

import (
	"errors"
	"net/http"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// TestCommandError verifies that only errors with actionable recovery include it.
func TestCommandError(t *testing.T) {
	t.Parallel()

	// Arrange failures with and without a specific recovery action.
	const recovery = "Choose another path."
	for _, tc := range []struct {
		name     string
		err      error
		status   int
		recovery string
	}{
		{"generic", errors.New("device fault"), http.StatusInternalServerError, ""},
		{"fenced", branch.ErrFenced, http.StatusConflict, ""},
		{"archived", chat.ErrArchived, http.StatusConflict, "Restore the chat before sending commands."},
		{"actionable", CommandError{
			Cause:    errors.New("permission denied"),
			Field:    "path",
			Recovery: recovery,
			Conflict: false,
			Current:  mo.None[chat.State](),
		}, http.StatusBadRequest, recovery},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by mapping the error to the Operator API response.
			detail, status := commandError(tc.err)

			// Assert the original diagnostic, HTTP status, and recovery guidance.
			require.Equal(t, tc.err.Error(), detail.Error)
			require.Equal(t, tc.status, status)
			require.Equal(t, tc.recovery, detail.Recovery)
		})
	}
}
