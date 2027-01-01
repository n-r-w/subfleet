//go:build !integration

package lifecycle

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// TestArchiveProject preserves live conflicts and aborts a failed release without committing archive.
func TestArchiveProject(t *testing.T) {
	t.Parallel()
	// Arrange an active project and a drain failure after confirming the stop.
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	execution := NewMockExecution(ctrl)
	live := NewMockLive(ctrl)
	svc := New(store, execution, live, nil, nil, nil, NewMockTerminals(ctrl))
	ctx := t.Context()
	selection := Selection{
		Task:             "",
		Project:          "p_fixture",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}
	conflict := ActiveWorkError{
		RunningChats:           1,
		ActiveSubagents:        2,
		ExternalActiveSessions: 1,
	}
	admitted := Admission{
		ProjectKey:          mo.None[string](),
		DeleteProjectRecord: false,
		IDs:                 []string{"orch-1"},
		Members:             []branch.Node{{}},
		Groups:              projectgroup.Filter{},
	}
	failed := errors.New("handle close failed")
	rollbackFailure := errors.New("injected rollback failure")
	rejection := errors.Join(conflict, rollbackFailure)
	gomock.InOrder(
		store.EXPECT().Admit(ctx, AdmissionQuery{
			Selection:    selection,
			Filter:       FilterActive,
			Stop:         false,
			RequireEmpty: false,
		}, gomock.Any()).Return(Admission{}, rejection),
		store.EXPECT().Admit(ctx, AdmissionQuery{
			Selection:    selection,
			Filter:       FilterActive,
			Stop:         true,
			RequireEmpty: false,
		}, gomock.Any()).Return(admitted, nil),
		execution.EXPECT().ReleaseTasks(gomock.Any(), admitted.Members).Return(failed),
		store.EXPECT().Abort(gomock.Any(), admitted).Return(nil),
	)
	// Act without and then with stop confirmation.
	_, first := svc.ArchiveProject(ctx, selection.Project, false)
	ids, err := svc.ArchiveProject(ctx, selection.Project, true)
	// Assert the current counts and original release error reach the caller, without a commit or notification.
	require.ErrorIs(t, first, web.ActiveWorkConflictError(conflict))
	require.ErrorIs(t, first, rollbackFailure)
	require.Equal(t, rejection.Error(), first.Error())
	require.ErrorIs(t, err, failed)
	require.Empty(t, ids)
}

// TestRestoreProject notifies only for roots actually restored from an earlier batch.
func TestRestoreProject(t *testing.T) {
	t.Parallel()
	// Arrange an exact batch where only one root is still archived.
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	live := NewMockLive(ctrl)
	svc := New(store, NewMockExecution(ctrl), live, nil, nil, nil, nil)
	ctx := t.Context()
	batch := mo.Some([]string{"orch-1", "orch-2"})
	selection := Selection{
		Task:             "",
		Project:          "p_fixture",
		RestoringIDs:     batch,
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}
	changed := []string{"orch-2"}
	gomock.InOrder(
		store.EXPECT().Restore(ctx, selection).Return(changed, nil),
		live.EXPECT().NotifyTasksChanged(changed),
	)
	// Act
	ids, err := svc.RestoreProject(ctx, selection.Project, batch)
	// Assert
	require.NoError(t, err)
	require.Equal(t, changed, ids)
}
