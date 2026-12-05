// Package session persists orchestrator state in SQLite.
package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // Register the SQLite database/sql driver.

	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	// databaseFile is the SQLite file inside the daemon state directory.
	databaseFile = "subfleet.db"

	// driverName selects the SQLite database/sql driver.
	driverName = "sqlite"

	// stateDirMode gives only the daemon owner access to newly created state directories.
	stateDirMode = 0o700

	// writerOptions apply on each connection, in SQLite PRAGMA order.
	writerOptions = "_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)"
	// readerOptions apply to separate query-only connections.
	readerOptions = "_pragma=busy_timeout(5000)&_pragma=query_only(1)&_pragma=foreign_keys(1)"
	// maxReaders bounds concurrent SQLite read connections on the local daemon.
	maxReaders = 4
)

// Service owns the serialized SQLite writer and concurrent read pool.
type Service struct {
	writer *sql.DB
	reader *sql.DB
}

// Service provides durable orchestrator storage to the session use case.
var (
	_ session.SessionRepository       = (*Service)(nil)
	_ operator.SessionQueryRepository = (*Service)(nil)
)

// New opens and migrates daemon state before callers can use it.
func New(ctx context.Context, stateDir string) (*Service, error) {
	if err := os.MkdirAll(stateDir, stateDirMode); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	//nolint:exhaustruct_v5 // The SQLite file URI uses only its scheme, absolute path and query.
	dsn := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(filepath.Join(stateDir, databaseFile)),
		RawQuery: writerOptions,
	}
	writer, err := sql.Open(driverName, dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	s := &Service{
		writer: writer,
		reader: nil,
	}
	if migrationErr := s.migrate(ctx); migrationErr != nil {
		return nil, errors.Join(migrationErr, writer.Close())
	}
	dsn.RawQuery = readerOptions
	reader, err := sql.Open(driverName, dsn.String())
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open SQLite reader: %w", err), writer.Close())
	}
	reader.SetMaxOpenConns(maxReaders)
	if pingErr := reader.PingContext(ctx); pingErr != nil {
		return nil, errors.Join(fmt.Errorf("connect SQLite reader: %w", pingErr), reader.Close(), writer.Close())
	}
	s.reader = reader
	return s, nil
}

// Close releases both daemon SQLite pools.
func (s *Service) Close() error {
	if err := errors.Join(s.reader.Close(), s.writer.Close()); err != nil {
		return fmt.Errorf("close SQLite state: %w", err)
	}
	return nil
}

// transact returns success only after the supplied write transaction commits.
func (s *Service) transact(ctx context.Context, write func(*sql.Tx) error) (err error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin SQLite write: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("roll back SQLite write: %w", rollbackErr))
		}
	}()
	if writeErr := write(tx); writeErr != nil {
		return writeErr
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return fmt.Errorf("commit SQLite write: %w", commitErr)
	}
	return nil
}
