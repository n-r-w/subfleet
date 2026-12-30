package inspection

import (
	"context"
	"database/sql"
	"errors"

	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// dbtx is the query surface shared by the read pool and a pinned SQLite transaction.
type dbtx interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// readSnapshot pins all queries of one timeline window to the same SQLite view.
type readSnapshot struct {
	tx *sql.Tx
}

// Verify that the pinned reader implements the Workbench snapshot port.
var _ webmonitor.SessionReadSnapshot = (*readSnapshot)(nil)

// WithReadSnapshot guarantees all callback reads share one pool checkout and one committed snapshot.
func (s *Service) WithReadSnapshot(ctx context.Context, read func(webmonitor.SessionReadSnapshot) error) error {
	return s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error { return read(snapshot) })
}

// withReadSnapshot shares the same transaction mechanics with internal query projections.
func (s *Service) withReadSnapshot(ctx context.Context, read func(*readSnapshot) error) (err error) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelDefault,
		ReadOnly:  true,
	})
	if err != nil {
		return err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, rollbackErr)
		}
	}()
	return read(&readSnapshot{tx: tx})
}
