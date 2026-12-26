//go:build !integration

package framing

import (
	"encoding/json/jsontext"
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

// TestPiEntryAppended preserves the raw session entry independently of message boundaries.
func TestPiEntryAppended(t *testing.T) {
	t.Parallel()
	// Arrange a committed custom entry with significant wire formatting.
	const entry = `{ "type":"custom_message", "content":"done" }`

	// Act by decoding the appended entry frame.
	record, ok := DecodeEnvelope([]byte(`{"type":"entry_appended","entry":` + entry + `}`))

	// Assert dispatch and raw evidence are both available.
	require.True(t, ok)
	require.Equal(t, EventEntryAppended, record.Type)
	require.Equal(t, jsontext.Value(entry), record.Entry)
	require.Empty(t, record.Message)
}
