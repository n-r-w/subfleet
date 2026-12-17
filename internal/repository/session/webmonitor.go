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
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

const (
	// rootSessionsAllCTE resolves every session to its top-level root project identity safely across parent cycles.
	rootSessionsAllCTE = `lineage(session_id, cur_session_id, cur_orch_id, visited) AS (
    SELECT s.id, s.id, s.orchestrator_id, ',' || s.id || ','
    FROM sessions s
    UNION ALL
    SELECT c.session_id, p.id, p.orchestrator_id, c.visited || p.id || ','
    FROM lineage c
    JOIN orchestrators o ON o.id = c.cur_orch_id
    JOIN sessions p ON p.id = o.parent_session_id
    WHERE o.parent_session_id IS NOT NULL
      AND instr(c.visited, ',' || o.parent_session_id || ',') = 0
),
roots AS (
    SELECT
        c.session_id,
        COALESCE(root.git_common_dir, '') AS project_git_dir,
        CASE
            WHEN COALESCE(root.git_common_dir, '') != '' THEN ''
            ELSE root.physical_cwd
        END AS project_dir
    FROM lineage c
    JOIN orchestrators o ON o.id = c.cur_orch_id
    JOIN sessions root ON root.id = c.cur_session_id
    WHERE o.parent_session_id IS NULL
       OR instr(c.visited, ',' || o.parent_session_id || ',') > 0
)`

	// rootSessionSeededCTE resolves one target session by primary key to its canonical root project identity.
	rootSessionSeededCTE = `lineage(session_id, cur_session_id, cur_orch_id, visited) AS (
    SELECT s.id, s.id, s.orchestrator_id, ',' || s.id || ','
    FROM sessions s
    WHERE s.id = ?
    UNION ALL
    SELECT c.session_id, p.id, p.orchestrator_id, c.visited || p.id || ','
    FROM lineage c
    JOIN orchestrators o ON o.id = c.cur_orch_id
    JOIN sessions p ON p.id = o.parent_session_id
    WHERE o.parent_session_id IS NOT NULL
      AND instr(c.visited, ',' || o.parent_session_id || ',') = 0
),
roots AS (
    SELECT
        c.session_id,
        COALESCE(root.git_common_dir, '') AS project_git_dir,
        CASE
            WHEN COALESCE(root.git_common_dir, '') != '' THEN ''
            ELSE root.physical_cwd
        END AS project_dir
    FROM lineage c
    JOIN orchestrators o ON o.id = c.cur_orch_id
    JOIN sessions root ON root.id = c.cur_session_id
    WHERE o.parent_session_id IS NULL
       OR instr(c.visited, ',' || o.parent_session_id || ',') > 0
)`

	emptyFaultOverridesCTE = `fault_overrides(session_id, expected_seq, status) AS (
    SELECT '', -1, '' WHERE 0
)`

	webSessionBaseColumns = viewColumns + `, s.orchestrator_id, s.initiator, s.backend, s.driver,
 s.cwd, s.physical_cwd, rt.project_git_dir, rt.project_dir,
 s.created_at_ms, s.updated_at_ms, s.last_activity_at_ms, s.turn_started_at_ms, s.last_turn_at_ms,
 COALESCE(s.last_turn_at_ms, s.updated_at_ms)`

	webSessionLaunchColumns = `, s.driver_launch_json, coalesce(s.managed_agent_json,'')<>''`

	webSearchPredicate = `(LOWER(s.id) LIKE ? ESCAPE '\' OR LOWER(s.local_session_id) LIKE ? ESCAPE '\'` +
		` OR LOWER(s.agent) LIKE ? ESCAPE '\' OR LOWER(s.initiator) LIKE ? ESCAPE '\'` +
		` OR LOWER(s.description) LIKE ? ESCAPE '\' OR LOWER(s.cwd) LIKE ? ESCAPE '\'` +
		` OR LOWER(s.physical_cwd) LIKE ? ESCAPE '\')`

	webSearchColumnCount = 7
	maxInitialPageCap    = 64
)

