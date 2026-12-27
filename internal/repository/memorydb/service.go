// Package memorydb stores the disposable session memory index.
package memorydb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite" // Register the SQLite database/sql driver.

	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// SQLite connection settings apply independently of the durable daemon database.
const (
	databaseFile  = "memory.db"
	driverName    = "sqlite"
	stateDirMode  = 0o700
	commonOptions = "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	writerOptions = commonOptions + "&_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	readerOptions = commonOptions + "&_pragma=query_only(1)"
	maxReaders    = 4
	walSuffix     = "-wal"
	shmSuffix     = "-shm"
)

// Service owns the index pools and keeps them stable until in-flight operations finish.
type Service struct {
	// path locates the rebuildable SQLite file.
	path string
	// mu excludes pool replacement from all index operations.
	mu sync.RWMutex
	// writer serializes transactions on a single connection.
	writer *sql.DB
	// reader serves concurrent query-only operations.
	reader *sql.DB
	// storageErr is the original failure chain from opening or recreating the index.
	storageErr error
}

// Verify the index implements the consumer's storage boundary.
var _ memory.IndexStore = (*Service)(nil)

// New opens the derived index, retaining the original failure if it cannot be used.
func New(ctx context.Context, stateDir string) *Service {
	s := &Service{
		path:       filepath.Join(stateDir, databaseFile),
		mu:         sync.RWMutex{},
		writer:     nil,
		reader:     nil,
		storageErr: nil,
	}
	s.storageErr = s.open(ctx)
	return s
}

// StorageError reports why the index is degraded, if applicable.
func (s *Service) StorageError() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.storageErr
}

// Recreate replaces only the derived index files, waiting for current operations to finish.
func (s *Service) Recreate(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	// Once replacement starts, complete it even if the generation is invalidated.
	s.storageErr = s.recreate(context.WithoutCancel(ctx))
	return s.storageErr
}

// Close releases the index pools after any active operations finish.
func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closePools()
}

// recreate discards the previous pool and files before trying a fresh open.
func (s *Service) recreate(ctx context.Context) error {
	if err := s.closePools(); err != nil {
		return err
	}
	for _, path := range []string{s.path, s.path + walSuffix, s.path + shmSuffix} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove derived index file %q: %w", path, err)
		}
	}
	return s.open(ctx)
}

// open publishes the pools only after migrations and the reader connection succeed.
func (s *Service) open(ctx context.Context) error {
	path, err := filepath.Abs(s.path)
	if err != nil {
		return fmt.Errorf("resolve derived index path: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(path), stateDirMode); err != nil {
		return fmt.Errorf("create derived index directory: %w", err)
	}
	dsn := url.URL{
		Scheme:      "file",
		Path:        filepath.ToSlash(path),
		RawQuery:    writerOptions,
		Opaque:      "",
		User:        nil,
		Host:        "",
		Fragment:    "",
		RawPath:     "",
		RawFragment: "",
		ForceQuery:  false,
		OmitHost:    false,
	}
	writer, err := sql.Open(driverName, dsn.String())
	if err != nil {
		return fmt.Errorf("open derived index writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	if migrateErr := migrate(ctx, writer); migrateErr != nil {
		return errors.Join(migrateErr, writer.Close())
	}
	dsn.RawQuery = readerOptions
	reader, err := sql.Open(driverName, dsn.String())
	if err != nil {
		return errors.Join(fmt.Errorf("open derived index reader: %w", err), writer.Close())
	}
	reader.SetMaxOpenConns(maxReaders)
	if pingErr := reader.PingContext(ctx); pingErr != nil {
		return errors.Join(fmt.Errorf("connect derived index reader: %w", pingErr), reader.Close(), writer.Close())
	}
	s.writer, s.reader = writer, reader
	return nil
}

// closePools releases the pools and clears their references under the exclusive lock.
func (s *Service) closePools() error {
	if s.reader == nil {
		return nil
	}
	err := errors.Join(s.reader.Close(), s.writer.Close())
	s.reader, s.writer = nil, nil
	if err != nil {
		return fmt.Errorf("close derived index pools: %w", err)
	}
	return nil
}

// poolError checks index availability while the caller holds the lock.
func (s *Service) poolError() error {
	if s.storageErr != nil {
		return s.storageErr
	}
	if s.reader == nil {
		return sql.ErrConnDone
	}
	return nil
}

// transact runs a single writer operation while keeping the current pools alive.
func (s *Service) transact(ctx context.Context, write func(*sql.Tx) error) (err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if poolErr := s.poolError(); poolErr != nil {
		return poolErr
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin derived index write: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("roll back derived index write: %w", rollbackErr))
		}
	}()
	if writeErr := write(tx); writeErr != nil {
		return writeErr
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit derived index write: %w", err)
	}
	return nil
}
