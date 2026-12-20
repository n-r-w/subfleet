//go:build integration

package acp_test

import (
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/antigravity"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedWaitLimit selects the ceiling by the persisted launch profile.
func TestManagedWaitLimit(t *testing.T) {
	t.Parallel()
	// Arrange the production driver with both profiles and minimal older saved launch snapshots.
	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: antigravity.Registration("unused"),
		driver.Generic:     generic.Registration(),
	}, "test")
	for _, tc := range []struct {
		profile driver.ProfileKind
		want    mo.Option[time.Duration]
	}{
		{driver.Antigravity, mo.Some(150 * time.Second)},
		{driver.Generic, mo.None[time.Duration]()},
	} {
		t.Run(string(tc.profile), func(t *testing.T) {
			t.Parallel()
			// Arrange a snapshot with the fields required to resolve the saved profile.
			snapshot, err := json.Marshal(map[string]string{"profile": string(tc.profile), "executable": "fixture"})
			require.NoError(t, err)
			prepared := executionuc.PreparedLaunch{
				Driver:           driver.ACP,
				HandlerID:        "saved",
				InstalledVersion: "1",
				Snapshot:         snapshot,
				ManagedAgent:     "",
			}
			// Act without opening a native process.
			limit := svc.ManagedWaitLimit(prepared)

			// Assert the selected profile alone determines the ceiling.
			require.Equal(t, tc.want, limit)
		})
	}
}
