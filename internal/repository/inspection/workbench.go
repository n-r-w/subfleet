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
 SELECT o.physical_cwd, max(o.initialized_at_ms,coalesce((
  SELECT max(a.created_at_ms) FROM session_activity a WHERE a.task_id=o.id AND a.managed_event IS NOT NULL
 ),0)) AS last_used FROM orchestrators o WHERE o.parent_session_id IS NULL
 UNION ALL SELECT physical_cwd, updated_at_ms FROM workflow_runs WHERE session_id IS NULL AND orchestrator_id IS NULL
 UNION ALL SELECT p.root_path, p.updated_at_ms FROM projects p
 WHERE p.explicit=1 OR p.setup_script IS NOT NULL OR EXISTS(SELECT 1 FROM worktrees w WHERE w.project_key=p.key)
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
func (s *Service) ReadImage(ctx context.Context, owner, part string) (chat.ImageBlob, error) {
	return viewrow.ReadImage(ctx, s.reader, owner, part)
}

// ReadReceipt resolves a durable receipt and the intent that claimed it.
func (s *Service) ReadReceipt(ctx context.Context, id string) (chat.Intent, chat.Receipt, error) {
	return viewrow.Receipt(s.reader.QueryRowContext(ctx, viewrow.ReceiptQuery, id), id)
}
