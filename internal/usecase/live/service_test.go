//go:build !integration

package live

import (
	"testing"
	"testing/synctest"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestHistoryWakeupsCoalesceIndependently verifies neither slow readers nor unrelated sessions block the publisher.
func TestHistoryWakeupsCoalesceIndependently(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange two readers for one session and a reader for a different session.
		service := New()
		first, closeFirst := service.SubscribeHistory("sf-1")
		second, closeSecond := service.SubscribeHistory("sf-1")
		unrelated, closeUnrelated := service.SubscribeHistory("sf-2")
		defer closeSecond()
		defer closeUnrelated()

		// Act by publishing many commits without reading from any subscriber.
		for range 100 {
			service.ExecutionCommitted("sf-1")
		}

		// Assert each relevant subscriber has one wakeup and explicit release prevents future delivery.
		require.Len(t, first, 1)
		require.Len(t, second, 1)
		require.Empty(t, unrelated)
		<-first
		closeFirst()
		service.ExecutionCommitted("sf-1")
		require.Empty(t, first)
		require.Len(t, second, 1)
	})
}

// TestObservationLifetime checks that only execution commits retire transient faults.
func TestObservationLifetime(t *testing.T) {
	t.Parallel()
	// Arrange readers before publishing a fault and an attachment.
	service := New()
	fleet := service.SubscribeChanges()
	history, release := service.SubscribeHistory("sf-1")
	defer release()
	turnState := execution.State{
		StoppedBy:     mo.None[string](),
		CandidateStop: mo.None[string](),
		ID:            "sf-1",
		Status:        execution.Error,
		Version: execution.Version{
			Revision:  3,
			AttemptID: 1,
		},
		Attempt:      execution.Acknowledged,
		LastSeq:      5,
		HasRuntime:   false,
		Outcome:      mo.Some(execution.Failed),
		Response:     mo.None[string](),
		Failure:      mo.None[execution.FailureError](),
		ContextUsage: mo.None[execution.ContextUsage](),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	view := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       turnState,
		LocalID:     "sf-1",
		Agent:       "worker",
		Description: "fault",
	}
	hint := execution.AttachHint{
		SocketPath: "socket",
		PaneID:     "%3",
	}

	// Act without committing history.
	service.PublishFault(view)
	service.SetAttachHint(view.ID, hint)

	// Assert only fleet readers wake and snapshots are independent.
	select {
	case <-fleet:
	default:
		t.Fatal("missing fault wake")
	}
	require.Empty(t, history)
	faults, hints := service.InspectLiveSessions()
	require.Equal(t, view, faults[view.ID])
	require.Equal(t, hint, hints[view.ID])
	delete(faults, view.ID)
	delete(hints, view.ID)
	delete(service.InspectLiveFaults(), view.ID)

	// Act on a history-only commit.
	fleet = service.SubscribeChanges()
	service.WorkflowCommitted(mo.Some(view.ID))

	// Assert both readers wake without losing either overlay.
	select {
	case <-fleet:
	default:
		t.Fatal("missing workflow wake")
	}
	require.Len(t, history, 1)
	fault, ok := service.WriteFault(view.ID)
	require.True(t, ok)
	require.Equal(t, view, fault)
	_, hints = service.InspectLiveSessions()
	require.Equal(t, hint, hints[view.ID])

	// Act on execution progress and detach.
	service.ExecutionCommitted(view.ID)
	service.SetAttachHint(view.ID, execution.AttachHint{})

	// Assert both overlays have retired.
	faults, hints = service.InspectLiveSessions()
	require.Empty(t, faults)
	require.Empty(t, hints)
}
