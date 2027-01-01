//go:build !integration

package codenav

import (
	"context"
	"crypto/sha256"
	"io/fs"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	nav "github.com/n-r-w/subfleet/internal/usecase/codenav"
	navmocks "github.com/n-r-w/subfleet/internal/usecase/codenav/mocks"
)

// TestFileBudget counts physical documents, not import guesses or alternative routes.
func TestFileBudget(t *testing.T) {
	t.Parallel()
	// Arrange enough missing and aliased candidates to hide the final definition if charged.
	q := query(t, "/w/main.go", "package p\nvar _ = Value", 1, 8, false, nil)
	paths := make([]string, 0, maxFiles+1)
	for i := range maxFiles {
		paths = append(paths, "/w/"+strconv.Itoa(i)+".go")
	}
	const last = "/w/z.go"
	files := navmocks.NewMockFiles(gomock.NewController(t))
	q.Files = files
	files.EXPECT().Paths(gomock.Any()).Return(append(paths, last), false, nil)
	files.EXPECT().
		Read(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, path string) (nav.Snapshot, error) {
			if path == last {
				return nav.Snapshot{
					Path: last,
					Text: "package p\nconst Value=1",
				}, nil
			}
			if strings.HasPrefix(path, "/w/1") {
				return nav.Snapshot{}, fs.ErrNotExist
			}
			return nav.Snapshot{
				Path: "/w/other.go",
				Text: "package p",
			}, nil
		}).
		AnyTimes()
	// Act on the last candidate.
	got, err := New().Navigate(t.Context(), q)
	// Assert the lookup is complete.
	require.NoError(t, err)
	require.False(t, got.Truncated)
	require.Equal(t, []nav.Location{hit(last, 1, 6, 5)}, got.Locations)
}

// TestSourceBudget keeps the full preview range searchable and skips oversized inputs.
func TestSourceBudget(t *testing.T) {
	t.Parallel()
	// Arrange a definition exactly at the preview size boundary.
	const prefix = "package p\nconst Value=1\n//"
	const last = "/w/z.go"
	files := map[string]string{last: prefix + strings.Repeat("x", (2<<20)-len(prefix))}
	e := New()
	// Act on the boundary file alone.
	got, err := e.Navigate(t.Context(), query(t, "/w/main.go", "package p\nvar _ = Value", 1, 8, false, files))
	// Assert the file fits.
	require.NoError(t, err)
	require.False(t, got.Truncated)
	require.Equal(t, []nav.Location{hit(last, 1, 6, 5)}, got.Locations)
	// Arrange oversized candidates whose combined size exceeds the workspace budget.
	large := files[last] + "x"
	for i := range maxBytes / maxFile {
		files["/w/"+strconv.Itoa(i)+".go"] = large
	}
	// Act on the same definition.
	partial, err := e.Navigate(t.Context(), query(t, "/w/main.go", "package p\nvar _ = Value", 1, 8, false, files))
	// Assert skipped files signal incompleteness without exhausting the budget.
	require.NoError(t, err)
	require.True(t, partial.Truncated)
	require.Equal(t, got.Locations, partial.Locations)
}

// TestNameBudget rejects the final document if its occurrences would cross the request limit.
func TestNameBudget(t *testing.T) {
	t.Parallel()
	// Arrange cached summaries just filling the budget, plus an active identifier.
	e := New()
	const source = "package p"
	files := map[string]string{}
	words := make([]occurrence, 50000)
	for i := range 40 {
		path := "/w/" + strconv.Itoa(i) + ".go"
		files[path] = source
		doc := &document{
			root:    "/w",
			path:    path,
			lang:    golang,
			pkg:     "p",
			imports: nil,
			words:   words,
			defs:    nil,
			partial: false,
		}
		e.store(revision{
			root: "/w",
			path: path,
			hash: sha256.Sum256([]byte(source)),
		}, doc, len(source))
	}
	q := query(t, "/w/main.go", "package p\nvar _ = Value", 1, 8, false, files)
	// Act on the complete candidate list.
	got, err := e.Navigate(t.Context(), q)
	// Assert the final file cannot silently push the query past its limit.
	require.NoError(t, err)
	require.True(t, got.Truncated)
}

// TestRevisionRetention checks promotion and incremental eviction under each cache budget.
func TestRevisionRetention(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		count int // Revisions fitting exactly.
		size  int // Source bytes per revision.
		names int // Identifier occurrences per revision.
	}{{8192, 10, 1}, {32, 2 << 20, 1}, {80, 512 << 10, 50000}} {
		// Arrange equally weighted summaries with shared immutable word storage.
		e := New()
		words := make([]occurrence, tc.names)
		keys := make([]revision, tc.count+1)
		for i := range keys {
			keys[i].path = strconv.Itoa(i) + ".go"
		}
		for _, key := range keys[:tc.count] {
			doc := &document{
				root:    "",
				path:    key.path,
				lang:    golang,
				pkg:     "p",
				imports: nil,
				words:   words,
				defs:    nil,
				partial: false,
			}
			e.store(key, doc, tc.size)
		}
		// Act by refreshing the oldest revision before crossing the budget.
		first := e.cached(keys[0])
		e.store(keys[tc.count], first, tc.size)
		// Assert the second oldest alone was displaced.
		require.NotNil(t, first)
		require.Same(t, first, e.cached(keys[0]))
		require.Nil(t, e.cached(keys[1]))
		require.NotNil(t, e.cached(keys[2]))
		require.Same(t, first, e.cached(keys[tc.count]))
	}
}
