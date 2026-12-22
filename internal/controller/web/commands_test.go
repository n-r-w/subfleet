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
		name             string
		err              error
		status           int
		recovery         string
		nonEmptyRecovery bool
	}{
		{
			name:             "generic",
			err:              errors.New("device fault"),
			status:           http.StatusInternalServerError,
			recovery:         "",
			nonEmptyRecovery: false,
		},
		{
			name:             "fenced",
			err:              branch.ErrFenced,
			status:           http.StatusConflict,
			recovery:         "",
			nonEmptyRecovery: false,
		},
		{
			name:             "archived",
			err:              chat.ErrArchived,
			status:           http.StatusConflict,
			recovery:         "",
			nonEmptyRecovery: true,
		},
		{
			name: "actionable",
			err: CommandError{
				Cause:    errors.New("permission denied"),
				Field:    "path",
				Recovery: recovery,
				Conflict: false,
				Current:  mo.None[chat.State](),
			},
			status:           http.StatusBadRequest,
			recovery:         recovery,
			nonEmptyRecovery: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by mapping the error to the Operator API response.
			detail, status := commandError(tc.err)

			// Assert the original diagnostic, HTTP status, and recovery guidance.
			require.Equal(t, tc.err.Error(), detail.Error)
			require.Equal(t, tc.status, status)
			if tc.nonEmptyRecovery {
				require.NotEmpty(t, detail.Recovery)
			} else {
				require.Equal(t, tc.recovery, detail.Recovery)
			}
		})
	}
}
