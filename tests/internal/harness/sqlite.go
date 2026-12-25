//go:build integration

package harness

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"path/filepath"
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

// AcquireSQLDB lends a fresh pool to each sqlcheck step and transfers responsibility for closing it.
func (h *Daemon) AcquireSQLDB(context.Context) (*sql.DB, func() error, error) {
	db, err := h.openCaseDB()
	if err != nil {
		return nil, nil, err
	}
	return db, db.Close, nil
}

// ExecSetupSQL runs a setup statement for a direct Go test.
func (h *Daemon) ExecSetupSQL(ctx context.Context, statement string) error {
	db, err := h.openCaseDB()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, statement)
	return errors.Join(err, db.Close())
}

// ReadSQLite reads an ordered column as strings and rejects NULL observations.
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
