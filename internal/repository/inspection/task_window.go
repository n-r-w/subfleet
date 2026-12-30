package inspection

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// Managed identity predicates also delimit the spans that can cross a seek boundary.
const (
	taskByToolKind = `m.kind IN ('tool_call','tool_result')`
	taskByItemKind = `(NOT (` + taskByToolKind + `) AND (m.kind!='turn_finished' OR m.body IS NOT NULL))`
)

// ReadTaskItemSpans lists multi-cursor item bounds, ordered by their first cursor.
func (s *readSnapshot) ReadTaskItemSpans(ctx context.Context, task string) (_ []webmonitor.TaskItemSpan, err error) {
	// Only identity columns and settlement body presence participate. No body values are loaded.
	const statement = `SELECT min(a.cursor),max(a.cursor),` + taskByToolKind + `
 FROM managed_events m JOIN session_activity a ON a.managed_event=m.id
 WHERE m.owner=? AND m.attempt_id<>0 AND (
 (` + taskByToolKind + ` AND m.tool_id<>'') OR (` + taskByItemKind + ` AND m.item_id<>''))
 GROUP BY m.attempt_id, ` + taskByToolKind + `, CASE WHEN ` + taskByToolKind + ` THEN m.tool_id ELSE m.item_id END
 HAVING min(a.cursor)<max(a.cursor) ORDER BY 1`
	rows, err := s.tx.QueryContext(ctx, statement, task)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var spans []webmonitor.TaskItemSpan
	for rows.Next() {
		var span webmonitor.TaskItemSpan
		if scanErr := rows.Scan(&span.First, &span.Last, &span.IsTool); scanErr != nil {
			return nil, scanErr
		}
		spans = append(spans, span)
	}
	return spans, rows.Err()
}

// TaskItemSpan locates the endpoints of a managed logical item without decoding bodies.
func (s *readSnapshot) TaskItemSpan(
	ctx context.Context, task string, attempt int64, item string, tool bool,
) (span webmonitor.CursorSpan, err error) {
	const base = `SELECT coalesce(min(a.cursor),0),coalesce(max(a.cursor),0)
 FROM managed_events m JOIN session_activity a ON a.managed_event=m.id
 WHERE m.owner=? AND m.attempt_id=? AND `
	const byItem = `m.item_id=? AND ` + taskByItemKind
	const byTool = `m.tool_id IS NOT NULL AND m.tool_id=? AND ` + taskByToolKind
	filter := byItem
	if tool {
		filter = byTool
	}
	err = s.tx.QueryRowContext(ctx, base+filter, task, attempt, item).Scan(&span.First, &span.Last)
	return span, err
}
