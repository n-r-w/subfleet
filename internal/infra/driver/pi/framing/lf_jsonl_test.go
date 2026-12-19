//go:build !integration

package framing

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPiNotificationSeverity preserves the severity of RPC extension notices.
func TestPiNotificationSeverity(t *testing.T) {
	t.Parallel()
	// Arrange a UI warning, not a fatal extension_error.
	const line = `{"type":"extension_ui_request","method":"notify","notifyType":"warning","message":"offline"}`

	// Act through the same envelope decoder as the stdout reader.
	record, ok := DecodeEnvelope([]byte(line))

	// Assert the severity and payload are available independently.
	require.True(t, ok)
	require.Equal(t, "warning", record.NotifyType)
	require.JSONEq(t, `"offline"`, string(record.Message))
}
