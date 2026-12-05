package antigravity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // Register the SQLite driver for read-only native status queries.
)

const (
	idleStatus    = "CASCADE_RUN_STATUS_IDLE"    // idleStatus identifies an idle native run.
	runningStatus = "CASCADE_RUN_STATUS_RUNNING" // runningStatus identifies foreground native work.
)

// summary contains the native SQLite evidence needed for attribution and idle detection.
type summary struct {
	Status       string `json:"status"`
	NotFullyIdle int    `json:"not_fully_idle"`
	StepCount    int64  `json:"step_count"`
	Killed       int    `json:"killed"`
}

// idle reports that both the foreground and background are idle.
func (s summary) idle() bool { return s.Status == idleStatus && s.NotFullyIdle == 0 }

// busy reports foreground or background work.
func (s summary) busy() bool { return s.Status == runningStatus || s.NotFullyIdle > 0 }

// Idle samples whether this conversation can accept a new turn without overlapping work.
func (Profile) Idle(ctx context.Context, dataDir, id string) (bool, error) {
	row, found, err := readSummary(ctx, dataDir, id)
	return found && row.idle(), err
}

// readSummary reads native SQLite without creating files or changing journals.
func readSummary(ctx context.Context, dataDir, id string) (summary, bool, error) {
	const name = "conversation_summaries.db"
	path := filepath.Join(dataDir, name)
	if exists, err := fileExists(path); err != nil || !exists {
		return summary{}, false, err
	}
	wal, err := walPresent(path)
	if err != nil {
		return summary{}, false, err
	}
	row, found, err := querySummary(ctx, path, id, wal)
	if wal || err != nil {
		return row, found, err
	}
	// If the writer opened a WAL while reading, the immutable sample may be stale.
	if nowLive, checkErr := walPresent(path); nowLive || checkErr != nil {
		if checkErr != nil {
			return summary{}, false, checkErr
		}
		return querySummary(ctx, path, id, true)
	}
	return row, found, nil
}

// fileExists distinguishes an absent native file from a file that cannot be observed.
func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// walPresent reports whether the existing database has a live write-ahead log and shared index.
func walPresent(path string) (bool, error) {
	wal, err := fileExists(path + "-wal")
	if err != nil || !wal {
		return false, err
	}
	return fileExists(path + "-shm")
}

// querySummary reads one exact conversation from the native database using the installed SQLite driver.
func querySummary(ctx context.Context, path, id string, live bool) (_ summary, _ bool, err error) {
	const readOnly, immutable = "mode=ro&_pragma=busy_timeout(500)", "&immutable=1"
	query := readOnly
	if !live {
		query += immutable
	}
	//nolint:exhaustruct_v5 // The SQLite URI sets only the scheme, path and connection options.
	dsn := url.URL{
		Scheme:   "file",
		Path:     path,
		RawQuery: query,
	}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return summary{}, false, fmt.Errorf("open Antigravity conversation summary: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	const selectRow = `SELECT status, not_fully_idle, step_count, killed
 FROM conversation_summaries WHERE conversation_id=?`
	var row summary
	err = db.QueryRowContext(ctx, selectRow, id).Scan(&row.Status, &row.NotFullyIdle, &row.StepCount, &row.Killed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return summary{}, false, nil
	case err != nil:
		return summary{}, false, fmt.Errorf("read Antigravity conversation %q summary: %w", id, err)
	case row.NotFullyIdle < 0 || row.StepCount < -1 || row.Killed < 0:
		return summary{}, false, fmt.Errorf("invalid Antigravity conversation %q summary: %+v", id, row)
	}
	return row, true, nil
}
