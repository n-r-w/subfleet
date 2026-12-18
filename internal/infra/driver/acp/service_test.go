//go:build !integration

package acp

import (
	"encoding/json/v2"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// startupCleanerProfileMock composes the mockgen-generated Profile and StartupCleaner mocks.
type startupCleanerProfileMock struct {
	*MockProfile
	*MockStartupCleaner
}

// TestServiceSavedSelectionsAndValidation verifies SavedSelections, ValidateSaved, and unknown profile handling.
func TestServiceSavedSelectionsAndValidation(t *testing.T) {
	t.Parallel()

	// Arrange an ACP service with a mock profile registered only for the generic profile kind.
	ctrl := gomock.NewController(t)
	prof := NewMockProfile(ctrl)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {
			Label:      "mock-acp",
			DefaultEnv: nil,
			Profile:    prof,
		},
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

	// Arrange a valid launch snapshot for the registered profile.
	snap := LaunchSnapshot{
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
	}
	snapBytes, err := json.Marshal(snap)
	require.NoError(t, err)

	// Act: SavedSelections delegates to the registered profile without I/O.
	wantSel := driver.LaunchSelection{
		BackendAgent: "",
		Model:        "claude-sonnet",
		Thinking:     "medium",
	}
	prof.EXPECT().SavedSelections(snap).Return(wantSel)
	sel, err := svc.SavedSelections(driver.SavedLaunch{
		Snapshot:        snapBytes,
		HasManagedAgent: false,
	})

	// Assert the delegated selection is returned unchanged.
	require.NoError(t, err)
	require.Equal(t, wantSel, sel)

	// Act: ValidateSaved delegates to the registered profile's ValidateBinding and surfaces errors.
	const validHandler = "standard-acp"
	bindingErr := errors.New("unsupported handler")
	prof.EXPECT().ValidateBinding(validHandler, "", nil).Return(nil)
	prof.EXPECT().ValidateBinding("wrong-handler", "", nil).Return(bindingErr)
	require.NoError(t, svc.ValidateSaved(executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        validHandler,
		InstalledVersion: "",
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}))
	require.ErrorIs(t, svc.ValidateSaved(executionuc.PreparedLaunch{
		Driver:           driver.ACP,
		HandlerID:        "wrong-handler",
		InstalledVersion: "",
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}), bindingErr)
}

// TestServiceSweepStaleArtifacts verifies SweepStaleArtifacts delegates only to profiles implementing StartupCleaner.
func TestServiceSweepStaleArtifacts(t *testing.T) {
	t.Parallel()

	// Arrange a service with one plain profile and one StartupCleaner profile.
	ctrl := gomock.NewController(t)
	plain := NewMockProfile(ctrl)
	cleaner := &startupCleanerProfileMock{
		MockProfile:        NewMockProfile(ctrl),
		MockStartupCleaner: NewMockStartupCleaner(ctrl),
	}
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic: {
			Label:      "plain",
			DefaultEnv: nil,
			Profile:    plain,
		},
		driver.Antigravity: {
			Label:      "cleaner",
			DefaultEnv: nil,
			Profile:    cleaner,
		},
	}, "test")

	// Act and Assert: SweepStaleArtifacts calls CleanupStale on the cleaner profile and skips the plain profile.
	cleaner.MockStartupCleaner.EXPECT().CleanupStale(gomock.Any()).Return(nil)
	require.NoError(t, svc.SweepStaleArtifacts(t.Context()))

	// Act and Assert: CleanupStale errors are wrapped and returned.
	cleanErr := errors.New("remove failed")
	cleaner.MockStartupCleaner.EXPECT().CleanupStale(gomock.Any()).Return(cleanErr)
	err := svc.SweepStaleArtifacts(t.Context())
	require.ErrorIs(t, err, cleanErr)
	require.Contains(t, err.Error(), string(driver.Antigravity))
}
