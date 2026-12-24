//go:build !integration

package workbench

import (
	"errors"
	"fmt"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// TestDirectoryErrors identifies correctable inputs without reclassifying infrastructure failures.
func TestDirectoryErrors(t *testing.T) {
	t.Parallel()
	// Arrange a path rejection and an unrelated failure.
	dirs := NewMockDirectories(gomock.NewController(t))
	svc := New(nil, dirs, nil, nil, nil, nil)
	denied := fmt.Errorf("%w: permission denied", ErrInvalidDirectory)
	failure := errors.New("read failure")
	dirs.EXPECT().ListDirectories(t.Context(), "/private", true).Return(DirectoryListing{}, denied)
	dirs.EXPECT().ListDirectories(t.Context(), "", false).Return(DirectoryListing{}, failure)

	// Act on an unreadable directory.
	_, err := svc.ListDirectories(t.Context(), "/private", true, false)
	// Assert the rejection retains the cause and identifies the field.
	var rejection web.CommandError
	require.ErrorAs(t, err, &rejection)
	require.ErrorIs(t, err, denied)
	require.Equal(t, "path", rejection.Field)
	require.False(t, rejection.Conflict)

	// Act on an unexpected failure.
	_, err = svc.ListDirectories(t.Context(), "", false, false)
	// Assert this is not a validation error.
	require.ErrorIs(t, err, failure)
	require.NotErrorAs(t, err, &rejection)
}

// TestDirectoryProjectBadges uses one enclosing Git lookup for ordinary directories.
func TestDirectoryProjectBadges(t *testing.T) {
	t.Parallel()
	// Arrange a repository containing an ordinary child, a nested repo and links to plain and linked checkout directories.
	ctrl := gomock.NewController(t)
	dirs := NewMockDirectories(ctrl)
	workspaces := NewMockWorkspaces(ctrl)
	svc := New(nil, dirs, nil, nil, nil, workspaces)
	listing := DirectoryListing{
		Path:       "/repo",
		HomePath:   "",
		ParentPath: mo.Some("/"),
		IsRoot:     false,
		Entries: []DirectoryEntry{
			{Name: "child", Path: "/repo/child", IsGit: false},
			{Name: "nested", Path: "/repo/nested", IsGit: true},
			{Name: "alias", Path: "/repo/alias", IsGit: false},
			{Name: "linked", Path: "/repo/linked", IsGit: false},
			{Name: "linked-again", Path: "/repo/linked-again", IsGit: false},
			{Name: "unregistered", Path: "/repo/unregistered", IsGit: false},
		},
	}
	dirs.EXPECT().ListDirectories(t.Context(), "/repo", false).Return(listing, nil)
	workspaces.EXPECT().ExplicitProjectKeys(t.Context()).Return(map[string]struct{}{
		projectid.Key("/repo/.git", ""): {}, projectid.Key("", "/plain"): {},
	}, nil)
	dirs.EXPECT().ResolveWorkingDirectory("/repo").Return("/repo", nil).MaxTimes(1)
	dirs.EXPECT().ResolveGitCommonDir(t.Context(), "/repo").Return(mo.Some("/repo/.git"), nil).Times(1)
	dirs.EXPECT().ResolveWorkingDirectory("/repo/child").Return("/repo/child", nil)
	dirs.EXPECT().ResolveWorkingDirectory("/repo/nested").Return("/repo/nested", nil)
	dirs.EXPECT().ResolveGitCommonDir(t.Context(), "/repo/nested").Return(mo.Some("/repo/nested/.git"), nil)
	dirs.EXPECT().ResolveWorkingDirectory("/repo/alias").Return("/plain", nil)
	dirs.EXPECT().ResolveWorkingDirectory("/repo/linked").Return("/linked/subdir", nil)
	dirs.EXPECT().ResolveWorkingDirectory("/repo/linked-again").Return("/linked/subdir", nil)
	dirs.EXPECT().ResolveWorkingDirectory("/repo/unregistered").Return("/unregistered/subdir", nil)
	dirs.EXPECT().ResolveGitCommonDir(t.Context(), "/linked/subdir").Return(mo.Some("/repo/.git"), nil).Times(1)
	dirs.EXPECT().ResolveGitCommonDir(t.Context(), "/unregistered/subdir").Return(mo.None[string](), nil).Times(1)

	// Act on a browse request with project checks enabled.
	result, err := svc.ListDirectories(t.Context(), "/repo", false, true)

	// Assert ordinary children inherit the parent while escaping links use their targets' identities.
	require.NoError(t, err)
	require.Len(t, result.Entries, 6)
	require.True(t, result.Entries[0].AlreadyAdded)
	require.False(t, result.Entries[1].AlreadyAdded)
	require.True(t, result.Entries[2].AlreadyAdded)
	require.True(t, result.Entries[3].AlreadyAdded)
	require.True(t, result.Entries[4].AlreadyAdded)
	require.False(t, result.Entries[5].AlreadyAdded)
}
