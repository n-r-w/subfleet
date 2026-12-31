package inspection

import (
	"context"
	"database/sql"
	"errors"

	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// Tool columns retain one positional layout while live reads only expose observed facts.
const (
	// Live background evidence must already exist at the observation being replayed.
	taskToolLiveColumns = `coalesce(m.tool_background,0) OR (` + keyedTool + ` AND EXISTS (
 SELECT 1 FROM managed_events k WHERE ` + toolKey + ` AND k.id<=m.id AND k.tool_background=1)),
 coalesce(started_act.cursor,0),0,terminal_act.created_at_ms,coalesce(terminal.tool_failed,0)`
	keyedTool              = `m.tool_id IS NOT NULL AND m.tool_id<>'' AND ` + taskByToolKind
	toolKey                = `k.owner=m.owner AND k.attempt_id=m.attempt_id AND k.tool_id=m.tool_id`
	taskToolHistoryColumns = `coalesce(m.tool_background,0) OR (` + keyedTool + ` AND EXISTS (
 SELECT 1 FROM managed_events k WHERE ` + toolKey + ` AND k.tool_background=1)),
 coalesce(first_act.cursor,0),coalesce((SELECT max(q.cursor) FROM managed_events k
 JOIN session_activity q ON q.managed_event=k.id WHERE ` + keyedTool + ` AND ` + toolKey + `),0),
 terminal_act.created_at_ms,coalesce(terminal.tool_failed,0)`
	taskToolHistoryJoins = `
 LEFT JOIN session_activity first_act ON first_act.cursor=(
 SELECT min(q.cursor) FROM managed_events k JOIN session_activity q ON q.managed_event=k.id
 WHERE ` + keyedTool + ` AND ` + toolKey + `)
 LEFT JOIN managed_events started ON started.id=first_act.managed_event AND first_act.cursor<a.cursor`
	// Only child observations can carry a prior script settlement in live replay.
	taskToolTerminalJoins = `
 LEFT JOIN session_activity terminal_act ON terminal_act.managed_event=(
 SELECT k.id FROM managed_events k JOIN session_activity q ON q.managed_event=k.id
 WHERE ` + keyedTool + ` AND m.kind='tool_call' AND ` + toolKey + ` AND k.kind='tool_result'
 AND (NOT ?2 OR (m.nested_tools IS NOT NULL AND k.id<m.id))
 ORDER BY k.id DESC LIMIT 1)
 LEFT JOIN managed_events terminal ON terminal.id=terminal_act.managed_event`
)

// ReadTaskActivityDetail loads all facts of the addressed tool; projection determines its visibility.
func (s *readSnapshot) ReadTaskActivityDetail(
	ctx context.Context, taskID string, cursor int64,
) (webmonitor.ActivityPage, bool, error) {
	exists, err := taskRootExists(ctx, s.tx, taskID)
	if err != nil || !exists {
		return webmonitor.ActivityPage{}, false, err
	}
	const anchor = `SELECT m.attempt_id,coalesce(m.tool_id,'') FROM session_activity a
 JOIN managed_events m ON m.id=a.managed_event
 WHERE a.task_id=? AND m.owner=a.task_id AND a.cursor=? AND ` + taskByToolKind
	var attempt int64
	var tool string
	if err = s.tx.QueryRowContext(ctx, anchor, taskID, cursor).Scan(&attempt, &tool); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return webmonitor.ActivityPage{}, false, nil
		}
		return webmonitor.ActivityPage{}, false, err
	}
	query := taskSliceQuery(false) + ` AND m.owner=?1 AND ` + taskByToolKind
	args := []any{taskID, false}
	if tool == "" {
		query += ` AND a.cursor=?3`
		args = append(args, cursor)
	} else {
		query += ` AND m.attempt_id=?3 AND m.tool_id=?4`
		args = append(args, attempt, tool)
	}
	page, err := readTaskActivityRows(ctx, s.tx, webmonitor.TaskBatch{
		ID:        taskID,
		Boundary:  0,
		Through:   0,
		Limit:     0,
		Direction: webmonitor.Forward,
		Evidence:  nil,
	}, false, query+` ORDER BY a.cursor`, args...)
	return page, err == nil && len(page.Rows) > 0, err
}
