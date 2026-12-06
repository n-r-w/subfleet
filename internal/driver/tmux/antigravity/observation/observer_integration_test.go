//go:build integration

package observation

import (
	"database/sql"
	"encoding/binary"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestAcknowledgmentWaitsForCompleteRecord observes a flushed but unterminated native input record.
func TestAcknowledgmentWaitsForCompleteRecord(t *testing.T) {
	t.Parallel()
	// Arrange an observer before the native writer adds any input.
	const id = "abcd1234"
	data := t.TempDir()
	log := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(log), 0o700))
	observer, err := Begin(t.Context(), data, id, "")
	require.NoError(t, err)
	file, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, file.Close()) })
	const record = `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"native input"}`
	_, err = file.WriteString(record)
	require.NoError(t, err)

	// Act by sampling the actual file before allowing the writer to append a newline.
	before, err := observer.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	// Assert the complete JSON object alone did not acknowledge input.
	require.Empty(t, before)

	// Act by finishing the record and sampling the same observer again.
	_, err = file.WriteString("\n")
	require.NoError(t, err)
	after, err := observer.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	// Assert the acknowledged checkpoint spans the original bytes and terminator exactly once.
	var saved checkpoint
	require.NoError(t, json.Unmarshal([]byte(after), &saved))
	require.Equal(t, id, saved.ID)
	require.Equal(t, int64(len(record)+1), saved.Offset)
}

