//go:build !integration

package live

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestOutputCommitWakes verifies per-task delivery, per-subscriber attention, and metadata isolation.
func TestOutputCommitWakes(t *testing.T) {
	t.Parallel()
	// Arrange a watching stream, an unrelated task stream and a fleet-only stream.
	s := New()
	activity, releaseActivity := s.SubscribeTaskActivity("watched")
	otherActivity, releaseOtherActivity := s.SubscribeTaskActivity("other")
	defer releaseOtherActivity()
	watched, releaseWatched := s.SubscribeOutcomes("watched")
	defer releaseWatched()
	other, releaseOther := s.SubscribeOutcomes("other")
	defer releaseOther()
	fleet, releaseFleet := s.SubscribeOutcomes("")
	history, releaseHistory := s.SubscribeHistory("watched")
	defer releaseHistory()
	fleetWake := s.SubscribeChanges()
	fleetCut, outcomesCut := s.FleetCut(), s.OutcomesCut()

	// Act by committing output without root text.
	s.OutputCommitted("watched", false)

	// Assert task activity and memory indexing still advance without any attention change.
	require.Len(t, activity, 1)
	require.Empty(t, otherActivity)
	require.Empty(t, fleet)
	require.Equal(t, outcomesCut, s.OutcomesCut())
	ids, full := s.DrainDirtyMemory()
	require.Equal(t, []string{"watched"}, ids)
	require.False(t, full)

	// Act by committing multiple qualifying text fragments.
	s.OutputCommitted("watched", true)
	s.OutputCommitted("watched", true)

	// Assert filtered coalescing without a fleet or history notification.
	require.Len(t, activity, 1)
	require.Len(t, fleet, 1)
	require.Len(t, other, 1)
	require.Empty(t, watched)
	require.Empty(t, history)
	require.False(t, isClosed(fleetWake))
	require.Equal(t, fleetCut, s.FleetCut())
	require.Equal(t, outcomesCut.OutcomesRev+2, s.OutcomesCut().OutcomesRev)

	// Act by detaching subscribers, then committing more output.
	<-activity
	<-fleet
	releaseActivity()
	releaseFleet()
	s.OutputCommitted("watched", true)

	// Assert detached readers no longer receive wakes.
	require.Empty(t, activity)
	require.Empty(t, fleet)

	// Act by subscribing again before a metadata transition.
	activity, releaseActivity = s.SubscribeTaskActivity("watched")
	defer releaseActivity()
	s.ExecutionCommitted("watched")

	// Assert metadata uses only the existing history and fleet lanes.
	require.Empty(t, activity)
	require.Len(t, history, 1)
	require.True(t, isClosed(fleetWake))
}

// isClosed checks whether a broadcast was delivered without waiting for one.
func isClosed(wake <-chan struct{}) bool {
	select {
	case _, ok := <-wake:
		return !ok
	default:
		return false
	}
}
