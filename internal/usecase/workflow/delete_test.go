//go:build !integration

package workflow

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// TestForgetDeleted removes failures tied to either deleted identity while preserving other failures.
func TestForgetDeleted(t *testing.T) {
	t.Parallel()
	// Arrange diagnostics for two deleted records and an unrelated run.
	var svc Service
	cause := errors.New("fixture failure")
	svc.ReportWorkflowFailure(t.Context(), opRead, delegation.Origin{}, mo.Some("sf-1"), "run-1", cause)
	svc.ReportWorkflowFailure(t.Context(), opRead, delegation.Origin{}, mo.None[string](), "run-2", cause)
	svc.ReportWorkflowFailure(t.Context(), opRead, delegation.Origin{}, mo.Some("sf-3"), "run-3", cause)

	// Act by forgetting one session and one standalone run.
	svc.ForgetDeleted([]string{"sf-1"}, []string{"run-2"})

	// Assert only the unaffected failure remains.
	failures := svc.RecentFailures()
	require.Len(t, failures, 1)
	require.Equal(t, mo.Some("run-3"), failures[0].RunID)
}
