package viewrow

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// Controls reads pending work on the same snapshot as the conversation.
func Controls(ctx context.Context, tx *sql.Tx, state *chat.State) (err error) {
	const query = `SELECT controls,c.context_used_tokens,c.context_limit_tokens,
 EXISTS(SELECT 1 FROM stop_exclusions WHERE id=orchestrator_id)
 FROM managed_chats JOIN managed_conversations c ON c.owner=orchestrator_id WHERE orchestrator_id=?`
	var raw []byte
	var used, limit mo.Option[int64]
	if readErr := tx.QueryRowContext(ctx, query, state.ID).Scan(&raw, &used, &limit, &state.Stopping); readErr != nil {
		return readErr
	}
	state.ContextUsage = mo.TupleToOption(chat.ContextUsage{
		UsedTokens:  used.OrEmpty(),
		LimitTokens: limit.OrEmpty(),
	}, used.IsSome() && limit.IsSome())
	if readErr := json.Unmarshal(raw, &state.Controls); readErr != nil {
		return readErr
	}
	const action = `SELECT id,kind,input,coalesce(attempt_id,0),capability_revision,images,binding FROM managed_operations
 WHERE owner=? AND disposition=? AND input IS NOT NULL`
	var a chat.Action
	var images, binding []byte
	err = tx.QueryRowContext(ctx, action, state.ID, chat.Admitted).
		Scan(&a.ID, &a.Kind, &a.Text, &a.AttemptID, &a.CapabilityRevision, &images, &binding)
	if err == nil {
		if decodeErr := json.Unmarshal(images, &a.Images); decodeErr != nil {
			return decodeErr
		}
		if decodeErr := json.Unmarshal(binding, &a.Binding); decodeErr != nil {
			return decodeErr
		}
		state.Active = mo.Some(a)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	const compact = `SELECT id FROM managed_operations WHERE owner=? AND disposition=? AND kind=? LIMIT 1`
	var compactID string
	readErr := tx.QueryRowContext(ctx, compact, state.ID, chat.Admitted, chat.Compact).Scan(&compactID)
	if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
		return readErr
	}
	state.Compaction = mo.EmptyableToOption(compactID)
	const pending = `SELECT id,revision,body,images,binding FROM managed_messages WHERE owner=? AND pending=1 ORDER BY id`
	state.Queue, err = Messages(ctx, tx, pending, state.ID)
	return err
}

// Messages loads ordered message manifests from the caller's snapshot.
func Messages(ctx context.Context, tx *sql.Tx, query string, args ...any) (messages []chat.Message, err error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var images, binding []byte
		var m chat.Message
		if readErr := rows.Scan(&m.ID, &m.Revision, &m.Text, &images, &binding); readErr != nil {
			return nil, readErr
		}
		if decodeErr := json.Unmarshal(images, &m.Images); decodeErr != nil {
			return nil, decodeErr
		}
		if decodeErr := json.Unmarshal(binding, &m.Binding); decodeErr != nil {
			return nil, decodeErr
		}
		messages = append(messages, m)
	}
	return messages, rows.Err()
}
