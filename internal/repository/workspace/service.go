package workspace

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	projectgroupuc "github.com/n-r-w/subfleet/internal/usecase/projectgroup"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// Service owns the SQLite project and worktree registry.
type Service struct {
	db   *sqlite.Service
	work CheckoutWorkStore
}

// Service implements workspace registry writes and live branch observation.
var (
	_ checkout.Repository               = (*Service)(nil)
	_ projectgroupuc.Repository         = (*Service)(nil)
	_ wsuc.Repository                   = (*Service)(nil)
	_ webmonitor.BranchObservationStore = (*Service)(nil)
)

// New shares the daemon writer and checkout execution inspector.
func New(db *sqlite.Service, work CheckoutWorkStore) *Service {
	return &Service{
		db:   db,
		work: work,
	}
}

// queryer is shared by consistent reader snapshots and writer transactions.
type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// selectMany decodes all projected rows, preserving query and scan errors.
func selectMany[T any](
	ctx context.Context,
	db queryer,
	query string,
	decode func(workspacetx.Scanner) (T, error),
	args ...any,
) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var values []T
	for rows.Next() {
		value, scanErr := decode(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// currentMs supplies timestamps for registry mutations.
func currentMs() int64 { return time.Now().UnixMilli() }

// requireChange distinguishes a rejected state transition from a successful write.
func requireChange(result sql.Result, err, unchanged error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return unchanged
	}
	return nil
}

// replaceNoRows maps a missing entity without swallowing other storage errors.
func replaceNoRows(err, missing error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return missing
	}
	return err
}
