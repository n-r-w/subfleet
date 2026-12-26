//go:build integration

package observation

import (
	"database/sql"
	"encoding/binary"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestAcknowledgmentWaitsForCompleteRecord observes an oversized input split across polls and the next record.
func TestAcknowledgmentWaitsForCompleteRecord(t *testing.T) {
	t.Parallel()
	// Arrange an observer before the native writer adds any input.
	const id = "abcd1234"
	data := t.TempDir()
	log := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(log), 0o700))
	observer, err := Begin(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, "")
	require.NoError(t, err)
	file, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, file.Close()) })
	const blank = " \r\n"
	const recordTerminator = "\r\n"
	const following = `{"type":"PLANNER_RESPONSE","source":"MODEL","content":"next answer"}` + "\n"
	record := `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"` + strings.Repeat("é", 8<<20) + `"}`
	_, err = file.WriteString(blank + record)
	require.NoError(t, err)

	// Act by sampling the actual file before allowing the writer to append a newline.
	before, err := observer.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	// Assert the complete JSON object alone did not acknowledge input.
	require.Empty(t, before)

	// Act by finishing the record and publishing the next record before sampling again.
	_, err = file.WriteString(recordTerminator + following)
	require.NoError(t, err)
	after, err := observer.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	// Assert the checkpoint includes the blank line and CRLF but leaves the following record unread.
	var accepted checkpoint
	require.NoError(t, json.Unmarshal([]byte(after), &accepted))
	require.Equal(t, id, accepted.ID)
	require.Equal(t, int64(len(blank)+len(record)+len(recordTerminator)), accepted.Offset)
	require.Equal(t, accepted.Offset+int64(len(following)), accepted.Size)

	// Act by observing progress after acknowledgment.
	sample, err := observer.Observe(t.Context(), false)
	require.NoError(t, err)
	// Assert the next answer is delivered and advances the cursor exactly to the end of the file.
	require.Len(t, sample.Progress, 1)
	require.Equal(t, execution.Text, sample.Progress[0].Kind)
	require.Equal(t, "next answer", sample.Progress[0].Text)
	var observed checkpoint
	require.NoError(t, json.Unmarshal([]byte(sample.Checkpoint), &observed))
	require.Equal(t, accepted.Size, observed.Offset)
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

	obs, err := Begin(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, "")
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

	// Assert the terminal error settles as a failure and attaches one diagnostic to settlement-only progress.
	require.True(t, first.Idle)
	res, ok := first.Result.Get()
	require.True(t, ok)
	require.EqualError(t, res.Failure, errText)
	require.Empty(t, first.Progress)
	require.Len(t, res.Progress, 1)
	require.Equal(t, execution.Diagnostic, res.Progress[0].Kind)
	require.Equal(t, errText, res.Progress[0].Text)
	require.Empty(t, second.Progress)

	// Arrange a second turn starting at step 2 after the prior turn's step 1 error.
	nextObs, err := Begin(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, first.Checkpoint)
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

	obs, err := Begin(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, "")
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
	restored, err := Restore(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, sample.Checkpoint, true)
	require.NoError(t, err)
	afterRestart, err := restored.Observe(t.Context(), false)
	require.NoError(t, err)

	// Assert the diagnostic is emitted without settling either the live turn or a restored interrupted drain.
	require.Len(t, sample.Progress, 1)
	require.Equal(t, execution.Diagnostic, sample.Progress[0].Kind)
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

	obs, err := Begin(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, "")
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

// TestObservePartialTextOverriddenByNewerTerminalDBError verifies SCN.04 settles as failed without partial text.
func TestObservePartialTextOverriddenByNewerTerminalDBError(t *testing.T) {
	t.Parallel()

	// Arrange a turn that emits partial assistant text at step 1 and then a DB-only terminal error at step 2.
	const id = "ab12cd34"
	const errText = "RESOURCE_EXHAUSTED: quota exceeded"
	data := t.TempDir()
	transcriptPath := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(transcriptPath), 0o700))

	obs, err := Begin(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, "")
	require.NoError(t, err)
	const records = `{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"write report"}` + "\n" +
		`{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL","content":"Partial draft..."}` + "\n"
	require.NoError(t, os.WriteFile(transcriptPath, []byte(records), 0o600))
	_, err = obs.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	seedSummaryDB(t, data, id, "CASCADE_RUN_STATUS_IDLE", 0, 3)
	seedTerminalErrorStep(t, data, id, 2, true, errText)

	// Act by observing the idle conversation with partial text and a newer DB terminal error.
	settledSample, err := obs.Observe(t.Context(), false)
	require.NoError(t, err)

	// Assert the newer DB terminal error overrides partial assistant text and settles as failed with empty response.
	require.True(t, settledSample.Idle)
	res, ok := settledSample.Result.Get()
	require.True(t, ok)
	require.Empty(t, res.Response)
	require.EqualError(t, res.Failure, errText)
	require.False(t, res.NonResumable)
	require.Len(t, res.Progress, 1)
	require.Equal(t, execution.Diagnostic, res.Progress[0].Kind)
	require.Equal(t, errText, res.Progress[0].Text)
}

