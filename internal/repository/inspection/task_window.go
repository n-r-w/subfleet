package inspection

import (
	"context"

	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TaskItemSpan locates the endpoints of a managed logical item without decoding bodies.
func (s *readSnapshot) TaskItemSpan(
	ctx context.Context, task string, attempt int64, item string, tool bool,
) (span webmonitor.CursorSpan, err error) {
	const base = `SELECT coalesce(min(a.cursor),0),coalesce(max(a.cursor),0)
 FROM managed_events m JOIN session_activity a ON a.managed_event=m.id
 WHERE m.owner=? AND m.attempt_id=? AND `
	const byItem = `m.item_id=? AND (m.kind NOT IN ('tool_call','tool_result','turn_finished')
 OR (m.kind='turn_finished' AND m.body IS NOT NULL))`
	const byTool = `m.tool_id=? AND m.kind IN ('tool_call','tool_result')`
	filter := byItem
	if tool {
		filter = byTool
	}
	err = s.tx.QueryRowContext(ctx, base+filter, task, attempt, item).Scan(&span.First, &span.Last)
	return span, err
}
