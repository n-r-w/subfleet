package viewrow

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// savedManagedSettings extracts the immutable configuration baseline and backend from managed_conversations.settings.
type savedManagedSettings struct {
	// Choice holds the immutable orchestrator preset recorded at chat creation.
	Choice config.ManagedOrchestrator
	// Backend holds the frozen backend configuration recorded at chat creation.
	Backend config.Backend
}

// Controls reads pending work on the same snapshot as the conversation and returns the frozen backend when present.
func Controls(ctx context.Context, tx *sql.Tx, state *chat.State) (_ mo.Option[config.Backend], err error) {
	const query = `SELECT controls,c.settings,c.launch_failed,c.context_used_tokens,c.context_limit_tokens,
 c.usage_total_tokens,c.usage_input_tokens,c.usage_output_tokens,c.usage_cached_input_tokens,
 c.usage_cost_amount,c.usage_cost_currency,
 EXISTS(SELECT 1 FROM stop_exclusions WHERE id=orchestrator_id),coalesce(a.closed_to_corrections,0)
 FROM managed_chats JOIN managed_conversations c ON c.owner=orchestrator_id
 LEFT JOIN managed_attempts a ON a.owner=c.owner AND a.id=c.attempt_id WHERE orchestrator_id=?`
	var raw, settingsRaw []byte
	var used, limit mo.Option[int64]
	var usageCols sessionUsageColumns
	if readErr := tx.QueryRowContext(ctx, query, state.ID).
		Scan(
			&raw, &settingsRaw, &state.LaunchFailed, &used, &limit,
			&usageCols.totalTokens, &usageCols.inputTokens, &usageCols.outputTokens,
			&usageCols.cachedInputTokens, &usageCols.costAmount, &usageCols.costCurrency,
			&state.Stopping, &state.ClosedToCorrections,
		); readErr != nil {
		return mo.None[config.Backend](), readErr
	}
	var backend mo.Option[config.Backend]
	if len(settingsRaw) > 0 {
		var saved savedManagedSettings
		if decodeErr := json.Unmarshal(settingsRaw, &saved); decodeErr != nil {
			return mo.None[config.Backend](), decodeErr
		}
		state.ConfiguredSelection = chat.SelectionFromStatic(saved.Choice.Model, saved.Choice.Thinking)
		backend = mo.TupleToOption(saved.Backend, saved.Backend.Driver != "")
	}
	u := execution.ContextUsage{
		UsedTokens:  used,
		LimitTokens: limit.OrEmpty(),
	}
	state.ContextUsage = mo.TupleToOption(u, limit.IsSome() && u.Valid())
	state.SessionUsage = usageCols.sessionUsage()
	if readErr := json.Unmarshal(raw, &state.Controls); readErr != nil {
		return mo.None[config.Backend](), readErr
	}
	const action = correctionFields + ` WHERE op.owner=? AND op.disposition=? AND op.kind=? LIMIT 1`
	native, err := scanCorrection(tx.QueryRowContext(ctx, action, state.ID, chat.Admitted, chat.Native))
	if err != nil {
		return mo.None[config.Backend](), err
	}
	if c, ok := native.Get(); ok {
		state.Active = mo.Some(c.Action)
	}
	const compact = `SELECT id FROM managed_operations WHERE owner=? AND disposition=? AND kind=? LIMIT 1`
	var compactID string
	readErr := tx.QueryRowContext(ctx, compact, state.ID, chat.Admitted, chat.Compact).Scan(&compactID)
	if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
		return mo.None[config.Backend](), readErr
	}
	state.Compaction = mo.EmptyableToOption(compactID)
	const pending = `SELECT id,revision,body,images,binding FROM managed_messages WHERE owner=? AND pending=1 ORDER BY id`
	state.Queue, err = Messages(ctx, tx, pending, state.ID)
	return backend, err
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
