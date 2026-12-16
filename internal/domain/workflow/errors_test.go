//go:build !integration

package workflow

import (
	"errors"
	"fmt"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestOperationErrorMessageAndUnwrap verifies Error() precedence, neutral fallback, and multi-error Unwrap matching.
func TestOperationErrorMessageAndUnwrap(t *testing.T) {
	t.Parallel()

	// Arrange an underlying runtime cause wrapped in a diagnostic and a workflow operation sentinel.
	rootCause := errors.New("sqlite busy")
	wrappedCause := fmt.Errorf("persist transition: %w", rootCause)
	both := OperationError{
		Reason:  ErrWorkflowSave,
		Cause:   wrappedCause,
		Current: mo.None[Run](),
	}

	// Act & Assert when both Cause and Reason are present, Error() preserves Cause and errors.Is matches both.
	require.EqualError(t, both, wrappedCause.Error())
	require.ErrorIs(t, both, rootCause)
	require.ErrorIs(t, both, wrappedCause)
	require.ErrorIs(t, both, ErrWorkflowSave)
	require.NotErrorIs(t, both, ErrRunUnavailable)

	// Arrange a refusal with only Reason set.
	reasonOnly := OperationError{
		Reason:  ErrRevisionChanged,
		Cause:   nil,
		Current: mo.None[Run](),
	}

	// Act & Assert when only Reason is set, Error() returns Reason and errors.Is matches it.
	require.EqualError(t, reasonOnly, ErrRevisionChanged.Error())
	require.ErrorIs(t, reasonOnly, ErrRevisionChanged)
	require.NotErrorIs(t, reasonOnly, ErrWorkflowSave)

	// Arrange a failure with only Cause set.
	causeOnly := OperationError{
		Reason:  nil,
		Cause:   rootCause,
		Current: mo.None[Run](),
	}

	// Act & Assert when only Cause is set, Error() returns Cause and errors.Is matches it.
	require.EqualError(t, causeOnly, rootCause.Error())
	require.ErrorIs(t, causeOnly, rootCause)

	// Arrange an empty OperationError with neither Cause nor Reason.
	empty := OperationError{
		Reason:  nil,
		Cause:   nil,
		Current: mo.None[Run](),
	}

	// Act & Assert when both are nil, Error() falls back to a neutral domain message and Unwrap is empty.
	require.EqualError(t, empty, "workflow operation failed")
	require.Empty(t, empty.Unwrap())
}
