//go:build integration

package pi

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
	piuc "github.com/n-r-w/subfleet/internal/usecase/setup/pi"
)

// TestPlanMCPInstallAndUninstall verifies mcp.json planning, key preservation, idempotency, and error handling.
func TestPlanMCPInstallAndUninstall(t *testing.T) {
	t.Parallel()

	store := NewStore("")
	spec := piuc.MCPServerSpec{
		ServerKey:      "subfleet",
		Command:        "/usr/local/bin/subfleet",
		Args:           []string{"mcp", "--managed-by-hooks"},
		Exposure:       "direct",
		ToolExposure:   map[string]string{"memory_*": "deferred"},
		TimeoutSeconds: 3600,
	}

	t.Run("create new mcp.json and verify idempotent re-run", func(t *testing.T) {
		t.Parallel()

		// Arrange non-existent mcp.json path.
		path := filepath.Join(t.TempDir(), "mcp.json")

		// Act: plan install for missing file.
		plan, err := store.PlanMCPInstall(path, spec)
		require.NoError(t, err)

		// Assert create action with expected mcpServers.subfleet fields.
		require.Equal(t, setupuc.ActionCreate, plan.Action)
		var parsed struct {
			MCPServers map[string]mcpServerEntry `json:"mcpServers"`
		}
		require.NoError(t, json.Unmarshal(plan.Content, &parsed))
		entry, ok := parsed.MCPServers["subfleet"]
		require.True(t, ok)
		require.Equal(t, spec.Command, entry.Command)
		require.Equal(t, "direct", entry.Exposure)
		require.Equal(t, map[string]string{"memory_*": "deferred"}, entry.ToolExposure)
		require.Equal(t, 3600, entry.TimeoutSeconds)

		// Arrange: write planned file to disk and plan again.
		require.NoError(t, os.WriteFile(path, plan.Content, 0o600))
		plan2, err := store.PlanMCPInstall(path, spec)
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUnchanged, plan2.Action)
	})

	t.Run("preserve schema, top-level keys, and other mcpServers on install and uninstall", func(t *testing.T) {
		t.Parallel()

		// Arrange existing mcp.json with $schema, extra top-level key, and another server.
		path := filepath.Join(t.TempDir(), "mcp.json")
		initial := `{
  "$schema": "https://example.com/mcp.schema.json",
  "customKey": true,
  "mcpServers": {
    "other": {
      "command": "/usr/bin/other",
      "args": ["serve"]
    }
  }
}
`
		require.NoError(t, os.WriteFile(path, []byte(initial), 0o600))

		// Act: plan install and write result.
		installPlan, err := store.PlanMCPInstall(path, spec)
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUpdate, installPlan.Action)
		require.NoError(t, os.WriteFile(path, installPlan.Content, 0o600))

		// Assert existing keys preserved alongside subfleet.
		var installed map[string]any
		require.NoError(t, json.Unmarshal(installPlan.Content, &installed))
		require.Equal(t, "https://example.com/mcp.schema.json", installed["$schema"])
		require.Equal(t, true, installed["customKey"])
		servers := installed["mcpServers"].(map[string]any)
		require.Contains(t, servers, "other")
		require.Contains(t, servers, "subfleet")

		// Act: plan uninstall and write result.
		uninstallPlan, err := store.PlanMCPUninstall(path, "subfleet")
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUpdate, uninstallPlan.Action)
		require.NoError(t, os.WriteFile(path, uninstallPlan.Content, 0o600))

		// Assert only subfleet was removed and repeated uninstall is unchanged.
		var afterUninstall map[string]any
		require.NoError(t, json.Unmarshal(uninstallPlan.Content, &afterUninstall))
		require.Equal(t, "https://example.com/mcp.schema.json", afterUninstall["$schema"])
		require.Equal(t, true, afterUninstall["customKey"])
		afterServers := afterUninstall["mcpServers"].(map[string]any)
		require.Contains(t, afterServers, "other")
		require.NotContains(t, afterServers, "subfleet")

		repeatPlan, err := store.PlanMCPUninstall(path, "subfleet")
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUnchanged, repeatPlan.Action)
	})

	t.Run("uninstall on missing file or missing mcpServers returns unchanged", func(t *testing.T) {
		t.Parallel()

		// Act & Assert missing file returns unchanged.
		missingPath := filepath.Join(t.TempDir(), "missing.json")
		plan, err := store.PlanMCPUninstall(missingPath, "subfleet")
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUnchanged, plan.Action)

		// Act & Assert file without mcpServers returns unchanged.
		noServersPath := filepath.Join(t.TempDir(), "no-servers.json")
		require.NoError(t, os.WriteFile(noServersPath, []byte(`{"$schema":"x"}`), 0o600))
		plan, err = store.PlanMCPUninstall(noServersPath, "subfleet")
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUnchanged, plan.Action)
	})

	t.Run("rejects malformed JSON, null root, non-object root, and null or non-object mcpServers", func(t *testing.T) {
		t.Parallel()

		// Arrange malformed, null, and non-object JSON files.
		cases := []struct {
			name string
			body string
		}{
			{name: "malformed", body: `{invalid`},
			{name: "null root", body: `null`},
			{name: "array root", body: `[]`},
			{name: "null mcpServers", body: `{"mcpServers":null}`},
			{name: "array mcpServers", body: `{"mcpServers":[]}`},
		}

		// Act & Assert both install and uninstall reject each invalid file.
		for _, tc := range cases {
			path := filepath.Join(t.TempDir(), tc.name+".json")
			require.NoError(t, os.WriteFile(path, []byte(tc.body), 0o600))

			_, installErr := store.PlanMCPInstall(path, spec)
			require.Error(t, installErr, "install case %s", tc.name)

			_, uninstallErr := store.PlanMCPUninstall(path, "subfleet")
			require.Error(t, uninstallErr, "uninstall case %s", tc.name)
		}
	})
}

// TestInspectFile verifies absent, regular, and symlink detection using os.Lstat.
func TestInspectFile(t *testing.T) {
	t.Parallel()

	store := NewStore("")
	dir := t.TempDir()

	// Act & Assert missing path.
	state, err := store.InspectFile(filepath.Join(dir, "missing.ts"))
	require.NoError(t, err)
	require.False(t, state.Exists)
	require.False(t, state.Regular)

	// Act & Assert regular file.
	regPath := filepath.Join(dir, "regular.ts")
	require.NoError(t, os.WriteFile(regPath, []byte("hello"), 0o600))
	state, err = store.InspectFile(regPath)
	require.NoError(t, err)
	require.True(t, state.Exists)
	require.True(t, state.Regular)
	require.Equal(t, []byte("hello"), state.Content)

	// Act & Assert symlink is reported as existing and non-regular.
	linkPath := filepath.Join(dir, "link.ts")
	require.NoError(t, os.Symlink(regPath, linkPath))
	state, err = store.InspectFile(linkPath)
	require.NoError(t, err)
	require.True(t, state.Exists)
	require.False(t, state.Regular)
	require.Nil(t, state.Content)
}
