//go:build !integration

package status

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestMisplacedOwnerToken checks the lookup uses the original ID and preserves it in the diagnostic.
func TestMisplacedOwnerToken(t *testing.T) {
	t.Parallel()
	// Arrange an authenticated owner that confuses its owner token with an ID.
	credential := "sfo_" + strings.Repeat("a", 64)
	ctrl := gomock.NewController(t)
	repo := NewMockSessionReader(ctrl)
	live := NewMockLiveObserver(ctrl)
	svc := New(repo, nil, live, nil, time.Now)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", credential).Return(nil, nil)

	// Act by looking up the misplaced credential.
	_, err := svc.Status(t.Context(), "owner", credential)

	// Assert the rejection uses UnknownSession and retains the complete identifier for the operator.
	require.Error(t, err)
	require.Equal(t, delegation.UnknownSession.WithCause(errors.Unwrap(err)), err)
	require.ErrorContains(t, err, credential)
}

// TestStatusOverlaysLiveFault checks that Status overlays a live write fault even on settled turns.
func TestStatusOverlaysLiveFault(t *testing.T) {
	t.Parallel()
	// Arrange a committed settled view and a live write fault for the same session.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionReader(ctrl)
	live := NewMockLiveObserver(ctrl)
	svc := New(repo, nil, live, nil, time.Now)
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-7",
		Status:        execution.Idle,
		Version: execution.Version{
			Revision:  7,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      7,
		HasRuntime:   false,
		Outcome:      mo.Some(execution.Completed),
		Response:     mo.Some("done"),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	view := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
	}
	fault := view
	view.LastSeq++ // History advanced independently after the write fault.
	fault.Status = execution.Error
	fault.Failure = mo.Some(execution.FailureError{
		Code:           "storage_write_failed",
		Cause:          errors.New("exit write failed"),
		Uncertain:      false,
		MayHaveEffects: false,
	})
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "sf-1").Return([]delegation.View{view}, nil)
	live.EXPECT().WriteFault("sf-7").Return(fault, true)

	// Act by querying status for the session.
	got, err := svc.Status(t.Context(), "owner", "sf-1")

	// Assert the live fault replaces the committed view.
	require.NoError(t, err)
	fault.LastSeq = view.LastSeq
	require.Equal(t, []delegation.View{fault}, got)
}
