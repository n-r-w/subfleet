//go:build integration

package execution

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/testutil/sqliteseed"
)

// stateSeed is shared by the internal and external repository tests.
var stateSeed sqliteseed.Shared

// TestMain keeps the seed alive until both test packages finish.
func TestMain(m *testing.M) { os.Exit(stateSeed.Run(m)) }

// OpenSeededTestDB opens a private copy for a non-migration repository test.
func OpenSeededTestDB(t testing.TB, dir string) *sqlite.Service {
	t.Helper()
	stateSeed.Copy(t, dir)
	db, err := sqlite.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}
