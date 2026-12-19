//go:build integration

package antigravity

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/n-r-w/subfleet/tests/internal/harness"

	"github.com/stretchr/testify/require"
)

// Synthetic Antigravity status markers and input payload emitted by the peer.
const (
	agyWrongResume = ".wrong-resume"
	agyIdle        = "CASCADE_RUN_STATUS_IDLE"
	agyRunning     = "CASCADE_RUN_STATUS_RUNNING"
	agyInputRecord = `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"native UI normalized input"}` + "\n"
)

// RunPeer serves the terminal and native files only through the private fixture wrapper.
func RunPeer(t *testing.T) {
	// Arrange the PTY, presence identity, startup log and managed definition expected by the native CLI.
	root := os.Getenv("AGY_FIXTURE_DIR")
	workingDir, err := os.Getwd()
	require.NoError(t, err)
	cwd, err := filepath.EvalSymlinks(workingDir)
	require.NoError(t, err)
	require.Equal(t, filepath.Dir(cwd), root)
	args := os.Args[slices.Index(os.Args, "--")+1:]
	var workspace struct {
		Trusted []string `json:"trustedWorkspaces"`
	}
	require.NoError(t, json.Unmarshal([]byte(agyArg(args, "--settings")), &workspace))
	require.Equal(t, []string{cwd}, workspace.Trusted)
	require.NoError(t, appendAgyRecord("launch-cwds", cwd+"\n"))
	require.Equal(t, "fixture-model", agyArg(args, "--model"))
	require.Equal(t, "high", agyArg(args, "--effort"))
	require.Equal(t, "plan", agyArg(args, "--mode"))
	require.Equal(t, "literal; value;", agyArg(args, "--fixture-option"))
	definition, err := os.ReadFile(filepath.Join(root, "definitions", agyArg(args, "--agent")+".md"))
	require.NoError(t, err)
	require.Contains(t, string(definition), "Original role evidence.")
	require.Contains(t, string(definition), "read_file")
	require.NotContains(t, string(definition), "write_file")
	digest := sha256.Sum256([]byte(cwd + "\x00" + os.Getenv("SUBFLEET_SESSION_ID")))
	id := hex.EncodeToString(digest[:16])
	path := agyTranscript(root, id)
	resume := agyArg(args, "--resume")
	if resume != "" {
		require.Equal(t, id, resume)
		_, statErr := os.Stat(path)
		require.NoError(t, statErr)
	}
	require.NoError(t, os.WriteFile("conversation", []byte(id), 0o600))
	require.NoError(t, os.WriteFile("auto-update-env", []byte(os.Getenv("AGY_CLI_DISABLE_AUTO_UPDATE")), 0o600))
	require.NoError(t, appendAgyRecord("pids", fmt.Sprintln(os.Getpid())))
	stty := exec.CommandContext(t.Context(), "/bin/stty", "-icanon", "-echo", "min", "1", "time", "0", "-icrnl")
	stty.Stdin = os.Stdin
	output, err := stty.CombinedOutput()
	require.NoError(t, err, "%s", output)
	if _, statErr := os.Stat("startup-exit"); statErr == nil {
		exit, stop := signal.NotifyContext(t.Context(), syscall.SIGUSR1)
		defer stop()
		agyPaneDiagnostic(t, "startup")
		require.NoError(t, os.WriteFile("startup-pid", []byte(strconv.Itoa(os.Getpid())), 0o600))
		<-exit.Done()
		os.Exit(43)
	}
	log := agyArg(args, "--log-file")
	require.NotEmpty(t, log)
	require.NoError(t, os.WriteFile(log, []byte("Experiments refreshed after login\n"), 0o600))
	_, err = fmt.Fprint(os.Stdout, "> \n? for shortcuts\n")
	require.NoError(t, err)

	var presence *os.File
	openPresence := func() {
		if presence != nil {
			return
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		dir := filepath.Join(root, agyNativeDir, "presence")
		require.NoError(t, os.MkdirAll(dir, 0o700))
		lockID := id
		if resume != "" {
			if _, statErr := os.Stat(filepath.Join(root, agyNativeDir, id+agyWrongResume)); statErr == nil {
				lockID = "dead-beef"
			}
		}
		presence, err = os.OpenFile(filepath.Join(dir, lockID+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, presence.Close()) })
	}
	if resume != "" {
		openPresence()
	}

	// Act on literal terminal input with native observations controlled independently of the visible prompt.
	reader := bufio.NewReader(os.Stdin)
	var input strings.Builder
	var holdIdle bool
	for {
		key, err := reader.ReadByte()
		if err != nil {
			return
		}
		switch key {
		case 27:
			require.NoError(t, appendAgyInput("<Escape>"))
			if !holdIdle {
				require.NoError(t, updateAgySummary(t.Context(), root, id, agyIdle, 0))
			}
		case '\r':
			prompt := harness.Task(input.String())
			holdIdle = prompt == "hold interrupt"
			input.Reset()
			openPresence()
			require.NoError(t, appendAgyInput(prompt))
			if prompt == "uncertain" || prompt == "gate" {
				continue
			}
			if prompt == "exit before ack" {
				agyPaneDiagnostic(t, "pending")
				os.Exit(43)
			}
			if prompt == "hold child" {
				startAgyChild(t, false)
			}
			if prompt == "hold detached" {
				startAgyChild(t, true)
			}
			if prompt == "exit with detached" {
				startAgyDetachedOrphan(t)
				require.NoError(t, updateAgySummary(t.Context(), root, id, agyRunning, 0))
				require.NoError(t, appendAgyRecord(path, agyInputRecord))
				os.Exit(0)
			}
			unchanged := strings.HasPrefix(prompt, "unchanged ")
			if !unchanged {
				require.NoError(t, updateAgySummary(t.Context(), root, id, agyRunning, 0))
			}
			if prompt != "drain answer" {
				require.NoError(t, appendAgyRecord(path, agyInputRecord))
			}
			switch prompt {
			case "hold", "hold child", "hold detached", "hold interrupt":
			case "drain answer":
				record := agyInputRecord + agyAnswer("answer racing stop")
				require.NoError(t, appendAgyRecord(path, record))
			case "exit":
				_, err := fmt.Fprintln(os.Stdout, "Native exit: punctuation!\nsecond detail")
				require.NoError(t, err)
				os.Exit(42)
			case "unchanged hold":
			case "failure", "unchanged failure":
				require.NoError(t, appendAgyRecord(
					path,
					`{"type":"ERROR_MESSAGE","source":"SYSTEM","error":"Native error: punctuation!\nsecond detail"}`+"\n",
				))
				if !unchanged {
					require.NoError(t, updateAgySummary(t.Context(), root, id, agyIdle, 0))
				}
			default:
				require.NoError(t, appendAgyRecord(path, agyAnswer(prompt)))
				if !unchanged {
					require.NoError(t, updateAgySummary(t.Context(), root, id, agyIdle, 0))
				}
			}
		default:
			input.WriteByte(key)
		}
	}
}

