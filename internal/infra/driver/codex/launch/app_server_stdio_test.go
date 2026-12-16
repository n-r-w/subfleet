//go:build !integration

package launch

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestExtraArgsCannotOverrideRole verifies split, attached and quoted configuration keys.
func TestExtraArgsCannotOverrideRole(t *testing.T) {
	t.Parallel()
	// Arrange a benign override and selectors that would bypass transport or role settings.
	allowed := []string{"--config", "fixture=true"}
	blocked := [][]string{
		{"--listen=stdio://"},
		{"-sread-only"},
		{`-c="permissions".default=unrestricted`},
		{"--config"},
	}

	// Act and assert that only the benign override is valid.
	require.NoError(t, ValidateExtraArgs(allowed))
	for _, args := range blocked {
		require.Error(t, ValidateExtraArgs(args), args)
	}
}
