//go:build !integration

package workbench

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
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
