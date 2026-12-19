package inspection

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// KnownDirectories lists distinct recorded physical workspace origins.
func (s *Service) KnownDirectories(ctx context.Context) (_ []string, err error) {
	const query = `SELECT physical_cwd FROM (
 SELECT physical_cwd, initialized_at_ms AS last_used FROM orchestrators
 UNION ALL SELECT o.physical_cwd, a.created_at_ms FROM session_activity a JOIN orchestrators o ON o.id=a.task_id
 UNION ALL SELECT physical_cwd, last_activity_at_ms FROM sessions
 UNION ALL SELECT physical_cwd, updated_at_ms FROM workflow_runs
) WHERE physical_cwd<>''
 GROUP BY physical_cwd ORDER BY MAX(last_used) DESC, physical_cwd ASC`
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

// ReadImage scopes an on-demand image read to its conversation.
func (s *Service) ReadImage(ctx context.Context, owner, part string) ([]byte, error) {
	return viewrow.ReadImage(ctx, s.reader, owner, part)
}

// ReadReceipt resolves a durable receipt and the intent that claimed it.
func (s *Service) ReadReceipt(ctx context.Context, id string) (chat.Intent, chat.Receipt, error) {
	return viewrow.Receipt(s.reader.QueryRowContext(ctx, viewrow.ReceiptQuery, id), id)
}
