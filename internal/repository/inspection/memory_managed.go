package inspection

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"slices"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	policy "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/jsonopts"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// ReadManagedConversation loads complete affected attempts and their timeline evidence.
func (s *Service) ReadManagedConversation(
	ctx context.Context,
	read memory.ConversationRead,
) (memory.ManagedConversation, error) {
	var out memory.ManagedConversation
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		root, err := snapshot.memoryRoot(ctx, read.Key)
		if err != nil {
			return err
		}
		if root.IsNone() {
			return policy.ErrTargetNotFound
		}
		out.Conversation = rootMemoryConversation(root.OrEmpty())
		out.Watermark.SourceCursor = read.After.SourceCursor
		if !read.SettledOnly {
			out.ChildSettlements, err = snapshot.readManagedChildSettlements(ctx, read)
			if err != nil {
				return err
			}
		}
		positions, err := snapshot.affectedManagedAttempts(ctx, read)
		if err != nil {
			return err
		}
		if len(positions) == 0 {
			return nil
		}
		attempts, err := snapshot.readManagedAttempts(ctx, read.Key, positions)
		if err != nil {
			return err
		}
		for i := range positions {
			latest := positions[i].cursor
			for j := range attempts[i].WorkflowCalls {
				latest = max(latest, attempts[i].WorkflowCalls[j].EffectCursor.OrEmpty())
			}
			out.Watermark.SourceCursor = max(out.Watermark.SourceCursor, latest)
		}
		out.Attempts = attempts
		return nil
	})
	return out, err
}

// readManagedChildSettlements reads the same direct-child terminal rows as the task timeline.
func (s *readSnapshot) readManagedChildSettlements(
	ctx context.Context, read memory.ConversationRead,
) ([]memory.ManagedChildSettlement, error) {
	const query = `SELECT a.cursor,x.created_at_ms,` + childSettlementColumns + taskCandidateSource +
		childSettlementResult + ` WHERE a.task_id=? AND a.cursor>? AND ` + directChildSettlement + ` ORDER BY a.cursor`
	return readCheckoutRows(ctx, s.tx, query, scanManagedChildSettlement, read.Key, read.After.SourceCursor)
}

// scanManagedChildSettlement retains its own cursor even when no native tool echoes the result.
func scanManagedChildSettlement(row *sql.Rows) (memory.ManagedChildSettlement, error) {
	var located memory.ManagedChildSettlement
	var ms int64
	var child childSettlementRow
	if err := row.Scan(&located.Cursor, &ms,
		&child.ID, &child.Agent, &child.Description, &child.Prompt, &child.Outcome, &child.Payload, &child.Response,
	); err != nil {
		return located, err
	}
	result, err := decodeChildSettlement(&child)
	located.CreatedAt = time.UnixMilli(ms).UTC()
	located.Result = memoryChildSettlement(result)
	return located, err
}

// managedMemoryPosition identifies an affected attempt and its latest recorded change.
type managedMemoryPosition struct {
	attempt memory.ManagedAttempt // Attempt identity and settlement; records are hydrated separately.
	cursor  int64                 // Highest activity cursor of the attempt in this snapshot.
}

// managedAttemptPositions drives activity lookups from owner indexes. A late call result
// invalidates the whole replacement suffix, even when later attempts have not changed.
const managedAttemptPositions = `WITH changes AS (
  SELECT m.attempt_id,a.cursor FROM managed_events m CROSS JOIN session_activity a ON a.managed_event=m.id
  WHERE m.owner=?1
  UNION ALL SELECT c.attempt_id,a.cursor FROM managed_calls c CROSS JOIN session_activity a ON a.call_id=c.id
  WHERE c.owner=?1 AND c.attempt_id IS NOT NULL AND c.caller_session IS NULL
 ), per_attempt(id,outcome,max_cursor) AS MATERIALIZED (
 SELECT t.id,t.outcome,max(c.cursor) FROM changes c JOIN managed_attempts t ON t.owner=?1 AND t.id=c.attempt_id
 WHERE NOT ?3 OR t.outcome IS NOT NULL GROUP BY t.id
 ) SELECT id,outcome,max_cursor FROM per_attempt
 WHERE id >= (SELECT min(id) FROM per_attempt WHERE max_cursor > ?2) ORDER BY id`

// affectedManagedAttempts selects using all journal phases, not just the call invocation cursor.
func (s *readSnapshot) affectedManagedAttempts(
	ctx context.Context,
	read memory.ConversationRead,
) ([]managedMemoryPosition, error) {
	return readCheckoutRows(ctx, s.tx, managedAttemptPositions, func(row *sql.Rows) (managedMemoryPosition, error) {
		var position managedMemoryPosition
		err := row.Scan(&position.attempt.ID, &position.attempt.Outcome, &position.cursor)
		return position, err
	}, read.Key, read.After.SourceCursor, read.SettledOnly)
}

