package inspection

import (
	"context"
	"errors"
)

// readHistoryCursors scans a cursor-only query without decoding activity or payloads.
func readHistoryCursors(ctx context.Context, tx dbtx, statement string, args ...any) (_ []int64, err error) {
	rows, err := tx.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var cursors []int64
	for rows.Next() {
		var cursor int64
		if scanErr := rows.Scan(&cursor); scanErr != nil {
			return nil, scanErr
		}
		cursors = append(cursors, cursor)
	}
	return cursors, rows.Err()
}