// ListProjects groups all durable sessions by canonical root project identity and applies live fault overrides.
func (s *Service) ListProjects(
	ctx context.Context,
	faults []webmonitor.FaultOverride,
) (_ []webmonitor.ProjectRow, err error) {
	faultCTE, args := buildFaultOverridesCTE(faults)
	//nolint:gosec // G202: SQL is assembled solely from fixed constants and parameterized VALUES placeholders.
	query := `WITH RECURSIVE ` + rootSessionsAllCTE + `, ` + faultCTE + `
SELECT
    rt.project_git_dir,
    rt.project_dir,
    COUNT(*) AS total_count,
    COALESCE(SUM(CASE WHEN COALESCE(fo.status, s.status) IN ` + activeStatuses + ` THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN COALESCE(fo.status, s.status) = '` + string(state.Error) + `' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN fo.session_id IS NOT NULL THEN 1 ELSE 0 END), 0),
    MAX(COALESCE(s.last_turn_at_ms, s.updated_at_ms))
FROM sessions s
JOIN roots rt ON rt.session_id = s.id
LEFT JOIN fault_overrides fo ON fo.session_id = s.id AND fo.expected_seq = s.last_event_seq
GROUP BY rt.project_git_dir, rt.project_dir`

	rows, err := s.db.Reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query web monitor projects: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	projects := make([]webmonitor.ProjectRow, 0)
	for rows.Next() {
		var row webmonitor.ProjectRow
		var latestMS int64
		if scanErr := rows.Scan(
			&row.ProjectGitDir,
			&row.ProjectDir,
			&row.TotalCount,
			&row.ActiveCount,
			&row.ErrorCount,
			&row.FaultCount,
			&latestMS,
		); scanErr != nil {
			return nil, fmt.Errorf("scan web monitor project: %w", scanErr)
		}
		row.LatestActivityAt = time.UnixMilli(latestMS).UTC()
		projects = append(projects, row)
	}
	return projects, rows.Err()
}

// ListProjectSessions reads project counters, unfiltered roles, exact match count, and one page in one read tx.
func (s *Service) ListProjectSessions(
	ctx context.Context,
	query webmonitor.ProjectSessionsQuery,
) (_ webmonitor.ProjectSessionsResult, err error) {
	tx, err := s.db.Reader.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelDefault,
		ReadOnly:  true,
	})
	if err != nil {
		return webmonitor.ProjectSessionsResult{}, fmt.Errorf("begin web monitor read transaction: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, rbErr)
		}
	}()

	project, found, err := queryProjectSummaryTx(ctx, tx, query.ProjectGitDir, query.ProjectDir, query.Faults)
	if err != nil {
		return webmonitor.ProjectSessionsResult{}, err
	}
	if !found {
		return webmonitor.ProjectSessionsResult{}, nil
	}

	roles, err := queryProjectRolesTx(ctx, tx, query.ProjectGitDir, query.ProjectDir)
	if err != nil {
		return webmonitor.ProjectSessionsResult{}, err
	}

	totalMatching, err := queryProjectMatchingCountTx(ctx, tx, &query)
	if err != nil {
		return webmonitor.ProjectSessionsResult{}, err
	}

	sessions, hasMore, err := queryProjectSessionPageTx(ctx, tx, &query)
	if err != nil {
		return webmonitor.ProjectSessionsResult{}, err
	}

	return webmonitor.ProjectSessionsResult{
		Found:          true,
		Project:        project,
		AvailableRoles: roles,
		Sessions:       sessions,
		TotalMatching:  totalMatching,
		HasMore:        hasMore,
	}, nil
}

