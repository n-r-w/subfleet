package inspection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/visibility"
	"github.com/n-r-w/subfleet/internal/repository/workflow/eventrow"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// Operator queries read committed summaries, saved launch facts, and event payloads.
const (
	operatorColumns = viewrow.Columns + `, s.orchestrator_id,s.initiator,s.backend,s.driver,s.cwd,s.physical_cwd,
 coalesce(s.backend_session_id,''),s.handler_id,s.installed_version,s.prompt_number,
 s.created_at_ms,s.updated_at_ms,s.last_turn_at_ms,s.driver_launch_json,coalesce(s.managed_agent_json,'')<>''`
	listOrder        = ` ORDER BY COALESCE(s.last_turn_at_ms,s.updated_at_ms) DESC,s.updated_at_ms DESC,s.rowid DESC`
	projectSelection = `WITH %s, visible AS (
    SELECT s.rowid,` + sessionActive + ` AS active,
        COALESCE(s.last_turn_at_ms,s.updated_at_ms) AS activity_at_ms,s.updated_at_ms
    ` + statusSource + ` WHERE %s
 ), selected AS (
    SELECT rowid,active FROM visible WHERE active
    UNION ALL SELECT rowid,active FROM (
        SELECT rowid,active FROM visible WHERE NOT active AND activity_at_ms >= ?
        ORDER BY activity_at_ms DESC,updated_at_ms DESC,rowid DESC LIMIT ?
    )
 ) SELECT ` + operatorColumns + viewrow.CurrentResult + `JOIN selected ON selected.rowid=s.rowid
 ORDER BY selected.active DESC,` +
		`COALESCE(s.last_turn_at_ms,s.updated_at_ms) DESC,s.updated_at_ms DESC,s.rowid DESC`
	selectBoundary = `SELECT s.last_event_seq FROM sessions s WHERE s.id=? AND `
	selectEvents   = `SELECT a.seq,coalesce(x.prompt_number,a.prompt_number),
 coalesce(x.kind,'` + string(execution.WorkflowEvent) + `'),
 coalesce(x.created_at_ms,a.created_at_ms),x.payload_json,coalesce(a.workflow_subms_ns,0),` + eventrow.Columns + `
 FROM session_activity a
 LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
 LEFT JOIN workflow_events e ON e.run_id=a.run_id AND e.revision=a.revision
 WHERE a.session_id=? AND a.seq>? AND a.seq<=? ORDER BY a.seq LIMIT ?`
)

// ListOperatorSessions filters visibility before choosing eligible inactive rows.
func (s *Service) ListOperatorSessions(
	ctx context.Context,
	query operator.ListQuery,
) (_ []operator.SessionRecord, err error) {
	filter, args := visibility.SessionVisibilityFilter(query.Scope)
	filter += ` AND ` + visibility.UnarchivedOwner(`s.orchestrator_id`)
	//nolint:gosec // G202: SessionVisibilityFilter builds SQL only from fixed predicates; inputs are parameters.
	statement := `SELECT ` + operatorColumns + viewrow.CurrentResult + `WHERE ` + filter + listOrder
	if query.InactiveLimit > 0 {
		overrides := make([]webmonitor.FaultOverride, 0, len(query.Faults))
		for id := range query.Faults {
			overrides = append(overrides, webmonitor.FaultOverride{
				SessionID: id,
				Expected:  query.Faults[id].Version,
				Status:    query.Faults[id].Status,
			})
		}
		cte, faultArgs := buildFaultOverridesCTE(overrides)
		statement = fmt.Sprintf(projectSelection, cte, filter)
		args = append(faultArgs, args...)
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

// scanOperatorSession decodes durable metadata together with the original result.
func scanOperatorSession(rows *sql.Rows) (operator.SessionRecord, error) {
	var record operator.SessionRecord
	var created, updated int64
	var last sql.NullInt64
	view, err := viewrow.Scan(rows, &record.Owner, &record.Initiator, &record.Backend, &record.Driver,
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
	filter, args := visibility.SessionVisibilityFilter(scope)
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
func (s *Service) ReadEventPage(
	ctx context.Context, query operator.EventQuery,
) ([]execution.HistoryEvent, error) {
	return readEventPage(ctx, s.reader, query)
}

// readEventPage decodes immutable event bodies using the supplied read view.
func readEventPage(ctx context.Context, db dbtx, query operator.EventQuery) (_ []execution.HistoryEvent, err error) {
	rows, err := db.QueryContext(ctx, selectEvents, query.ID, query.After, query.Upper, query.Limit)
	if err != nil {
		return nil, fmt.Errorf("query history for %s: %w", query.ID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	events := make([]execution.HistoryEvent, 0, query.Limit)
	for rows.Next() {
		var event execution.HistoryEvent
		var created, subms int64
		var stored []byte
		selected, scanErr := eventrow.Scan(
			rows,
			&event.Seq,
			&event.PromptNumber,
			&event.Kind,
			&created,
			&stored,
			&subms,
		)
		if scanErr != nil {
			return nil, fmt.Errorf("read history for %s: %w", query.ID, scanErr)
		}
		event.SessionID, event.CreatedAt = query.ID, time.UnixMilli(created).UTC()
		if wf, ok := selected.Get(); ok {
			wf.CreatedAt = wf.CreatedAt.Add(time.Duration(subms))
			event.Facts.Workflow = mo.Some(wf)
			// The original history envelope explicitly reported is_error=false.
			event.Facts.Failed = mo.Some(false)
		} else {
			facts, decodeErr := decodeHistoryFacts(stored)
			if decodeErr != nil {
				return nil, fmt.Errorf("decode history for %s at sequence %d: %w", query.ID, event.Seq, decodeErr)
			}
			event.Facts = facts
		}
		events = append(events, event)
	}
	return events, rows.Err()
}