// readManagedAttempts shares verified action and workflow journal readers with task inspection.
func (s *readSnapshot) readManagedAttempts(
	ctx context.Context,
	id string,
	positions []managedMemoryPosition,
) ([]memory.ManagedAttempt, error) {
	ids := make([]int64, 0, len(positions))
	indices := make(map[int64]int, len(positions))
	attempts := make([]memory.ManagedAttempt, 0, len(positions))
	for _, position := range positions {
		attempt := position.attempt
		indices[attempt.ID] = len(attempts)
		ids = append(ids, attempt.ID)
		attempts = append(attempts, attempt)
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	items, err := readCheckoutRows(ctx, s.tx, managedMemoryItems, scanManagedMemoryItem, id, string(encoded))
	if err != nil {
		return nil, err
	}
	for j := range items {
		i := indices[items[j].Item.AttemptID]
		attempts[i].Items = append(attempts[i].Items, items[j])
	}
	const selected = `SELECT id FROM managed_calls WHERE owner=? AND caller_session IS NULL
 AND attempt_id IN (SELECT value FROM json_each(?))`
	actions, err := readActions(ctx, s.tx, selected, id, string(encoded))
	if err != nil {
		return nil, err
	}
	for j := range actions {
		action := &actions[j]
		i := indices[action.CallerAttempt.OrEmpty()]
		attempts[i].Calls = append(attempts[i].Calls, memory.ManagedCall{
			Cursor: action.Invoked,
			Action: *action,
		})
	}
	err = readJournalAttempts(ctx, s.tx, id, string(encoded), func(id int64, call memory.ManagedWorkflowCall) {
		if subfleetmcp.WorkflowMutationOp(client.SubfleetServerKey, call.Tool) == "" {
			return
		}
		attempt := &attempts[indices[id]]
		attempt.WorkflowCalls = append(attempt.WorkflowCalls, call)
		if event, ok := call.Effect.Get(); ok && call.EffectCursor.IsSome() {
			var item memory.ManagedItem
			item.Kind, item.Cursor = execution.WorkflowEvent, call.EffectCursor.OrEmpty()
			item.CreatedAt, item.Workflow = event.CreatedAt, call.Effect
			item.Item.AttemptID = id
			attempt.Items = append(attempt.Items, item)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range attempts {
		slices.SortFunc(attempts[i].Items, func(a, b memory.ManagedItem) int { return cmp.Compare(a.Cursor, b.Cursor) })
	}
	return attempts, nil
}

// managedMemoryItems selects the timeline's text semantics with only attachment presence, never blobs.
const managedMemoryItems = managedMemoryRows + ` AND m.attempt_id IN (SELECT value FROM json_each(?)) ORDER BY a.cursor`

// managedMemoryRows supplies the same input membership and delivery evidence for all text projections.
const managedMemoryRows = `SELECT a.cursor,m.kind,a.created_at_ms,m.outcome,m.attempt_id,m.item_id,
 ` + managedInputText + `,coalesce(msg.id,0),
 coalesce(json_array_length(coalesce(msg.images,op.images)),0)>0,` + managedInputDelivery + `,
 coalesce(m.delta,0),coalesce(m.tool,started.tool,''),coalesce(m.diagnostic,''),coalesce(m.tool_id,''),
 coalesce(m.tool_subject,CASE WHEN m.tool_args IS NULL THEN started.tool_subject END,''),
 coalesce(m.tool_args,started.tool_args),coalesce(m.tool_failed,0),coalesce(m.tool_background,0),
 m.interrupted_answer_id,coalesce(m.tool_server,started.tool_server,''),coalesce(m.tool_output,'')
 FROM managed_events m JOIN session_activity a ON a.managed_event=m.id
 JOIN managed_attempts i ON i.owner=m.owner AND i.id=m.attempt_id ` + nativeStartJoin + `
 ` + managedInputMembers + `
 ` + managedSteerOperation + `
 WHERE m.owner=? AND m.nested_tools IS NULL AND a.visibility=0`

// scanManagedMemoryItem decodes a text fact while retaining the original tool argument number types.
func scanManagedMemoryItem(row *sql.Rows) (memory.ManagedItem, error) {
	var r memory.ManagedItem
	item := &r.Item
	var ms int64
	var args []byte
	err := row.Scan(
		&r.Cursor,
		&r.Kind,
		&ms,
		&r.Outcome,
		&item.AttemptID,
		&item.ID,
		&item.Text,
		&item.MessageID,
		&r.HasImages,
		&item.Delivery,
		&item.Delta,
		&item.Tool,
		&item.Diagnostic,
		&item.ToolID,
		&item.ToolSubject,
		&args,
		&item.ToolFailed,
		&item.ToolBackground,
		&item.InterruptedAnswerID,
		&item.ToolServer,
		&item.ToolOutput,
	)
	if err != nil {
		return r, err
	}
	r.CreatedAt = time.UnixMilli(ms).UTC()
	if len(args) != 0 {
		err = json.Unmarshal(args, &item.ToolArgs, jsonopts.PreserveNumbers())
	}
	return r, err
}
