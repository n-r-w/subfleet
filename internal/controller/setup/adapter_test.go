//go:build !integration

package setup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestRegistrySetup verifies adapter lookup and setup dispatch.
func TestRegistrySetup(t *testing.T) {
	t.Parallel()

	// Arrange mockgen adapters covering success, error, and unknown client paths.
	ctrl := gomock.NewController(t)
	okAdapter := NewMockAdapter(ctrl)
	okAdapter.EXPECT().Name().Return("alpha").AnyTimes()
	okAdapter.EXPECT().
		Setup(gomock.Any(), Options{}, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ Options, out io.Writer) error {
			_, _ = io.WriteString(out, "ok\n")
			return nil
		})

	errAdapter := NewMockAdapter(ctrl)
	errAdapter.EXPECT().Name().Return("beta").AnyTimes()
	errAdapter.EXPECT().
		Setup(gomock.Any(), Options{}, gomock.Any()).
		Return(errors.New("boom"))

	reg := NewRegistry(errAdapter, okAdapter)

	// Assert sorted adapter names and case-insensitive lookup.
	require.Equal(t, []string{"alpha", "beta"}, reg.Names())
	_, found := reg.Lookup("ALPHA")
	require.True(t, found)

	// Act & Assert setup dispatch succeeds for registered adapter and fails for unknown or failing client.
	var setupOut bytes.Buffer
	require.NoError(t, reg.RunSetup(t.Context(), "alpha", Options{}, &setupOut))
	require.Equal(t, "ok\n", setupOut.String())
	require.Error(t, reg.RunSetup(t.Context(), "unknown", Options{}, &setupOut))
	require.Error(t, reg.RunSetup(t.Context(), "beta", Options{}, &setupOut))
}
