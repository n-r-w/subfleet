//go:build !integration

package projectgroup

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// TestListProjectGroups maps repository catalog counts and propagates storage errors without notifications.
func TestListProjectGroups(t *testing.T) {
	t.Parallel()
	// Arrange a repository returning one populated group and ungrouped workspace totals.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	live := NewMockLive(ctrl)
	svc := New(repo, live)
	ctx := t.Context()

	expectedGroup := projectgroup.Group{
		ID:          "grp_1",
		Name:        "Work",
		CreatedAtMs: 10,
		UpdatedAtMs: 20,
	}
	repo.EXPECT().ListGroups(ctx).Return(Catalog{
		Groups: []GroupRecord{{
			Group:        expectedGroup,
			ProjectNames: []string{"api", "web"},
		}},
		UngroupedCount:    1,
		TotalProjectCount: 3,
	}, nil)

	// Act by listing project groups.
	got, err := svc.ListProjectGroups(ctx)

	// Assert the catalog projection matches and no live notification occurred.
	require.NoError(t, err)
	require.Equal(t, web.ProjectGroupCatalog{
		Groups: []web.ProjectGroupSummary{{
			Group:        expectedGroup,
			ProjectNames: []string{"api", "web"},
		}},
		UngroupedCount:    1,
		TotalProjectCount: 3,
	}, got)

	// Arrange a storage failure on list.
	boom := errors.New("db unavailable")
	repo.EXPECT().ListGroups(ctx).Return(Catalog{}, boom)

	// Act by listing project groups when storage fails.
	_, err = svc.ListProjectGroups(ctx)

	// Assert the storage error is wrapped and preserved.
	require.ErrorIs(t, err, boom)
}

// TestCreateProjectGroup normalizes names, generates grp_ IDs, notifies on commit, and rejects invalid names.
func TestCreateProjectGroup(t *testing.T) {
	t.Parallel()
	// Arrange mocks for valid creation, invalid name rejection, and persistence failure.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	live := NewMockLive(ctrl)
	svc := New(repo, live)
	ctx := t.Context()

	// Act and assert invalid names are rejected without calling repo or live.
	_, err := svc.CreateProjectGroup(ctx, "   ")
	require.ErrorIs(t, err, projectgroup.ErrInvalidName)

	// Arrange a valid creation expecting normalized name and grp_<16 hex> ID.
	var createdID string
	repo.EXPECT().CreateGroup(ctx, gomock.Any()).DoAndReturn(
		func(_ any, in CreateGroupInput) (GroupRecord, error) {
			require.Equal(t, "Work Core", in.Name)
			require.True(t, strings.HasPrefix(in.ID, "grp_"))
			require.Len(t, in.ID, len("grp_")+16)
			createdID = in.ID
			return GroupRecord{
				Group: projectgroup.Group{
					ID:          in.ID,
					Name:        in.Name,
					CreatedAtMs: 1,
					UpdatedAtMs: 1,
				},
				ProjectNames: nil,
			}, nil
		},
	)
	live.EXPECT().NotifyWorkspaceChanged()

	// Act by creating the group with surrounding whitespace.
	got, err := svc.CreateProjectGroup(ctx, "  Work Core  ")

	// Assert returned summary carries the generated ID and trimmed name.
	require.NoError(t, err)
	require.Equal(t, createdID, got.Group.ID)
	require.Equal(t, "Work Core", got.Group.Name)

	// Arrange a duplicate persistence error without expecting a live notification.
	repo.EXPECT().CreateGroup(ctx, gomock.Any()).Return(GroupRecord{}, projectgroup.ErrDuplicateName)

	// Act by attempting to create a duplicate group name.
	_, err = svc.CreateProjectGroup(ctx, "Work Core")

	// Assert ErrDuplicateName is returned and live was not notified.
	require.ErrorIs(t, err, projectgroup.ErrDuplicateName)
}

// TestUpdateProjectGroup validates names before persistence and notifies only on committed rename.
func TestUpdateProjectGroup(t *testing.T) {
	t.Parallel()
	// Arrange mocks for invalid name, successful rename, and repository error.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	live := NewMockLive(ctrl)
	svc := New(repo, live)
	ctx := t.Context()

	// Act and assert invalid names fail before hitting storage.
	_, err := svc.UpdateProjectGroup(ctx, "grp_1", "")
	require.ErrorIs(t, err, projectgroup.ErrInvalidName)

	// Arrange successful rename.
	updated := projectgroup.Group{
		ID:          "grp_1",
		Name:        "Platform",
		CreatedAtMs: 1,
		UpdatedAtMs: 2,
	}
	repo.EXPECT().UpdateGroup(ctx, UpdateGroupInput{
		ID:   "grp_1",
		Name: "Platform",
	}).Return(GroupRecord{
		Group:        updated,
		ProjectNames: []string{"api"},
	}, nil)
	live.EXPECT().NotifyWorkspaceChanged()

	// Act by renaming the group with surrounding whitespace.
	got, err := svc.UpdateProjectGroup(ctx, "grp_1", "  Platform ")

	// Assert renamed group metadata and assigned project names are returned.
	require.NoError(t, err)
	require.Equal(t, updated, got.Group)
	require.Equal(t, []string{"api"}, got.ProjectNames)

	// Arrange a missing group error without expecting a live notification.
	repo.EXPECT().UpdateGroup(ctx, UpdateGroupInput{
		ID:   "grp_missing",
		Name: "Platform",
	}).Return(GroupRecord{}, projectgroup.ErrNotFound)

	// Act by renaming a missing group ID.
	_, err = svc.UpdateProjectGroup(ctx, "grp_missing", "Platform")

	// Assert ErrNotFound is returned and live was not notified.
	require.ErrorIs(t, err, projectgroup.ErrNotFound)
}

// TestDeleteProjectGroup returns cleared counts, notifies on commit, and suppresses notifications on error.
func TestDeleteProjectGroup(t *testing.T) {
	t.Parallel()
	// Arrange mocks for successful deletion and missing-group failure.
	ctrl := gomock.NewController(t)
	repo := NewMockRepository(ctrl)
	live := NewMockLive(ctrl)
	svc := New(repo, live)
	ctx := t.Context()

	repo.EXPECT().DeleteGroup(ctx, "grp_1").Return(DeleteOutput{
		DeletedID:    "grp_1",
		ClearedCount: 3,
	}, nil)
	live.EXPECT().NotifyWorkspaceChanged()

	// Act by deleting an existing group.
	got, err := svc.DeleteProjectGroup(ctx, "grp_1")

	// Assert cleared count and deleted ID are returned.
	require.NoError(t, err)
	require.Equal(t, web.DeleteProjectGroupResult{
		DeletedID:    "grp_1",
		ClearedCount: 3,
	}, got)

	// Arrange a missing group deletion without expecting a live notification.
	repo.EXPECT().DeleteGroup(ctx, "grp_missing").Return(DeleteOutput{}, projectgroup.ErrNotFound)

	// Act by deleting a missing group ID.
	_, err = svc.DeleteProjectGroup(ctx, "grp_missing")

	// Assert ErrNotFound is returned and live was not notified.
	require.ErrorIs(t, err, projectgroup.ErrNotFound)
}
