//go:build !integration

package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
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
	memory := NewMockMemoryPurger(ctrl)
	drafts := NewMockMemoryPurger(ctrl)
	terminals := NewMockTerminals(ctrl)
	svc := New(store, execution, live, files, workflows, []MemoryPurger{memory, drafts}, terminals)
	admitted := Admission{
		IDs:                 []string{"orch-1"},
		Members:             nil,
		ProjectKey:          mo.None[string](),
		DeleteProjectRecord: false,
		Groups:              projectgroup.Filter{},
	}
	deleted := Deleted{
		TaskIDs:             admitted.IDs,
		SessionIDs:          []string{"sf-1"},
		RunIDs:              []string{"run-1"},
		ProjectDeleted:      mo.None[string](),
		OrphanedDirectories: []string{"/orphan"},
	}
	selection := Selection{
		Task:             "orch-1",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}
	gomock.InOrder(
		store.EXPECT().Admit(t.Context(), AdmissionQuery{
			Selection:    selection,
			Filter:       FilterAll,
			Stop:         false,
			RequireEmpty: false,
		}, gomock.Any()).Return(admitted, nil),
		execution.EXPECT().ReleaseTasks(gomock.Any(), admitted.Members).Return(nil),
		store.EXPECT().FinalizeDelete(gomock.Any(), admitted, false, gomock.Any()).Return(deleted, nil),
		memory.EXPECT().PurgeTasks(context.WithoutCancel(t.Context()), deleted.TaskIDs),
		drafts.EXPECT().PurgeTasks(context.WithoutCancel(t.Context()), deleted.TaskIDs),
		execution.EXPECT().EvictDeleted(deleted.SessionIDs),
		files.EXPECT().RevokeOrigins(deleted.TaskIDs, deleted.SessionIDs),
		workflows.EXPECT().ForgetDeleted(deleted.SessionIDs, deleted.RunIDs),
		terminals.EXPECT().CloseDirectories(context.WithoutCancel(t.Context()), deleted.OrphanedDirectories),
		live.EXPECT().ForgetTasks(deleted.TaskIDs, deleted.SessionIDs),
		live.EXPECT().NotifyOwnerRemoved(web.MonitorRemoved{
			Kind:       web.MonitorRemovedTask,
			ProjectKey: "",
			WorktreeID: "",
			TaskID:     "orch-1",
			SessionID:  "",
		}),
		live.EXPECT().NotifyOwnerRemoved(web.MonitorRemoved{
			Kind:       web.MonitorRemovedMember,
			ProjectKey: "",
			WorktreeID: "",
			TaskID:     "",
			SessionID:  "sf-1",
		}),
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
		name, project string
		archivedOnly  bool
	}{
		{name: "all", project: "p_fixture", archivedOnly: false},
		{name: "archived project", project: "p_fixture", archivedOnly: true},
		{name: "empty archive", project: "", archivedOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a selection with no eligible roots by the time the transaction commits.
			ctx := t.Context()
			ctrl := gomock.NewController(t)
			store, execution := NewMockStore(ctrl), NewMockExecution(ctrl)
			live := NewMockLive(ctrl)
			terminals := NewMockTerminals(ctrl)
			files := NewMockFiles(ctrl)
			svc := New(store, execution, live, files, NewMockWorkflows(ctrl), nil, terminals)
			selection := Selection{
				Task:             "",
				Project:          tc.project,
				RestoringIDs:     mo.None[[]string](),
				Groups:           projectgroup.Filter{},
				ScopeFingerprint: mo.None[string](),
			}
			deleted := Deleted{
				TaskIDs:             nil,
				SessionIDs:          nil,
				RunIDs:              nil,
				ProjectDeleted:      mo.TupleToOption(tc.project, !tc.archivedOnly),
				OrphanedDirectories: nil,
			}
			if deleted.ProjectDeleted.IsSome() {
				deleted.OrphanedDirectories = []string{"/project"}
			}
			gomock.InOrder(
				store.EXPECT().
					Admit(ctx, AdmissionQuery{
						Selection:    selection,
						Filter:       map[bool]Filter{true: FilterArchived, false: FilterAll}[tc.archivedOnly],
						Stop:         false,
						RequireEmpty: !tc.archivedOnly,
					}, gomock.Any()).
					Return(Admission{}, nil),
				execution.EXPECT().ReleaseTasks(gomock.Any(), nil).Return(nil),
				store.EXPECT().
					FinalizeDelete(gomock.Any(), Admission{}, tc.archivedOnly, gomock.Any()).
					Return(deleted, nil),
			)
			if deleted.ProjectDeleted.IsSome() {
				gomock.InOrder(
					files.EXPECT().RevokeProject(tc.project),
					terminals.EXPECT().CloseDirectories(context.WithoutCancel(ctx), deleted.OrphanedDirectories),
					live.EXPECT().NotifyOwnerRemoved(web.MonitorRemoved{
						Kind:       web.MonitorRemovedProject,
						ProjectKey: tc.project,
						WorktreeID: "",
						TaskID:     "",
						SessionID:  "",
					}),
					live.EXPECT().NotifyWorkspaceChanged(),
				)
			}

			// Act by requesting only the intended batch.
			var ids []string
			var err error
			if tc.project == "" {
				ids, err = svc.EmptyArchive(ctx, projectgroup.Filter{}, mo.None[string]())
			} else {
				result, deleteErr := svc.DeleteProject(ctx, tc.project, tc.archivedOnly, false, !tc.archivedOnly)
				ids, err = result.TaskIDs, deleteErr
				require.Equal(t, !tc.archivedOnly, result.Deleted)
			}

			// Assert an empty successful result; only registry deletion notifies workspace listeners.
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
	svc := New(
		store,
		execution,
		NewMockLive(ctrl),
		NewMockFiles(ctrl),
		NewMockWorkflows(ctrl),
		nil,
		NewMockTerminals(ctrl),
	)
	selection := Selection{
		Task:             "orch-1",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}
	conflict := ActiveWorkError{
		RunningChats:           1,
		ActiveSubagents:        1,
		ExternalActiveSessions: 0,
	}
	admitted := Admission{
		IDs:                 []string{"orch-1"},
		Members:             []branch.Node{{}},
		ProjectKey:          mo.None[string](),
		DeleteProjectRecord: false,
		Groups:              projectgroup.Filter{},
	}
	cause := errors.New("handle could not close")
	gomock.InOrder(
		store.EXPECT().Admit(ctx, AdmissionQuery{
			Selection:    selection,
			Filter:       FilterAll,
			Stop:         false,
			RequireEmpty: false,
		}, gomock.Any()).Return(Admission{}, conflict),
		store.EXPECT().Admit(ctx, AdmissionQuery{
			Selection:    selection,
			Filter:       FilterAll,
			Stop:         true,
			RequireEmpty: false,
		}, gomock.Any()).Return(admitted, nil),
		execution.EXPECT().ReleaseTasks(gomock.Any(), admitted.Members).Return(cause),
		store.EXPECT().Abort(gomock.Any(), admitted).Return(nil),
	)

	// Act first without consent and then with explicit stop confirmation.
	_, withoutConsent := svc.DeleteTask(ctx, selection.Task, false)
	ids, err := svc.DeleteTask(ctx, selection.Task, true)

	// Assert the active counts and original release error are preserved, without commit or cleanup.
	require.ErrorIs(t, withoutConsent, web.ActiveWorkConflictError(conflict))
	require.ErrorIs(t, err, cause)
	require.Empty(t, ids)
}

// TestEmptyArchiveScopeDriftMapsToWebConflict forwards group/fingerprint filters
// and classifies scope drift for HTTP 409.
func TestEmptyArchiveScopeDriftMapsToWebConflict(t *testing.T) {
	t.Parallel()
	// Arrange a scoped EmptyArchive admission rejected because archive membership drifted.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	svc := New(store, NewMockExecution(ctrl), NewMockLive(ctrl), NewMockFiles(ctrl), NewMockWorkflows(ctrl), nil, nil)
	groups := projectgroup.Filter{
		GroupIDs:         []string{"grp_work"},
		IncludeUngrouped: false,
	}
	fp := mo.Some("fp-stale")
	store.EXPECT().Admit(ctx, AdmissionQuery{
		Selection: Selection{
			Task:             "",
			Project:          "",
			RestoringIDs:     mo.None[[]string](),
			Groups:           groups,
			ScopeFingerprint: fp,
		},
		Filter:       FilterArchived,
		Stop:         false,
		RequireEmpty: false,
	}, gomock.Any()).Return(Admission{}, ErrArchiveScopeChanged)

	// Act by calling EmptyArchive with the stale fingerprint.
	ids, err := svc.EmptyArchive(ctx, groups, fp)

	// Assert both the store cause and Web conflict classification are preserved.
	require.Empty(t, ids)
	require.ErrorIs(t, err, ErrArchiveScopeChanged)
	require.ErrorIs(t, err, web.ErrArchiveScopeChanged)
}