// agyPaneDiagnostic writes evidence only to the fixture's visible terminal.
func agyPaneDiagnostic(t *testing.T, phase string) {
	t.Helper()
	_, err := fmt.Fprintf(os.Stdout, "\nPrivate %s screen only!\nsecond pane detail\n", phase)
	require.NoError(t, err)
}

// agyArg reads a single native launch option from direct argv.
func agyArg(args []string, name string) string {
	if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

// appendAgyRecord appends bytes without replacing the journal inode.
func appendAgyRecord(path, record string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(record)
	return errors.Join(err, file.Close())
}

// appendAgyInput records the exact delivered bytes, including literal newlines.
func appendAgyInput(prompt string) error { return appendAgyRecord("inputs", quotedAgy(prompt)+"\n") }

// agyAnswer returns a synthetic native planner record.
func agyAnswer(text string) string {
	return fmt.Sprintf(`{"type":"PLANNER_RESPONSE","source":"MODEL","content":%s}`+"\n", quotedAgy(text))
}

// quotedAgy encodes the synthetic text with JSON escapes.
func quotedAgy(text string) string {
	quoted, _ := json.Marshal(text)
	return string(quoted)
}

// openAgySQLite opens the synthetic native status database, never the daemon database.
func openAgySQLite(root string) (*sql.DB, error) {
	return sql.Open(
		"sqlite",
		filepath.Join(root, agyNativeDir, "conversation_summaries.db")+"?_pragma=busy_timeout(1000)",
	)
}

// prepareAgySQLite creates the native schema and leaves a live WAL for peer updates.
func (h *Fixture) prepareAgySQLite(ctx context.Context) error {
	if err := os.Mkdir(filepath.Join(h.dir, agyNativeDir), 0o700); err != nil {
		return err
	}
	db, err := openAgySQLite(h.dir)
	if err != nil {
		return err
	}
	h.t.Cleanup(func() { require.NoError(h.t, db.Close()) })
	const schema = `PRAGMA journal_mode=WAL;
 CREATE TABLE conversation_summaries (
 conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, step_count INTEGER, killed INTEGER)`
	_, err = db.ExecContext(ctx, schema)
	return err
}

// updateAgySummary writes simulated SQLite status independently from the transcript.
func updateAgySummary(ctx context.Context, root, id, status string, notFullyIdle int) (err error) {
	db, err := openAgySQLite(root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if status == "" {
		_, err = db.ExecContext(ctx, "DELETE FROM conversation_summaries WHERE conversation_id=?", id)
		return err
	}
	const upsert = `INSERT INTO conversation_summaries VALUES (?, ?, ?, 1, 0)
 ON CONFLICT(conversation_id) DO UPDATE SET status=excluded.status,not_fully_idle=excluded.not_fully_idle,
 step_count=step_count+CASE WHEN excluded.status='CASCADE_RUN_STATUS_RUNNING' THEN 1 ELSE 0 END`
	_, err = db.ExecContext(ctx, upsert, id, status, notFullyIdle)
	return err
}
