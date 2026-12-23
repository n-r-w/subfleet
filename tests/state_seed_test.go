//go:build integration

package tests

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// TestRuntimeCaseStateSeed checks that cases start with isolated, usable SQLite state before launching a daemon.
func TestRuntimeCaseStateSeed(t *testing.T) {
	t.Parallel()
	// Arrange two new cases from the same suite setup.
	factory := suite{}
	seed, err := factory.SetupSuite(t)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, factory.TeardownSuite(t, seed)) })
	first := factory.NewCaseHarness(t, seed)
	second := factory.NewCaseHarness(t, seed)

	// Act by changing the first case's migrated database before either daemon starts.
	ctx := t.Context()
	_, err = first.daemon.ExecSQLite(ctx, harness.SQLiteExec{
		SQL:  "CREATE TABLE fixture_probe AS SELECT id FROM sessions",
		Args: nil,
	})
	require.NoError(t, err)

	// Assert the other case has the migrated table but not the first case's change.
	got, err := second.daemon.ReadSQLite(ctx, struct {
		SQL string `json:"sql"`
	}{SQL: "SELECT name FROM sqlite_schema WHERE name IN ('sessions', 'fixture_probe') ORDER BY name"})
	require.NoError(t, err)
	require.Equal(t, map[string]any{"values": []any{"sessions"}}, got)
}
