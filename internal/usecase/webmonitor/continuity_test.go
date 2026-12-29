//go:build !integration

package webmonitor

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// TestOpeningInvalidations checks independent fleet, outcomes, and registry continuity.
func TestOpeningInvalidations(t *testing.T) {
	t.Parallel()
	// Arrange cuts from the live daemon after independent updates.
	const boot = "1234"
	fleet := FleetCut{
		BootID:      boot,
		FleetRev:    4,
		RegistryRev: 2,
	}
	outcomes := OutcomesCut{
		BootID:      boot,
		OutcomesRev: 6,
	}
	for _, tc := range []struct {
		name          string
		fleetCut      mo.Option[string]
		outcomesCut   mo.Option[string]
		wantFleet     bool
		wantOutcomes  bool
		wantWorkspace bool
	}{
		{"matching cuts", mo.Some(fleet.Format()), mo.Some(outcomes.Format()), false, false, false},
		{"registry only", mo.Some("1234:4:1"), mo.None[string](), false, false, true},
		{"fleet only", mo.Some("1234:3:2"), mo.Some(outcomes.Format()), true, false, false},
		{"outcomes only", mo.Some(fleet.Format()), mo.Some("1234:5"), false, true, false},
		{"different boot on outcomes", mo.Some(fleet.Format()), mo.Some("ab12:6"), false, true, true},
		{"invalid outcomes proof", mo.None[string](), mo.Some("1234:-1"), false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by offering the previously accepted proofs on a fleet-only handoff.
			fleetChanged, outcomesChanged, workspaceChanged := openingInvalidations(web.StreamRequest{
				TaskID:      mo.None[string](),
				SessionID:   mo.None[string](),
				AfterSeq:    0,
				TaskDigest:  mo.None[string](),
				FleetCut:    tc.fleetCut,
				OutcomesCut: tc.outcomesCut,
				Monitor:     false,
				MonitorOnly: false,
			}, fleet, outcomes)
			// Assert only the families whose proofs no longer match are invalidated.
			require.Equal(t, tc.wantFleet, fleetChanged)
			require.Equal(t, tc.wantOutcomes, outcomesChanged)
			require.Equal(t, tc.wantWorkspace, workspaceChanged)
		})
	}
}