// seedRichErrorStep writes a CortexErrorDetails protobuf row with full_error, details, and structured_error_parts.
func seedRichErrorStep(t *testing.T, dataDir, id string, idx int64, fullErr, details, partURL string) {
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
	if fullErr != "" {
		body = binary.AppendUvarint(body, 3<<3|2)
		body = binary.AppendUvarint(body, uint64(len(fullErr)))
		body = append(body, fullErr...)
	}
	if details != "" {
		body = binary.AppendUvarint(body, 5<<3|2)
		body = binary.AppendUvarint(body, uint64(len(details)))
		body = append(body, details...)
	}
	if partURL != "" {
		var part []byte
		part = binary.AppendUvarint(part, 4<<3|2)
		part = binary.AppendUvarint(part, uint64(len(partURL)))
		part = append(part, partURL...)
		body = binary.AppendUvarint(body, 8<<3|2)
		body = binary.AppendUvarint(body, uint64(len(part)))
		body = append(body, part...)
	}
	var errMsg []byte
	errMsg = binary.AppendUvarint(errMsg, 3<<3|2)
	errMsg = binary.AppendUvarint(errMsg, uint64(len(body)))
	errMsg = append(errMsg, body...)
	errMsg = binary.AppendUvarint(errMsg, 5<<3|0)
	errMsg = binary.AppendUvarint(errMsg, 1)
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

// TestObserveEnrichesValidationURLAndPoisonedLogTail verifies DB enrichment, Killed finalization, and log isolation.
func TestObserveEnrichesValidationURLAndPoisonedLogTail(t *testing.T) {
	t.Parallel()

	// Arrange a conversation with a private launch log holding a stale pre-turn validation_url.
	const id = "f00d1234"
	const staleURL = "https://accounts.google.com/stale-prior-turn"
	const verifyURL = "https://accounts.google.com/verify?session=live"
	data := t.TempDir()
	launchLog := filepath.Join(data, "sf-launch.log")
	require.NoError(t, os.WriteFile(
		launchLog,
		[]byte(`{"reason":"VALIDATION_REQUIRED","validation_url":"`+staleURL+`"}`+"\n"),
		0o600,
	))
	transcriptPath := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(transcriptPath), 0o700))

	// Act (Turn 1): terse JSONL ERROR_MESSAGE at step 1 followed by non-error step 2 in DB, enriched from ErrorStep.
	obs1, err := Begin(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        launchLog,
	}, "")
	require.NoError(t, err)
	const turn1Records = `{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"hello"}` + "\n" +
		`{"step_index":1,"type":"ERROR_MESSAGE","source":"SYSTEM","status":"DONE",` +
		`"error":"Account verification required"}` + "\n"
	require.NoError(t, os.WriteFile(transcriptPath, []byte(turn1Records), 0o600))
	_, err = obs1.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	seedSummaryDB(t, data, id, "CASCADE_RUN_STATUS_IDLE", 0, 3)
	seedRichErrorStep(t, data, id, 1, "VALIDATION_REQUIRED: verify your account", "", verifyURL)
	db, err := sql.Open("sqlite", filepath.Join(data, "conversations", id+".db"))
	require.NoError(t, err)
	_, err = db.ExecContext(
		t.Context(),
		`INSERT INTO steps (idx, step_type, status, step_payload) VALUES (2, 20, 3, NULL)`,
	)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	settledTurn1, err := obs1.Observe(t.Context(), false)
	require.NoError(t, err)
	require.Empty(t, settledTurn1.Progress)

	// Assert Turn 1 remains resumable, carries the DB verification URL, and ignores the stale pre-turn log URL.
	res1, ok := settledTurn1.Result.Get()
	require.True(t, ok)
	require.False(t, res1.NonResumable)
	require.ErrorContains(t, res1.Failure, "Account verification required")
	require.ErrorContains(t, res1.Failure, "VALIDATION_REQUIRED")
	require.ErrorContains(t, res1.Failure, "Verification URL: "+verifyURL)
	require.NotContains(t, res1.Failure.Error(), staleURL)
	require.Len(t, res1.Progress, 1)
	require.Equal(t, execution.Diagnostic, res1.Progress[0].Kind)
	require.Equal(t, res1.Failure.Error(), res1.Progress[0].Text)

	// Act (Turn 2): poisoned-session error written to launch log after Turn 2 Begin while marked killed.
	obs2, err := Begin(t.Context(), Context{
		DataDir:        data,
		ConversationID: id,
		LogPath:        launchLog,
	}, settledTurn1.Checkpoint)
	require.NoError(t, err)
	f, err := os.OpenFile(transcriptPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(`{"step_index":3,"type":"USER_INPUT","source":"USER_EXPLICIT","content":"continue"}` + "\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	_, err = obs2.Acknowledge(t.Context(), id)
	require.NoError(t, err)

	lf, err := os.OpenFile(launchLog, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = lf.WriteString("ERROR executor: INVALID_THINKING_SIGNATURE detected on turn 2\n")
	require.NoError(t, err)
	require.NoError(t, lf.Close())

	summaryDB, err := sql.Open("sqlite", filepath.Join(data, "conversation_summaries.db"))
	require.NoError(t, err)
	_, err = summaryDB.ExecContext(
		t.Context(),
		`UPDATE conversation_summaries SET status='CASCADE_RUN_STATUS_RUNNING', killed=1 WHERE conversation_id=?`,
		id,
	)
	require.NoError(t, err)
	require.NoError(t, summaryDB.Close())

	killedSample, err := obs2.Observe(t.Context(), false)
	require.NoError(t, err)

	// Assert Killed path runs unified failure finalization, marks NonResumable, and ignores the stale URL.
	res2, ok := killedSample.Result.Get()
	require.True(t, ok)
	require.True(t, res2.NonResumable)
	require.ErrorContains(t, res2.Failure, "INVALID_THINKING_SIGNATURE")
	require.ErrorContains(t, res2.Failure, "cannot be resumed")
	require.NotContains(t, res2.Failure.Error(), staleURL)
	require.Len(t, res2.Progress, 1)
	require.Equal(t, execution.Diagnostic, res2.Progress[0].Kind)
}
