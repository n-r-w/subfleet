package inspection

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// KnownDirectories lists distinct recorded physical workspace origins.
func (s *Service) KnownDirectories(ctx context.Context) (_ []string, err error) {
	const query = `SELECT physical_cwd FROM orchestrators WHERE physical_cwd<>''
 UNION SELECT physical_cwd FROM sessions WHERE physical_cwd<>''
 UNION SELECT physical_cwd FROM workflow_runs WHERE physical_cwd<>'' ORDER BY 1`
	rows, err := s.reader.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	dirs := []string{}
	for rows.Next() {
		var path string
		if scanErr := rows.Scan(&path); scanErr != nil {
			return nil, scanErr
		}
		dirs = append(dirs, path)
	}
	return dirs, rows.Err()
}

// ReadReceipt resolves a durable receipt and the intent that claimed it.
func (s *Service) ReadReceipt(ctx context.Context, id string) (chat.Intent, chat.Receipt, error) {
	return viewrow.Receipt(s.reader.QueryRowContext(ctx, viewrow.ReceiptQuery, id), id)
}