// GetWebSession reads one session together with its canonical root project identity.
func (s *Service) GetWebSession(
	ctx context.Context,
	sessionID string,
) (_ webmonitor.SessionRecord, _ bool, err error) {
	const query = `WITH RECURSIVE ` + rootSessionSeededCTE + `
SELECT ` + webSessionBaseColumns + `, 0` + webSessionLaunchColumns + currentResult + `
JOIN roots rt ON rt.session_id = s.id
WHERE s.id = ?`

	rows, err := s.db.Reader.QueryContext(ctx, query, sessionID, sessionID)
	if err != nil {
		return webmonitor.SessionRecord{}, false, fmt.Errorf("query web session %s: %w", sessionID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	if !rows.Next() {
		return webmonitor.SessionRecord{}, false, rows.Err()
	}
	record, err := scanWebSession(rows)
	if err != nil {
		return webmonitor.SessionRecord{}, false, fmt.Errorf("scan web session %s: %w", sessionID, err)
	}
	return record, true, rows.Err()
}

// ReadWebEventPage reads one bounded ascending page of committed session events.
func (s *Service) ReadWebEventPage(
	ctx context.Context,
	query webmonitor.WebEventQuery,
) (_ []state.HistoryEvent, err error) {
	rows, err := s.db.Reader.QueryContext(ctx, selectEvents, query.ID, query.After, query.Upper, query.Limit)
	if err != nil {
		return nil, fmt.Errorf("query web history for %s: %w", query.ID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	events := make([]state.HistoryEvent, 0, query.Limit)
	for rows.Next() {
		var event state.HistoryEvent
		var created int64
		var stored []byte
		if scanErr := rows.Scan(
			&event.Seq, &event.PromptNumber, &event.Kind, &created, &stored,
		); scanErr != nil {
			return nil, fmt.Errorf("scan web history for %s: %w", query.ID, scanErr)
		}
		facts, decodeErr := decodeHistoryFacts(stored)
		if decodeErr != nil {
			return nil, fmt.Errorf("decode web history for %s at seq %d: %w", query.ID, event.Seq, decodeErr)
		}
		event.SessionID = query.ID
		event.CreatedAt = time.UnixMilli(created).UTC()
		event.Facts = facts
		events = append(events, event)
	}
	return events, rows.Err()
}

func queryProjectSummaryTx(
	ctx context.Context,
	tx *sql.Tx,
	projectGitDir, projectDir string,
	faults []webmonitor.FaultOverride,
) (webmonitor.ProjectRow, bool, error) {
	faultCTE, args := buildFaultOverridesCTE(faults)
	args = append(args, projectGitDir, projectDir)
	statement := `WITH RECURSIVE ` + rootSessionsAllCTE + `, ` + faultCTE + `
SELECT
    COUNT(*),
    COALESCE(SUM(CASE WHEN COALESCE(fo.status, s.status) IN ` + activeStatuses + ` THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN COALESCE(fo.status, s.status) = '` + string(state.Error) + `' THEN 1 ELSE 0 END), 0),
    COALESCE(SUM(CASE WHEN fo.session_id IS NOT NULL THEN 1 ELSE 0 END), 0),
    COALESCE(MAX(COALESCE(s.last_turn_at_ms, s.updated_at_ms)), 0)
FROM sessions s
JOIN roots rt ON rt.session_id = s.id
LEFT JOIN fault_overrides fo ON fo.session_id = s.id AND fo.expected_seq = s.last_event_seq
WHERE rt.project_git_dir = ? AND rt.project_dir = ?`

	row := webmonitor.ProjectRow{
		ProjectGitDir:    projectGitDir,
		ProjectDir:       projectDir,
		TotalCount:       0,
		ActiveCount:      0,
		ErrorCount:       0,
		FaultCount:       0,
		LatestActivityAt: time.Time{},
	}
	var latestMS int64
	if err := tx.QueryRowContext(ctx, statement, args...).Scan(
		&row.TotalCount,
		&row.ActiveCount,
		&row.ErrorCount,
		&row.FaultCount,
		&latestMS,
	); err != nil {
		return webmonitor.ProjectRow{}, false, fmt.Errorf("query project summary: %w", err)
	}
	if row.TotalCount == 0 {
		return webmonitor.ProjectRow{}, false, nil
	}
	row.LatestActivityAt = time.UnixMilli(latestMS).UTC()
	return row, true, nil
}

func queryProjectRolesTx(
	ctx context.Context,
	tx *sql.Tx,
	projectGitDir, projectDir string,
) (_ []string, err error) {
	const statement = `WITH RECURSIVE ` + rootSessionsAllCTE + `
SELECT DISTINCT s.agent
FROM sessions s
JOIN roots rt ON rt.session_id = s.id
WHERE rt.project_git_dir = ? AND rt.project_dir = ?
ORDER BY s.agent ASC`

	rows, err := tx.QueryContext(ctx, statement, projectGitDir, projectDir)
	if err != nil {
		return nil, fmt.Errorf("query project available roles: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	roles := make([]string, 0)
	for rows.Next() {
		var role string
		if scanErr := rows.Scan(&role); scanErr != nil {
			return nil, fmt.Errorf("scan project role: %w", scanErr)
		}
		roles = append(roles, role)
	}
	return roles, rows.Err()
}

func queryProjectMatchingCountTx(
	ctx context.Context,
	tx *sql.Tx,
	query *webmonitor.ProjectSessionsQuery,
) (int64, error) {
	faultCTE, args := buildFaultOverridesCTE(query.Faults)
	whereSQL, whereArgs := buildProjectFilterWhere(query)
	args = append(args, whereArgs...)

	statement := `WITH RECURSIVE ` + rootSessionsAllCTE + `, ` + faultCTE + `
SELECT COUNT(*)
FROM sessions s
JOIN roots rt ON rt.session_id = s.id
LEFT JOIN fault_overrides fo ON fo.session_id = s.id AND fo.expected_seq = s.last_event_seq
WHERE ` + whereSQL

	var total int64
	if err := tx.QueryRowContext(ctx, statement, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count matching project sessions: %w", err)
	}
	return total, nil
}

func queryProjectSessionPageTx(
	ctx context.Context,
	tx *sql.Tx,
	query *webmonitor.ProjectSessionsQuery,
) (_ []webmonitor.SessionRecord, _ bool, err error) {
	faultCTE, args := buildFaultOverridesCTE(query.Faults)
	whereSQL, whereArgs := buildProjectFilterWhere(query)
	args = append(args, whereArgs...)
	args = append(args, query.Limit+1, query.Offset)

	//nolint:gosec // G202: SQL is assembled solely from fixed predicates and parameterized placeholders.
	statement := `WITH RECURSIVE ` + rootSessionsAllCTE + `, ` + faultCTE + `
SELECT ` + webSessionBaseColumns + `, (fo.session_id IS NOT NULL)` + webSessionLaunchColumns + currentResult + `
JOIN roots rt ON rt.session_id = s.id
LEFT JOIN fault_overrides fo ON fo.session_id = s.id AND fo.expected_seq = s.last_event_seq
WHERE ` + whereSQL + `
ORDER BY (COALESCE(fo.status, s.status) IN ` + activeStatuses + `) DESC,
    COALESCE(s.last_turn_at_ms, s.updated_at_ms) DESC,
    s.updated_at_ms DESC,
    s.rowid DESC
LIMIT ? OFFSET ?`

	rows, err := tx.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, false, fmt.Errorf("query project sessions page: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	records := make([]webmonitor.SessionRecord, 0, min(query.Limit, maxInitialPageCap))
	for rows.Next() {
		record, scanErr := scanWebSession(rows)
		if scanErr != nil {
			return nil, false, fmt.Errorf("scan project session: %w", scanErr)
		}
		records = append(records, record)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, false, rowsErr
	}

	hasMore := false
	if len(records) > query.Limit {
		hasMore = true
		records = records[:query.Limit]
	}
	return records, hasMore, nil
}

func buildFaultOverridesCTE(faults []webmonitor.FaultOverride) (cte string, args []any) {
	if len(faults) == 0 {
		return emptyFaultOverridesCTE, nil
	}
	const faultArgCount = 3
	var b strings.Builder
	b.WriteString("fault_overrides(session_id, expected_seq, status) AS (VALUES ")
	args = make([]any, 0, len(faults)*faultArgCount)
	for i, fault := range faults {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("(?, ?, ?)")
		args = append(args, fault.SessionID, fault.ExpectedLastSeq, string(fault.Status))
	}
	b.WriteByte(')')
	return b.String(), args
}

func buildProjectFilterWhere(query *webmonitor.ProjectSessionsQuery) (where string, args []any) {
	predicates := []string{"rt.project_git_dir = ?", "rt.project_dir = ?"}
	args = []any{query.ProjectGitDir, query.ProjectDir}

	if status, ok := query.Status.Get(); ok {
		predicates = append(predicates, "COALESCE(fo.status, s.status) = ?")
		args = append(args, string(status))
	}
	if role, ok := query.Role.Get(); ok {
		predicates = append(predicates, "s.agent = ?")
		args = append(args, role)
	}
	if text, ok := query.Query.Get(); ok {
		pattern := escapeLikePattern(text)
		predicates = append(predicates, webSearchPredicate)
		for range webSearchColumnCount {
			args = append(args, pattern)
		}
	}
	return strings.Join(predicates, " AND "), args
}

func escapeLikePattern(raw string) string {
	escaped := strings.ToLower(raw)
	escaped = strings.ReplaceAll(escaped, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `%`, `\%`)
	escaped = strings.ReplaceAll(escaped, `_`, `\_`)
	return "%" + escaped + "%"
}

func scanWebSession(rows *sql.Rows) (webmonitor.SessionRecord, error) {
	var record webmonitor.SessionRecord
	var createdMS, updatedMS, lastActivityMS, latestMS int64
	var turnStartedMS, lastTurnMS sql.NullInt64

	view, err := scanView(
		rows,
		&record.Owner,
		&record.Initiator,
		&record.Backend,
		&record.Driver,
		&record.CWD,
		&record.PhysicalCWD,
		&record.ProjectGitDir,
		&record.ProjectDir,
		&createdMS,
		&updatedMS,
		&lastActivityMS,
		&turnStartedMS,
		&lastTurnMS,
		&latestMS,
		&record.HasWriteFault,
		&record.Launch.Snapshot,
		&record.Launch.HasManagedAgent,
	)
	if err != nil {
		return webmonitor.SessionRecord{}, err
	}
	record.View = view
	record.CreatedAt = time.UnixMilli(createdMS).UTC()
	record.UpdatedAt = time.UnixMilli(updatedMS).UTC()
	record.LastActivityAt = time.UnixMilli(lastActivityMS).UTC()
	record.LatestActivityAt = time.UnixMilli(latestMS).UTC()
	if turnStartedMS.Valid {
		record.TurnStartedAt = mo.Some(time.UnixMilli(turnStartedMS.Int64).UTC())
	}
	if lastTurnMS.Valid {
		record.LastTurnAt = mo.Some(time.UnixMilli(lastTurnMS.Int64).UTC())
	}
	return record, nil
}
