package inspection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// ReadSessionHistory fixes the event positions, call outcomes and upper bound in
// one snapshot. Immutable event bodies can then be read in ordinary bounded pages.
func (s *Service) ReadSessionHistory(
	ctx context.Context,
	id string,
) (history webmonitor.SessionHistory, found bool, err error) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelDefault,
		ReadOnly:  true,
	})
	if err != nil {
		return history, false, err
	}
	defer func() {
		if rb := tx.Rollback(); rb != nil && !errors.Is(rb, sql.ErrTxDone) {
			err = errors.Join(err, rb)
		}
	}()
	rows, err := tx.QueryContext(ctx, webSessionQuery(), id, id)
	history.Record, found, err = readWebSession(id, rows, err)
	if err != nil || !found {
		return history, false, err
	}
	const boundary = `SELECT coalesce(max(cursor),0) FROM session_activity WHERE task_id=?`
	if readErr := tx.QueryRowContext(ctx, boundary, history.Record.RootOrchestratorID).
		Scan(&history.Cursor); readErr != nil {
		return history, false, readErr
	}
	const selected = `SELECT id FROM managed_calls WHERE caller_session=?`
	history.Actions, err = readActions(ctx, tx, selected, id)
	if err != nil {
		return history, false, err
	}
	const sessionCalls = `c.caller_session=?`
	history.WaitResponses, err = readWaitResponses(ctx, tx, sessionCalls, id)
	if err != nil {
		return history, false, err
	}
	history.Positions, err = readPositions(ctx, tx, id, 0, history.Record.View.LastSeq)
	return history, err == nil, err
}

// readPositions loads cursor and settlement facts for the requested native sequence interval.
func readPositions(
	ctx context.Context,
	tx dbtx,
	id string,
	after, upper int64,
) (_ map[int64]webmonitor.SessionPosition, err error) {
	const positions = `SELECT a.seq,a.cursor,` + settlementOutcome + `
 FROM session_activity a
 LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
 WHERE a.session_id=? AND a.seq>? AND a.seq<=?`
	rows, err := tx.QueryContext(ctx, positions, id, after, upper)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	positionsBySeq := make(map[int64]webmonitor.SessionPosition)
	for rows.Next() {
		var seq int64
		var position webmonitor.SessionPosition
		if scanErr := rows.Scan(&seq, &position.Cursor, &position.Settlement); scanErr != nil {
			return nil, scanErr
		}
		positionsBySeq[seq] = position
	}
	return positionsBySeq, rows.Err()
}

// readWaitResponses resolves completed journal targets through the exact attempt that was observed.
func readWaitResponses(
	ctx context.Context, tx dbtx, selected string, arg string,
) (_ map[webmonitor.WaitTargetKey]string, err error) {
	const query = `SELECT DISTINCT a.session_id, a.attempt_id, r.response
 FROM managed_calls c
 JOIN call_targets g ON g.call_id=c.id
 JOIN execution_attempts a ON a.session_id=g.session_id AND a.attempt_id=g.attempt
 JOIN turn_results r ON r.session_id=a.session_id AND r.prompt_number=a.prompt_number
 WHERE c.tool=? AND g.outcome=? AND r.response IS NOT NULL
 AND EXISTS (SELECT 1 FROM session_activity i WHERE i.call_id=c.id AND i.phase='tool_call') AND `
	rows, err := tx.QueryContext(ctx, query+selected, delegation.Wait, execution.Completed, arg)
	if err != nil {
		return nil, fmt.Errorf("query verified wait responses: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var responses map[webmonitor.WaitTargetKey]string
	for rows.Next() {
		var key webmonitor.WaitTargetKey
		var response string
		if scanErr := rows.Scan(&key.SessionID, &key.Attempt, &response); scanErr != nil {
			return nil, fmt.Errorf("scan verified wait response: %w", scanErr)
		}
		if responses == nil {
			responses = make(map[webmonitor.WaitTargetKey]string)
		}
		responses[key] = response
	}
	return responses, rows.Err()
}
