//go:build !integration

package framing

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRPCRefusalKeepsData verifies that a malformed error cannot be treated as a definite refusal.
func TestRPCRefusalKeepsData(t *testing.T) {
	t.Parallel()
	// Arrange a complete refusal and a contradictory response with both variants.
	original := jsontext.Value(`{"code":-32000,"message":"wrong state!\nsecond line.","data":{"reason":"detail!"}}`)
	refusal := Envelope{
		Version: RPCVersion,
		ID:      nil,
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error:   original,
	}
	both := Envelope{
		Version: RPCVersion,
		ID:      nil,
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{}`),
		Error:   original,
	}

	// Act on the correlated replies.
	_, refusalErr := refusal.Response(TurnSteer)
	_, invalidErr := both.Response(TurnSteer)

	// Assert that only the valid refusal carries a native error classification and retains its full text.
	var native RPCError
	require.ErrorAs(t, refusalErr, &native)
	require.ErrorContains(t, refusalErr, "-32000: wrong state!\nsecond line.\n{\"reason\":\"detail!\"}")
	require.Error(t, invalidErr)
	require.NotErrorAs(t, invalidErr, &native)
}
