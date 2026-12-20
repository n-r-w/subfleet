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
)

// TestDeleteTask publishes cleanup only once the store commits the exact deleted IDs.
func TestDeleteTask(t *testing.T) {
	t.Parallel()
	// Arrange a task with a delegated session and workflow run.
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	execution := NewMockExecution(ctrl)
	live := NewMockLive(ctrl)
	files := NewMockFiles(ctrl)
	workflows := NewMockWorkflows(ctrl)
	svc := New(store, execution, live, files, workflows)
	admitted := Admission{
		IDs:     []string{"orch-1"},
		Members: nil,
	}
	deleted := Deleted{
		TaskIDs:    admitted.IDs,
		SessionIDs: []string{"sf-1"},
		RunIDs:     []string{"run-1"},
	}
	selection := Selection{
		Task:         "orch-1",
		Project:      "",
		RestoringIDs: mo.None[[]string](),
	}
	gomock.InOrder(
		store.EXPECT().AdmitDelete(t.Context(), selection, false, false).Return(admitted, nil),
		execution.EXPECT().ReleaseTasks(gomock.Any(), admitted.Members).Return(nil),
		store.EXPECT().FinalizeDelete(gomock.Any(), admitted, false).Return(deleted, nil),
		execution.EXPECT().EvictDeleted(deleted.SessionIDs),
		files.EXPECT().RevokeOrigins(deleted.TaskIDs, deleted.SessionIDs),
		workflows.EXPECT().ForgetDeleted(deleted.SessionIDs, deleted.RunIDs),
		live.EXPECT().ForgetTasks(deleted.TaskIDs, deleted.SessionIDs),
	)

	// Act by deleting the task without permission to interrupt active work.
	ids, err := svc.DeleteTask(t.Context(), "orch-1", false)

	// Assert the response contains the committed root only.
	require.NoError(t, err)
	require.Equal(t, deleted.TaskIDs, ids)
}

// TestDeleteBatchScope checks both project selections and a fleet-wide archived-only no-op.
func TestDeleteBatchScope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, project, scope string
		archivedOnly         bool
	}{
		{name: "all", project: "p_fixture", scope: deleteAll, archivedOnly: false},
		{name: "archived project", project: "p_fixture", scope: deleteArchived, archivedOnly: true},
		{name: "empty archive", project: "", scope: "", archivedOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a selection with no eligible roots by the time the transaction commits.
			ctx := t.Context()
			ctrl := gomock.NewController(t)
			store, execution := NewMockStore(ctrl), NewMockExecution(ctrl)
			svc := New(store, execution, NewMockLive(ctrl), NewMockFiles(ctrl), NewMockWorkflows(ctrl))
			selection := Selection{
				Task:         "",
				Project:      tc.project,
				RestoringIDs: mo.None[[]string](),
			}
			gomock.InOrder(
				store.EXPECT().AdmitDelete(ctx, selection, tc.archivedOnly, false).Return(Admission{}, nil),
				execution.EXPECT().ReleaseTasks(gomock.Any(), nil).Return(nil),
				store.EXPECT().FinalizeDelete(gomock.Any(), Admission{}, tc.archivedOnly).Return(Deleted{}, nil),
			)

			// Act by requesting only the intended batch.
			var ids []string
			var err error
			if tc.project == "" {
				ids, err = svc.EmptyArchive(ctx)
			} else {
				ids, err = svc.DeleteProject(ctx, tc.project, tc.scope, false)
			}

			// Assert an empty successful result without post-commit notifications.
			require.NoError(t, err)
			require.Empty(t, ids)
		})
	}
}

// TestDeleteActiveTaskDoesNotCommitWhenReleaseFails keeps recovery data on a failed confirmed stop.
func TestDeleteActiveTaskDoesNotCommitWhenReleaseFails(t *testing.T) {
	t.Parallel()
	// Arrange an active task requiring confirmation and an original driver release failure.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	store, execution := NewMockStore(ctrl), NewMockExecution(ctrl)
	svc := New(store, execution, NewMockLive(ctrl), NewMockFiles(ctrl), NewMockWorkflows(ctrl))
	selection := Selection{
		Task:         "orch-1",
		Project:      "",
		RestoringIDs: mo.None[[]string](),
	}
	conflict := web.ActiveWorkConflictError{
		RunningChats:           1,
		ActiveSubagents:        1,
		ExternalActiveSessions: 0,
	}
	admitted := Admission{
		IDs:     []string{"orch-1"},
		Members: []branch.Node{{}},
	}
	cause := errors.New("handle could not close")
	gomock.InOrder(
		store.EXPECT().AdmitDelete(ctx, selection, false, false).Return(Admission{}, conflict),
		store.EXPECT().AdmitDelete(ctx, selection, false, true).Return(admitted, nil),
		execution.EXPECT().ReleaseTasks(gomock.Any(), admitted.Members).Return(cause),
		store.EXPECT().Abort(gomock.Any(), admitted).Return(nil),
	)

	// Act first without consent and then with explicit stop confirmation.
	_, withoutConsent := svc.DeleteTask(ctx, selection.Task, false)
	ids, err := svc.DeleteTask(ctx, selection.Task, true)

	// Assert the active counts and original release error are preserved, without commit or cleanup.
	require.ErrorIs(t, withoutConsent, conflict)
	require.ErrorIs(t, err, cause)
	require.Empty(t, ids)
}
