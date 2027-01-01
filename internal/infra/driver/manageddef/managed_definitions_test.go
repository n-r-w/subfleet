//go:build !integration

package manageddef

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestManagedDefinitionNamingAndValidation verifies role stem sanitization, prefix-scoped naming, and decode guards.
func TestManagedDefinitionNamingAndValidation(t *testing.T) {
	t.Parallel()

	// Arrange role names with spaces, uppercase, and symbols.
	// Act by sanitizing role stems.
	// Assert sanitized stems match expected ASCII defaults.
	require.Equal(t, "worker-role", safeRoleStem("  Worker Role! "))
	require.Equal(t, "agent", safeRoleStem("---"))

	// Arrange distinct prefixes for the same role and body.
	// Act by generating deterministic names under each prefix.
	otherName := ManagedDefinitionName("subfleet-", "Worker Role", []byte("body"))
	acpName := ManagedDefinitionName("subfleet-acp-", "Worker Role", []byte("body"))

	// Assert prefix isolation and name pattern validation.
	require.True(t, isManagedDefinitionName("subfleet-", otherName))
	require.False(t, isManagedDefinitionName("subfleet-acp-", otherName))
	require.True(t, isManagedDefinitionName("subfleet-acp-", acpName))
	require.False(t, isManagedDefinitionName("", acpName))

	// Act and Assert extension validation accepts safe suffixes and rejects unsafe ones.
	require.True(t, ValidDefinitionExtension(".md"))
	require.True(t, ValidDefinitionExtension(".toml"))
	for _, badExt := range []string{"", ".", "..", "/md", `a\b`, "a/../b", "a\x00b"} {
		require.False(t, ValidDefinitionExtension(badExt), "expected invalid extension %q", badExt)
	}

	// Arrange synthetic encoded definitions with valid and invalid path fields.
	const syntheticDir = "/tmp/agents"
	raw, err := json.Marshal(ManagedDefinition{
		Name:      acpName,
		Extension: ".md",
		Dir:       syntheticDir,
		Content:   "# role",
	})
	require.NoError(t, err)

	// Act and Assert DecodeManagedDefinition accepts matching prefix and rejects mismatched prefix or relative dir.
	decoded, err := DecodeManagedDefinition("subfleet-acp-", string(raw))
	require.NoError(t, err)
	require.Equal(t, acpName, decoded.Name)

	_, err = DecodeManagedDefinition("other-", string(raw))
	require.Error(t, err)

	relRaw, err := json.Marshal(ManagedDefinition{
		Name:      acpName,
		Extension: ".md",
		Dir:       "relative/dir",
		Content:   "# role",
	})
	require.NoError(t, err)
	_, err = DecodeManagedDefinition("subfleet-acp-", string(relRaw))
	require.Error(t, err)
}
