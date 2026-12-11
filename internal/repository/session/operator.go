package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// Operator queries read committed summaries, saved launch facts, and event payloads.
const (
	operatorColumns = viewColumns + `, s.orchestrator_id,s.caller_id,s.backend,s.driver,s.cwd,s.physical_cwd,
 coalesce(s.backend_session_id,''),s.handler_id,s.installed_version,s.prompt_number,
 s.created_at_ms,s.updated_at_ms,s.last_turn_at_ms,s.driver_launch_json,coalesce(s.managed_agent_json,'')<>''`
	activeStatuses   = `('` + string(state.Starting) + `','` + string(state.Running) + `')`
	listOrder        = ` ORDER BY s.last_turn_at_ms DESC,s.updated_at_ms DESC,s.rowid DESC`
	projectSelection = `WITH visible AS (
    SELECT s.rowid,s.status,s.last_turn_at_ms,s.updated_at_ms FROM sessions s WHERE %s
 ), selected AS (
    SELECT rowid FROM visible WHERE status IN ` + activeStatuses + `
    UNION ALL SELECT rowid FROM (
        SELECT rowid FROM visible WHERE status NOT IN ` + activeStatuses + ` AND last_turn_at_ms >= ?
        ORDER BY last_turn_at_ms DESC,updated_at_ms DESC,rowid DESC LIMIT ?
    )
 ) SELECT ` + operatorColumns + currentResult + `JOIN selected ON selected.rowid=s.rowid
 ORDER BY (s.status IN ` + activeStatuses + `) DESC,` +
		`s.last_turn_at_ms DESC,s.updated_at_ms DESC,s.rowid DESC`
	selectBoundary = `SELECT s.last_event_seq FROM sessions s WHERE s.id=? AND `
	selectEvents   = `SELECT seq,prompt_number,kind,created_at_ms,payload_json FROM session_events
 WHERE session_id=? AND seq>? AND seq<=? ORDER BY seq LIMIT ?`
)

// ListOperatorSessions filters visibility before choosing eligible inactive rows.
func (s *Service) ListOperatorSessions(
	ctx context.Context,
	query operator.ListQuery,
) (_ []operator.SessionRecord, err error) {
	filter, args := visibilityFilter(query.Scope)
	//nolint:gosec // G202: visibilityFilter builds SQL only from fixed predicates; caller and root values are parameters.
	statement := `SELECT ` + operatorColumns + currentResult + `WHERE ` + filter + listOrder
	if query.InactiveLimit > 0 {
		statement = fmt.Sprintf(projectSelection, filter)
		args = append(args, query.InactiveSince.UnixMilli(), query.InactiveLimit)
	}
	rows, err := s.reader.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("query Operator sessions: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	records := make([]operator.SessionRecord, 0)
	for rows.Next() {
		record, scanErr := scanOperatorSession(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("read Operator session: %w", scanErr)
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

// visibilityFilter shares the same project and caller rules between list and history admission.
func visibilityFilter(scope operator.Scope) (predicate string, args []any) {
	var filters []string
	if caller, ok := scope.Caller.Get(); ok {
		filters = append(filters, `s.caller_id=?`)
		args = append(args, caller)
	}
	if dir, ok := scope.GitCommonDir.Get(); ok {
		filters = append(filters, `s.git_common_dir=?`)
		args = append(args, dir)
	}
	if len(scope.Roots) != 0 {
		roots := make([]string, 0, len(scope.Roots))
		for _, root := range scope.Roots {
			if root == "/" {
				roots = append(roots, `substr(s.physical_cwd,1,1)='/'`)
			} else {
				roots = append(roots, `(s.physical_cwd COLLATE BINARY = ? OR
 (s.physical_cwd COLLATE BINARY >= ? AND s.physical_cwd COLLATE BINARY < ?))`)
				args = append(args, root, root+"/", root+"0")
			}
		}
		filters = append(filters, "("+strings.Join(roots, " OR ")+")")
	}
	if len(filters) == 0 {
		return "1", nil
	}
	return strings.Join(filters, " AND "), args
}

// scanOperatorSession decodes durable metadata together with the original result.
func scanOperatorSession(rows *sql.Rows) (operator.SessionRecord, error) {
	var record operator.SessionRecord
	var created, updated int64
	var last sql.NullInt64
	view, err := scanView(rows, &record.Owner, &record.Caller, &record.Backend, &record.Driver,
		&record.CWD, &record.PhysicalCWD, &record.BackendID, &record.HandlerID, &record.InstalledVersion,
		&record.PromptNumber, &created, &updated, &last, &record.Launch.Snapshot, &record.Launch.HasManagedAgent)
	if err != nil {
		return operator.SessionRecord{}, err
	}
	record.View = view
	record.CreatedAt, record.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	if last.Valid {
		record.LastTurnAt = mo.Some(time.UnixMilli(last.Int64).UTC())
	}
	return record, nil
}

// FindHistoryBoundary returns the committed sequence for a visible global session ID.
func (s *Service) FindHistoryBoundary(ctx context.Context, id string, scope operator.Scope) (mo.Option[int64], error) {
	filter, args := visibilityFilter(scope)
	var seq int64
	err := s.reader.QueryRowContext(ctx, selectBoundary+filter, append([]any{id}, args...)...).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return mo.None[int64](), nil
	}
	if err != nil {
		return mo.None[int64](), fmt.Errorf("read history boundary for %s: %w", id, err)
	}
	return mo.Some(seq), nil
}

// ReadEventPage fully releases the SQLite result set before returning events to a network reader.
func (s *Service) ReadEventPage(ctx context.Context, query operator.EventQuery) (_ []state.HistoryEvent, err error) {
	rows, err := s.reader.QueryContext(ctx, selectEvents, query.ID, query.After, query.Upper, query.Limit)
	if err != nil {
		return nil, fmt.Errorf("query history for %s: %w", query.ID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	events := make([]state.HistoryEvent, 0, query.Limit)
	for rows.Next() {
		var event state.HistoryEvent
		var created int64
		var stored []byte
		if scanErr := rows.Scan(
			&event.Seq,
			&event.PromptNumber,
			&event.Kind,
			&created,
			&stored,
		); scanErr != nil {
			return nil, fmt.Errorf("read history for %s: %w", query.ID, scanErr)
		}
		facts, decodeErr := decodeHistoryFacts(stored)
		if decodeErr != nil {
			return nil, fmt.Errorf("decode history for %s at sequence %d: %w", query.ID, event.Seq, decodeErr)
		}
		event.SessionID, event.CreatedAt, event.Facts = query.ID, time.UnixMilli(created).UTC(), facts
		events = append(events, event)
	}
	return events, rows.Err()
}
