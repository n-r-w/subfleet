//go:build integration

package tests

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"

	"github.com/n-r-w/itestkit"
)

// openCaseDB opens an independent connection to the case's committed state.
func openCaseDB(h *harness) (*sql.DB, error) {
	//nolint:exhaustruct_v5 // The SQLite URI sets only the scheme, path and connection options.
	dsn := url.URL{
		Scheme:   "file",
		Path:     filepath.Join(h.dir, "state", "subfleet.db"),
		RawQuery: "mode=rw&_pragma=busy_timeout(5000)",
	}
	return sql.Open("sqlite", dsn.String())
}

// execSQLite installs or removes a fault on the test-owned database.
func execSQLite(ctx context.Context, h *harness, in struct {
	SQL string `json:"sql"`
},
) (any, error) {
	db, err := openCaseDB(h)
	if err != nil {
		return nil, err
	}
	_, err = db.ExecContext(ctx, in.SQL)
	return nil, errors.Join(err, db.Close())
}

// readSQLite reads an ordered column of committed observations from the case database.
func readSQLite(ctx context.Context, h *harness, in struct {
	SQL string `json:"sql"`
},
) (_ any, err error) {
	db, err := openCaseDB(h)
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

// checkSQLite lets a case wait for an ordered committed result rather than sleep for a write.
func checkSQLite(ctx context.Context, h *harness, in struct {
	SQL      string          `json:"sql"`
	Expected json.RawMessage `json:"expected"`
},
) (any, error) {
	actual, err := readSQLite(ctx, h, struct {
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

// observeCredential ties an API bearer to its committed verifier without including the bearer in the result.
func observeCredential(ctx context.Context, h *harness, in struct {
	Token string `json:"token"`
},
) (_ any, err error) {
	db, err := openCaseDB(h)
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
