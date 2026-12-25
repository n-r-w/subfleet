//go:build integration

package harness

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"net/url"
	"path/filepath"

	"github.com/n-r-w/itestkit/v2"
)

// openCaseDB opens an independent connection to the case's committed state.
func (h *Daemon) openCaseDB() (*sql.DB, error) {
	//nolint:exhaustruct_v5 // The SQLite URI sets only the scheme, path and connection options.
	dsn := url.URL{
		Scheme:   "file",
		Path:     filepath.Join(h.StateDir(), "subfleet.db"),
		RawQuery: "mode=rw&_pragma=busy_timeout(5000)",
	}
	return sql.Open("sqlite", dsn.String())
}

// SQLiteExec describes fixture SQL with optional bound values.
type SQLiteExec struct {
	SQL  string `json:"sql"`  // SQL statement or fixture script.
	Args []any  `json:"args"` // Values supplied to statement placeholders.
}

// ExecSQLite installs or removes a fault on the test-owned database.
func (h *Daemon) ExecSQLite(ctx context.Context, in SQLiteExec) (any, error) {
	db, err := h.openCaseDB()
	if err != nil {
		return nil, err
	}
	_, err = db.ExecContext(ctx, in.SQL, in.Args...)
	return nil, errors.Join(err, db.Close())
}

// ReadSQLite reads an ordered column of committed observations from the case database.
func (h *Daemon) ReadSQLite(ctx context.Context, in struct {
	SQL string `json:"sql"`
},
) (_ any, err error) {
	db, err := h.openCaseDB()
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	rows, err := db.QueryContext(ctx, in.SQL)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := make([]any, 0)
	for rows.Next() {
		var value string
		if err = rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return map[string]any{"values": values}, rows.Err()
}

// CheckSQLite lets a case wait for an ordered committed result rather than sleep for a write.
func (h *Daemon) CheckSQLite(ctx context.Context, in struct {
	SQL      string         `json:"sql"`
	Expected jsontext.Value `json:"expected"`
},
) (any, error) {
	actual, err := h.ReadSQLite(ctx, struct {
		SQL string `json:"sql"`
	}{SQL: in.SQL})
	if err != nil {
		return nil, err
	}
	expected, err := itestkit.DecodeExpectedJSON(in.Expected)
	if err != nil {
		return nil, err
	}
	return actual, itestkit.MatchExpectedJSON(expected, actual, itestkit.MatchModeExact)
}

// ObserveCredential ties an API bearer to its committed verifier without including the bearer in the result.
func (h *Daemon) ObserveCredential(ctx context.Context, in struct {
	Token string `json:"token"`
},
) (_ any, err error) {
	db, err := h.openCaseDB()
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	digest := sha256.Sum256([]byte(in.Token))
	const observe = `SELECT coalesce((SELECT id FROM orchestrators WHERE token_hash = ?), ''),
		EXISTS(SELECT 1 FROM orchestrators WHERE token_hash = ?)`
	var owner string
	var rawStored bool
	if err := db.QueryRowContext(ctx, observe, hex.EncodeToString(digest[:]), in.Token).
		Scan(&owner, &rawStored); err != nil {
		return nil, err
	}
	return map[string]any{"owner": owner, "raw_stored": rawStored}, nil
}
