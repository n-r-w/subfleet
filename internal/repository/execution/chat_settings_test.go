//go:build !integration

package execution

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestSavedManagedSettingsWithoutWaitCeiling checks settings saved before the option existed.
func TestSavedManagedSettingsWithoutWaitCeiling(t *testing.T) {
	t.Parallel()
	// Arrange the settings JSON stored for a chat created without a configurable ceiling.
	const saved = `{"Choice":{"Backend":"root","Model":"fixture","Thinking":"high","Instructions":"Shared"}}`
	var settings uc.ManagedSettings

	// Act using the same JSON decoder as the chat repository.
	require.NoError(t, json.Unmarshal([]byte(saved), &settings))

	// Assert the launch choice is retained but supplies no configuration ceiling.
	require.Equal(t, "root", settings.Choice.Backend)
	require.True(t, settings.Choice.MaxWaitSeconds.IsNone())
}