// seedSummaryDB writes one Antigravity conversation_summaries.db row for observer integration tests.
func seedSummaryDB(t *testing.T, dataDir, id, runStatus string, notFullyIdle int, stepCount int64) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "conversation_summaries.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const schema = `PRAGMA journal_mode=WAL;
 CREATE TABLE IF NOT EXISTS conversation_summaries (
 conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, step_count INTEGER, killed INTEGER)`
	_, err = db.ExecContext(t.Context(), schema)
	require.NoError(t, err)
	const upsert = `INSERT INTO conversation_summaries VALUES (?, ?, ?, ?, 0)
 ON CONFLICT(conversation_id) DO UPDATE SET status=excluded.status,not_fully_idle=excluded.not_fully_idle,
 step_count=excluded.step_count`
	_, err = db.ExecContext(t.Context(), upsert, id, runStatus, notFullyIdle, stepCount)
	require.NoError(t, err)
}

// seedTerminalErrorStep writes one step_type=17 protobuf row into conversations/<id>.db.
func seedTerminalErrorStep(t *testing.T, dataDir, id string, idx int64, terminal bool, message string) {
	t.Helper()
	dir := filepath.Join(dataDir, "conversations")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	db, err := sql.Open("sqlite", filepath.Join(dir, id+".db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const schema = `PRAGMA journal_mode=WAL;
 CREATE TABLE IF NOT EXISTS steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB)`
	_, err = db.ExecContext(t.Context(), schema)
	require.NoError(t, err)

	var body []byte
	body = binary.AppendUvarint(body, 2<<3|2)
	body = binary.AppendUvarint(body, uint64(len(message)))
	body = append(body, message...)
	var errMsg []byte
	errMsg = binary.AppendUvarint(errMsg, 3<<3|2)
	errMsg = binary.AppendUvarint(errMsg, uint64(len(body)))
	errMsg = append(errMsg, body...)
	if terminal {
		errMsg = binary.AppendUvarint(errMsg, 5<<3|0)
		errMsg = binary.AppendUvarint(errMsg, 1)
	}
	var payload []byte
	payload = binary.AppendUvarint(payload, 24<<3|2)
	payload = binary.AppendUvarint(payload, uint64(len(errMsg)))
	payload = append(payload, errMsg...)

	_, err = db.ExecContext(
		t.Context(),
		`INSERT OR REPLACE INTO steps (idx, step_type, status, step_payload) VALUES (?, 17, 3, ?)`,
		idx, payload,
	)
	require.NoError(t, err)
}

// TestObserveSettlesTerminalConversationDBError verifies settlement when Antigravity omits a terminal error from JSONL.
func TestObserveSettlesTerminalConversationDBError(t *testing.T) {
	t.Parallel()

	// Arrange an acknowledged turn whose terminal error exists only in conversations/<id>.db.
	const id = "d54fff13"
	const errText = `agent executor error: generating and executing: request failed: Service Unavailable`
	data := t.TempDir()
	log := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(log), 0o700))

	obs, err := Begin(t.Context(), data, id, "")
	require.NoError(t, err)
	const inputRecord = `{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"ping"}` + "\n"
	require.NoError(t, os.WriteFile(log, []byte(inputRecord), 0o600))
	ack, err := obs.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	require.NotEmpty(t, ack)

	seedSummaryDB(t, data, id, "CASCADE_RUN_STATUS_IDLE", 0, 2)
	seedTerminalErrorStep(t, data, id, 1, true, errText)

	// Act by observing the idle conversation twice to verify settlement and no duplicate diagnostics.
	first, err := obs.Observe(t.Context(), false)
	require.NoError(t, err)
	second, err := obs.Observe(t.Context(), false)
	require.NoError(t, err)

	// Assert the terminal error settles as a failure and emits one diagnostic progress entry.
	require.True(t, first.Idle)
	res, ok := first.Result.Get()
	require.True(t, ok)
	require.EqualError(t, res.Failure, errText)
	require.Len(t, first.Progress, 1)
	require.Equal(t, state.Diagnostic, first.Progress[0].Kind)
	require.Equal(t, errText, first.Progress[0].Text)
	require.Empty(t, second.Progress)

	// Arrange a second turn starting at step 2 after the prior turn's step 1 error.
	nextObs, err := Begin(t.Context(), data, id, first.Checkpoint)
	require.NoError(t, err)
	const secondInput = `{"step_index":2,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"retry"}` + "\n"
	file, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = file.WriteString(secondInput)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	_, err = nextObs.Acknowledge(t.Context(), id)
	require.NoError(t, err)

	// Act by observing the second turn while the database still only has step 1's old error.
	nextSample, err := nextObs.Observe(t.Context(), false)
	require.NoError(t, err)

	// Assert the prior turn's error is not attributed to the new turn.
	require.False(t, nextSample.Result.IsPresent())
}

// TestObserveRetryableTranscriptErrorIsDiagnosticOnly verifies attempt errors never settle a turn or poison recovery.
func TestObserveRetryableTranscriptErrorIsDiagnosticOnly(t *testing.T) {
	t.Parallel()

	// Arrange an acknowledged turn that logs a transient attempt-1 HTTP 503 while SQLite reports stale idle.
	const id = "965eb8e5"
	data := t.TempDir()
	log := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(log), 0o700))

	obs, err := Begin(t.Context(), data, id, "")
	require.NoError(t, err)
	const inputRecord = `{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"analyze"}` + "\n"
	require.NoError(t, os.WriteFile(log, []byte(inputRecord), 0o600))
	ack, err := obs.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	require.NotEmpty(t, ack)

	const retryRecord = `{"step_index":1,"type":"ERROR_MESSAGE","source":"SYSTEM","status":"DONE",` +
		`"error":"API error (attempt 1): transport error (Unavailable, HTTP 503): unavailable"}` + "\n"
	file, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = file.WriteString(retryRecord)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	seedSummaryDB(t, data, id, "CASCADE_RUN_STATUS_IDLE", 0, 2)

	// Act by observing the stale-idle turn and restoring it as an interrupted active observer.
	sample, err := obs.Observe(t.Context(), false)
	require.NoError(t, err)
	restored, err := Restore(t.Context(), data, id, sample.Checkpoint, true)
	require.NoError(t, err)
	afterRestart, err := restored.Observe(t.Context(), false)
	require.NoError(t, err)

	// Assert the diagnostic is emitted without settling either the live turn or a restored interrupted drain.
	require.Len(t, sample.Progress, 1)
	require.Equal(t, state.Diagnostic, sample.Progress[0].Kind)
	require.False(t, sample.Result.IsPresent())
	require.False(t, afterRestart.Result.IsPresent())
}

// TestObserveAllowsSummaryStepCountRegression tolerates Antigravity summary reconciliation resetting step_count to 0.
func TestObserveAllowsSummaryStepCountRegression(t *testing.T) {
	t.Parallel()

	// Arrange an acknowledged turn that first observes a running summary with step_count=5.
	const id = "e2bc2189"
	data := t.TempDir()
	log := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(log), 0o700))

	obs, err := Begin(t.Context(), data, id, "")
	require.NoError(t, err)
	const inputRecord = `{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"audit"}` + "\n"
	require.NoError(t, os.WriteFile(log, []byte(inputRecord), 0o600))
	ack, err := obs.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	require.NotEmpty(t, ack)

	seedSummaryDB(t, data, id, "CASCADE_RUN_STATUS_RUNNING", 1, 5)
	runningSample, err := obs.Observe(t.Context(), false)
	require.NoError(t, err)
	require.False(t, runningSample.Idle)

	// Act by overwriting conversation_summaries.db with a partial reconciled row whose step_count is 0.
	seedSummaryDB(t, data, id, "CASCADE_RUN_STATUS_IDLE", 0, 0)
	regressedSample, err := obs.Observe(t.Context(), false)

	// Assert observation succeeds without failing the turn and retains the high-water step_count in the checkpoint.
	require.NoError(t, err)
	require.False(t, regressedSample.Result.IsPresent())
	var saved checkpoint
	require.NoError(t, json.Unmarshal([]byte(regressedSample.Checkpoint), &saved))
	summary, ok := saved.Summary.Get()
	require.True(t, ok)
	require.Equal(t, int64(5), summary.StepCount)

	// Act by appending the final answer while the summary row remains at step_count=0 and idle.
	const answerRecord = `{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL","content":"audit complete"}` + "\n"
	file, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = file.WriteString(answerRecord)
	require.NoError(t, err)
	require.NoError(t, file.Close())
	_, err = obs.Observe(t.Context(), false)
	require.NoError(t, err)
	finalSample, err := obs.Observe(t.Context(), false)

	// Assert the turn still settles cleanly as completed once the answer is drained.
	require.NoError(t, err)
	require.True(t, finalSample.Idle)
	res, settled := finalSample.Result.Get()
	require.True(t, settled)
	require.NoError(t, res.Failure)
	require.Equal(t, "audit complete", res.Response)
}
