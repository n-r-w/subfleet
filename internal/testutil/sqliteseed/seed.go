//go:build integration

// Package sqliteseed prepares isolated integration test databases without rerunning migrations in each fixture.
package sqliteseed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/memorydb"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// Create migrates both daemon stores and closes them before the seed can be copied.
func Create(ctx context.Context, dir string) error {
	db, err := sqlite.New(ctx, dir)
	if err != nil {
		return err
	}
	if closeErr := db.Close(); closeErr != nil {
		return closeErr
	}
	index := memorydb.New(ctx, dir)
	return errors.Join(index.StorageError(), index.Close())
}

// Copy gives the caller private state without replacing an existing database.
func Copy(dst, seed string) error {
	const stateDirMode = 0o700
	if err := os.MkdirAll(dst, stateDirMode); err != nil {
		return err
	}
	return os.CopyFS(dst, os.DirFS(seed))
}

// Shared lazily creates a seed that belongs to the test process, not to an individual test.
type Shared struct {
	// once protects initialization from parallel tests.
	once sync.Once
	// dir is removed only after the package's tests finish.
	dir string
	// err records any initialization failure for all callers.
	err error
}

// Copy initializes the shared seed on first use and then copies it to private state.
func (s *Shared) Copy(t testing.TB, dst string) {
	t.Helper()
	s.once.Do(func() {
		s.dir, s.err = os.MkdirTemp("", "subfleet-sqlite-seed-*")
		if s.err == nil {
			s.err = Create(t.Context(), s.dir)
		}
	})
	require.NoError(t, s.err)
	require.NoError(t, Copy(dst, s.dir))
}

// Run cleans up the seed after all tests and parallel subtests finish.
func (s *Shared) Run(m *testing.M) int {
	code := m.Run()
	if err := os.RemoveAll(s.dir); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "remove SQLite test seed: %v\n", err)
		return 1
	}
	return code
}
