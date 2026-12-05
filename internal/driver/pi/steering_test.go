//go:build !integration

package pi

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSteeringBoundaryUsesNativeQueue verifies that a user event alone cannot establish delivery.
func TestSteeringBoundaryUsesNativeQueue(t *testing.T) {
	t.Parallel()
	// Arrange one tracked command and Pi's expanded input, which need not equal the original prompt.
	delivery := steeringDelivery{
		id:           "rpc-id",
		text:         "",
		phase:        queueAwaitingInsertion,
		acknowledged: false,
	}
	inserted := steerRecord(t, `{"type":"queue_update","steering":["expanded text"],"followUp":[]}`)
	removed := steerRecord(t, `{"type":"queue_update","steering":[],"followUp":[]}`)
	user := steerRecord(
		t,
		`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"expanded text"}]}}`,
	)
	// Act on the apparent user delivery before Pi reports removing the queue entry.
	delivery.updateQueue(inserted)
	delivery.observeBoundary(user)
	// Assert text equality alone has not transferred the original turn.
	require.Equal(t, queueInserted, delivery.phase)
	// Act on the actual native order, which can run before the command ACK.
	delivery.updateQueue(removed)
	delivery.observeBoundary(user)
	// Assert the native evidence is retained until the reader correlates the ACK.
	require.Equal(t, queueDelivered, delivery.phase)
	require.False(t, delivery.acknowledged)
}

// TestSteeringBoundaryRejectsCompetingQueueInput verifies a matching string does not recover ambiguous ownership.
func TestSteeringBoundaryRejectsCompetingQueueInput(t *testing.T) {
	t.Parallel()
	// Arrange a command whose queue snapshot also contains an independent follow-up.
	delivery := steeringDelivery{
		id:           "rpc-id",
		text:         "",
		phase:        queueAwaitingInsertion,
		acknowledged: false,
	}
	competing := steerRecord(t, `{"type":"queue_update","steering":["expanded"],"followUp":["other work"]}`)
	removed := steerRecord(t, `{"type":"queue_update","steering":[],"followUp":[]}`)
	user := steerRecord(
		t,
		`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"expanded"}]}}`,
	)
	// Act on competing input and apparently matching delivery.
	delivery.updateQueue(competing)
	delivery.updateQueue(removed)
	delivery.observeBoundary(user)
	// Assert the adapter cannot credit the candidate with this user's output.
	require.Equal(t, queueAmbiguous, delivery.phase)
}

// steerRecord decodes the wire record used by a steering observation.
func steerRecord(t *testing.T, data string) envelope {
	t.Helper()
	var record envelope
	require.NoError(t, json.Unmarshal([]byte(data), &record))
	return record
}
