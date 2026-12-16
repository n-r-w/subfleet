//go:build !integration

package acp_test

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// TestServiceSavedSelectionsAndValidation verifies SavedSelections, ValidateSaved, and unknown profile handling.
func TestServiceSavedSelectionsAndValidation(t *testing.T) {
	t.Parallel()

	// Arrange an ACP service with only the generic profile registered.
	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Generic: generic.Registration(),
	}, "test")

	// Act: CheckAvailability for an unregistered profile returns Unavailable failure.
	avail := svc.CheckAvailability(t.Context(), policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "/bin/true",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.Error(t, avail.Failure)
	require.Contains(t, avail.Failure.Error(), "unknown ACP profile")

	// Arrange a valid generic launch snapshot.
	snapBytes, err := json.Marshal(acp.LaunchSnapshot{
		Profile:         driver.Generic,
		Executable:      "/bin/true",
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "claude-sonnet",
		Thinking:        "medium",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)

	// Act: SavedSelections extracts model and thinking without I/O.
	sel, err := svc.SavedSelections(driver.SavedLaunch{
		Snapshot:        snapBytes,
		HasManagedAgent: false,
	})
	require.NoError(t, err)
	require.Equal(t, "claude-sonnet", sel.Model)
	require.Equal(t, "medium", sel.Thinking)
	require.Empty(t, sel.BackendAgent)

	// Act: ValidateSaved accepts matching handler and rejects mismatched handler.
	require.NoError(t, svc.ValidateSaved(session.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        generic.HandlerID,
		InstalledVersion: "",
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}))
	require.Error(t, svc.ValidateSaved(session.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        "wrong-handler",
		InstalledVersion: "",
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}))
}
