package inspection

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// nestedParent identifies one native invocation within a task snapshot.
type nestedParent struct {
	attempt int64  // Managed attempt that issued the script.
	id      string // Native tool call ID.
}

// nestedAnchors selects one source cursor per invocation and every row it updates.
func nestedAnchors(timeline []webmonitor.ActivityRow) (anchors []int64, positions map[nestedParent][]int) {
	positions = make(map[nestedParent][]int)
	for i := range timeline {
		row := &timeline[i]
		item, ok := row.Chat.Get()
		if !ok || item.ToolID == "" {
			continue
		}
		key := nestedParent{
			attempt: item.AttemptID,
			id:      item.ToolID,
		}
		if len(positions[key]) == 0 {
			anchors = append(anchors, row.Cursor)
		}
		positions[key] = append(positions[key], i)
	}
	return anchors, positions
}

// projectNestedTools reads child evidence once per parent even when a window contains many updates.
func projectNestedTools(ctx context.Context, tx dbtx, timeline []webmonitor.ActivityRow, live bool) (err error) {
	anchors, positions := nestedAnchors(timeline)
	if len(anchors) == 0 {
		return nil
	}
	ids, err := json.Marshal(anchors)
	if err != nil {
		return err
	}
	const query = `SELECT m.attempt_id,m.tool_id,q.cursor,k.nested_tools
 FROM json_each(?) j JOIN session_activity a ON a.cursor=j.value
 JOIN managed_events m ON m.id=a.managed_event
 JOIN managed_events k ON ` + toolKey + `
 JOIN session_activity q ON q.managed_event=k.id
 WHERE k.nested_tools IS NOT NULL ORDER BY q.cursor`
	rows, err := tx.QueryContext(ctx, query, string(ids))
	if err != nil {
		return fmt.Errorf("load nested tool observations: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	snapshots := make(map[nestedParent]execution.NestedTools)
	for rows.Next() {
		var key nestedParent
		var cursor int64
		var data []byte
		if scanErr := rows.Scan(&key.attempt, &key.id, &cursor, &data); scanErr != nil {
			return scanErr
		}
		var children execution.NestedTools
		if decodeErr := json.Unmarshal(data, &children); decodeErr != nil {
			return fmt.Errorf("decode child tools at cursor %d: %w", cursor, decodeErr)
		}
		// Live replay cannot reveal later completions. History uses the entire pinned snapshot.
		if live {
			for len(positions[key]) > 0 && timeline[positions[key][0]].Cursor < cursor {
				attachNestedTools(&timeline[positions[key][0]], snapshots[key])
				positions[key] = positions[key][1:]
			}
		}
		for _, child := range children {
			snapshots[key] = snapshots[key].Apply(child)
		}
	}
	for key, tools := range snapshots {
		for _, i := range positions[key] {
			attachNestedTools(&timeline[i], tools)
		}
	}
	return rows.Err()
}

// attachNestedTools updates only the nested projection, leaving the script result intact.
func attachNestedTools(row *webmonitor.ActivityRow, tools execution.NestedTools) {
	item := row.Chat.OrEmpty()
	item.NestedTools = tools
	row.Chat = mo.Some(item)
}
