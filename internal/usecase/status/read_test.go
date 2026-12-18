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

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestMisplacedOwnerToken checks the lookup uses the original ID and preserves it in the diagnostic.
func TestMisplacedOwnerToken(t *testing.T) {
	t.Parallel()
	// Arrange an authenticated owner that confuses its owner token with an ID.
	credential := "sfo_" + strings.Repeat("a", 64)
	ctrl := gomock.NewController(t)
	repo := NewMockSessionReader(ctrl)
	live := NewMockLiveObserver(ctrl)
	svc := New(repo, live, nil, time.Now)
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", credential).Return(nil, nil)

	// Act by looking up the misplaced credential.
	_, err := svc.Status(t.Context(), "owner", credential)

	// Assert the rejection uses UnknownSession and retains the complete identifier for the operator.
	require.Error(t, err)
	require.Equal(t, state.UnknownSession.WithCause(errors.Unwrap(err)), err)
	require.ErrorContains(t, err, credential)
}

// TestStatusOverlaysLiveFault checks that Status overlays a live write fault even on settled turns.
func TestStatusOverlaysLiveFault(t *testing.T) {
	t.Parallel()
	// Arrange a committed settled view and a live write fault for the same session.
	ctrl := gomock.NewController(t)
	repo := NewMockSessionReader(ctrl)
	live := NewMockLiveObserver(ctrl)
	svc := New(repo, live, nil, time.Now)
	view := state.View{
		ID:          "sf-7",
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "test",
		Status:      state.Idle,
		Revision:    7,
		LastSeq:     7,
		HasRuntime:  false,
		Outcome:     mo.Some(state.Completed),
		Response:    mo.Some("done"),
		Failure:     mo.None[state.FailureError](),
	}
	fault := view
	view.LastSeq++ // History advanced independently after the write fault.
	fault.Status = state.Error
	fault.Failure = mo.Some(state.FailureError{
		Code:           "storage_write_failed",
		Cause:          errors.New("exit write failed"),
		Uncertain:      false,
		MayHaveEffects: false,
	})
	repo.EXPECT().ReadSessions(gomock.Any(), "owner", "sf-1").Return([]state.View{view}, nil)
	live.EXPECT().WriteFault("sf-7").Return(fault, true)

	// Act by querying status for the session.
	got, err := svc.Status(t.Context(), "owner", "sf-1")

	// Assert the live fault replaces the committed view.
	require.NoError(t, err)
	fault.LastSeq = view.LastSeq
	require.Equal(t, []state.View{fault}, got)
}
