//go:build !integration

package codenav

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	nav "github.com/n-r-w/subfleet/internal/usecase/codenav"
)

// A workspace limit affects references and package lookups but not a lexical definition.
func TestLocalDefinitionCompleteness(t *testing.T) {
	t.Parallel()
	// Arrange.
	const path = "/w/main.go"
	const source = "package p\nfunc f() {\ncurrent := 1\nuse(current)\n}"
	files := map[string]string{
		"/w/generated.go": strings.Repeat("x", maxFile+1),
		"/w/use.go":       "package p\nfunc use(int) {}",
	}
	q := query(t, path, source, 3, 5, false, files)
	e := New()
	// Act.
	local, err := e.Navigate(t.Context(), q)
	// Assert.
	require.NoError(t, err)
	require.False(t, local.Truncated)
	require.Equal(t, []nav.Location{hit(path, 2, 0, 7)}, local.Locations)

	// Act on references to the same binding.
	q.References = true
	refs, err := e.Navigate(t.Context(), q)
	// Assert.
	require.NoError(t, err)
	require.True(t, refs.Truncated)
	require.Equal(t, []nav.Location{hit(path, 3, 4, 7)}, refs.Locations)

	// Act on the package function.
	q.References = false
	q.Character = 1
	pkg, err := e.Navigate(t.Context(), q)
	// Assert.
	require.NoError(t, err)
	require.True(t, pkg.Truncated)
	require.Equal(t, []nav.Location{hit("/w/use.go", 1, 5, 3)}, pkg.Locations)
}
