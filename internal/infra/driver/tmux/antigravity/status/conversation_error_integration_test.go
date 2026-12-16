//go:build integration

package status

import (
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// seedConversationDB writes one Antigravity conversation SQLite database with the provided step rows.
func seedConversationDB(t *testing.T, dataDir, id string, rows []struct {
	idx      int64
	stepType int
	status   int
	payload  []byte
},
) {
	t.Helper()
	dir := filepath.Join(dataDir, conversationsDir)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	db, err := sql.Open("sqlite", filepath.Join(dir, id+".db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const schema = `PRAGMA journal_mode=WAL;
 CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB)`
	_, err = db.ExecContext(t.Context(), schema)
	require.NoError(t, err)
	for _, row := range rows {
		_, err = db.ExecContext(
			t.Context(),
			`INSERT INTO steps (idx, step_type, status, step_payload) VALUES (?, ?, ?, ?)`,
			row.idx, row.stepType, row.status, row.payload,
		)
		require.NoError(t, err)
	}
}

// encodeTestTerminalError creates a step_type=17 payload for integration assertions.
func encodeTestTerminalError(terminal bool, message string) []byte {
	var body []byte
	body = binary.AppendUvarint(body, errorFullField<<3|wireBytes)
	body = binary.AppendUvarint(body, uint64(len(message)))
	body = append(body, message...)

	var errMsg []byte
	errMsg = binary.AppendUvarint(errMsg, errorBodyField<<3|wireBytes)
	errMsg = binary.AppendUvarint(errMsg, uint64(len(body)))
	errMsg = append(errMsg, body...)
	if terminal {
		errMsg = binary.AppendUvarint(errMsg, terminalErrorFlagField<<3|wireVarint)
		errMsg = binary.AppendUvarint(errMsg, 1)
	}

	var top []byte
	top = binary.AppendUvarint(top, stepErrorMessageField<<3|wireBytes)
	top = binary.AppendUvarint(top, uint64(len(errMsg)))
	return append(top, errMsg...)
}

// TestReadTerminalError verifies step-boundary attribution and filtering of native conversation SQLite errors.
func TestReadTerminalError(t *testing.T) {
	t.Parallel()

	// Arrange an empty data directory with no conversation database.
	dataDir := t.TempDir()

	// Act by querying a missing conversation database.
	got, found, err := ReadTerminalError(t.Context(), dataDir, "missing-conv", 0)

	// Assert that an absent conversation database reports no terminal error without failing.
	require.NoError(t, err)
	require.False(t, found)
	require.Empty(t, got.Message)

	// Arrange a conversation ending with a terminal executor error after step 0.
	const terminalID = "conv-terminal"
	const expectedErr = `agent executor error: generating and executing: request failed: Service Unavailable`
	seedConversationDB(t, dataDir, terminalID, []struct {
		idx      int64
		stepType int
		status   int
		payload  []byte
	}{
		{idx: 0, stepType: 14, status: 3, payload: nil},
		{idx: 1, stepType: 17, status: 3, payload: encodeTestTerminalError(true, expectedErr)},
	})

	// Act by querying after step 0 and then after step 1.
	got, found, err = ReadTerminalError(t.Context(), dataDir, terminalID, 0)
	// Assert step 1 is attributed to the turn that started at step 0.
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, TerminalError{
		StepIndex:       1,
		Message:         expectedErr,
		ValidationURL:   "",
		Details:         "",
		RPCErrorDetails: "",
	}, got)

	// Act by querying after step 1 so a later turn cannot attribute the prior error.
	got, found, err = ReadTerminalError(t.Context(), dataDir, terminalID, 1)
	// Assert prior-turn errors are not re-attributed.
	require.NoError(t, err)
	require.False(t, found)
	require.Empty(t, got.Message)

	// Arrange a conversation whose latest error is a retryable attempt without the terminal flag.
	const retryID = "conv-retry"
	seedConversationDB(t, dataDir, retryID, []struct {
		idx      int64
		stepType int
		status   int
		payload  []byte
	}{
		{idx: 0, stepType: 14, status: 3, payload: nil},
		{idx: 1, stepType: 17, status: 3, payload: encodeTestTerminalError(false, "API error (attempt 1): HTTP 503")},
	})

	// Act by querying the retryable error conversation.
	got, found, err = ReadTerminalError(t.Context(), dataDir, retryID, 0)
	// Assert retryable errors are ignored.
	require.NoError(t, err)
	require.False(t, found)
	require.Empty(t, got.Message)
}

// TestReadErrorStepEnrichesErrorEvenWhenLaterNonErrorStepExists verifies inclusive error-step lookup from ErrorStep.
func TestReadErrorStepEnrichesErrorEvenWhenLaterNonErrorStepExists(t *testing.T) {
	t.Parallel()

	// Arrange a conversation with a step_type=17 error at step 4 followed by a non-error step at step 5.
	dataDir := t.TempDir()
	const convID = "conv-enrich"
	const richMsg = "VALIDATION_REQUIRED: please verify your account"
	seedConversationDB(t, dataDir, convID, []struct {
		idx      int64
		stepType int
		status   int
		payload  []byte
	}{
		{idx: 3, stepType: 14, status: 3, payload: nil},
		{idx: 4, stepType: 17, status: 3, payload: encodeTestTerminalError(true, richMsg)},
		{idx: 5, stepType: 20, status: 3, payload: nil},
	})

	// Act by looking up the error step inclusively from step 4.
	got, found, err := ReadErrorStep(t.Context(), dataDir, convID, 4)

	// Assert step 4 is returned despite the newer non-error step 5, while ReadTerminalError after step 3 sees step 5.
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, int64(4), got.StepIndex)
	require.Equal(t, richMsg, got.Message)

	latest, latestFound, err := ReadTerminalError(t.Context(), dataDir, convID, 3)
	require.NoError(t, err)
	require.False(t, latestFound)
	require.Empty(t, latest.Message)
}
