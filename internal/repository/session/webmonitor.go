package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

const (
	rootSessionsCTEHead = `lineage(session_id, cur_session_id, cur_orch_id, visited) AS (
    SELECT s.id, s.id, s.orchestrator_id, ',' || s.id || ','
    FROM sessions s`

	rootSessionsCTETail = `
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
        c.cur_orch_id AS root_orchestrator_id,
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

	// rootSessionsAllCTE resolves every session to its top-level root project identity safely across parent cycles.
	rootSessionsAllCTE = rootSessionsCTEHead + rootSessionsCTETail

	// rootSessionSeededCTE resolves one target session by primary key to its canonical root project identity.
	rootSessionSeededCTE = rootSessionsCTEHead + "\n    WHERE s.id = ?" + rootSessionsCTETail

	faultOverrideJoin = `LEFT JOIN fault_overrides fo
 ON fo.session_id = s.id AND fo.expected_revision = s.execution_revision`

	emptyFaultOverridesCTE = `fault_overrides(session_id, expected_revision, status) AS (
    SELECT '', -1, '' WHERE 0
)`

	webSessionBaseColumns = viewColumns + `, s.orchestrator_id, rt.root_orchestrator_id, so.parent_session_id,
 s.initiator, s.backend, s.driver,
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
` + faultOverrideJoin + `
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

	totalMatching, totalGroups, err := queryProjectMatchingStatsTx(ctx, tx, &query)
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
		TotalGroups:    totalGroups,
		HasMore:        hasMore,
	}, nil
}

// GetWebSession reads one session together with its canonical root project identity.
func (s *Service) GetWebSession(
	ctx context.Context,
	sessionID string,
) (_ webmonitor.SessionRecord, _ bool, err error) {
	const query = `WITH RECURSIVE ` + rootSessionSeededCTE + `
SELECT ` + webSessionBaseColumns + `, 0, 1` + webSessionLaunchColumns + currentResult + `
JOIN roots rt ON rt.session_id = s.id
JOIN orchestrators so ON so.id = s.orchestrator_id
WHERE s.id = ?`

	rows, err := s.db.Reader.QueryContext(ctx, query, sessionID, sessionID)
	if err != nil {
		return webmonitor.SessionRecord{}, false, fmt.Errorf("query web session %s: %w", sessionID, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	if !rows.Next() {
		return webmonitor.SessionRecord{}, false, rows.Err()
	}
	record, _, err := scanWebSession(rows)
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
