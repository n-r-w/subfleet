package inspection

import (
	"context"
	"database/sql"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	policy "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/repository/workflow/eventrow"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// ReadSuggestionConversation pins current root metadata and the activity suffix to one snapshot.
func (s *Service) ReadSuggestionConversation(
	ctx context.Context, chatID string, after int64,
) (memory.SuggestionConversation, error) {
	var out memory.SuggestionConversation
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		root, err := snapshot.memoryRoot(ctx, chatID)
		if err != nil {
			return err
		}
		meta, ok := root.Get()
		if !ok {
			return policy.ErrTargetNotFound
		}
		out.Title, out.ProjectKey = meta.Title, meta.ProjectKey
		const latest = `SELECT id,outcome FROM managed_attempts WHERE owner=? ORDER BY id DESC LIMIT 1`
		err = snapshot.tx.QueryRowContext(ctx, latest, chatID).Scan(&out.LatestTurnID, &out.LatestOutcome)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// Restrict hydration before scanning JSON arguments or folding native output.
		const items = managedMemoryRows + ` AND a.task_id=?1 AND a.cursor>?2 AND i.outcome IN (?3,?4,?5)
 AND m.kind NOT IN (?6,?7,?8) ORDER BY a.cursor`
		out.Items, err = readCheckoutRows(
			ctx,
			snapshot.tx,
			items,
			scanManagedMemoryItem,
			chatID,
			after,
			execution.Completed,
			execution.Failed,
			execution.Stopped,
			execution.ToolCall,
			execution.ToolResult,
			execution.Thinking,
		)
		if err != nil || len(out.Items) == 0 {
			return err
		}
		// The canonical activity covers both standalone events and journal effects exactly once.
		const workflows = `SELECT a.cursor,` + eventrow.Columns + ` FROM session_activity a
 JOIN workflow_events e ON e.run_id=a.run_id AND e.revision=a.revision
 WHERE a.task_id=? AND a.cursor>? AND a.session_id IS NULL AND a.visibility=0 ORDER BY a.cursor`
		out.Workflows, err = readCheckoutRows(ctx, snapshot.tx, workflows, scanSuggestionWorkflow, chatID, after)
		if err != nil {
			return err
		}
		var read memory.ConversationRead
		read.Key, read.After.SourceCursor = chatID, after
		out.Children, err = snapshot.readManagedChildSettlements(ctx, read)
		return err
	})
	return out, err
}

// scanSuggestionWorkflow keeps the activity cursor independent of any tool invocation.
func scanSuggestionWorkflow(rows *sql.Rows) (memory.ManagedItem, error) {
	var item memory.ManagedItem
	event, err := eventrow.Scan(rows, &item.Cursor)
	item.Kind, item.Workflow = execution.WorkflowEvent, event
	return item, err
}
