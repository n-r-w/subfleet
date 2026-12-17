package session

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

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

func queryProjectMatchingStatsTx(
	ctx context.Context,
	tx *sql.Tx,
	query *webmonitor.ProjectSessionsQuery,
) (totalMatching, totalGroups int64, err error) {
	faultCTE, args := buildFaultOverridesCTE(query.Faults)
	whereSQL, whereArgs := buildProjectFilterWhere(query)
	args = append(args, whereArgs...)

	statement := `WITH RECURSIVE ` + rootSessionsAllCTE + `, ` + faultCTE + `
SELECT COUNT(*), COUNT(DISTINCT rt.root_orchestrator_id)
FROM sessions s
JOIN roots rt ON rt.session_id = s.id
LEFT JOIN fault_overrides fo ON fo.session_id = s.id AND fo.expected_seq = s.last_event_seq
WHERE ` + whereSQL

	if scanErr := tx.QueryRowContext(ctx, statement, args...).Scan(&totalMatching, &totalGroups); scanErr != nil {
		return 0, 0, fmt.Errorf("count matching project sessions: %w", scanErr)
	}
	return totalMatching, totalGroups, nil
}

func queryProjectGroupIDsPageTx(
	ctx context.Context,
	tx *sql.Tx,
	query *webmonitor.ProjectSessionsQuery,
) (_ []string, _ bool, err error) {
	faultCTE, args := buildFaultOverridesCTE(query.Faults)
	whereSQL, whereArgs := buildProjectFilterWhere(query)
	args = append(args, whereArgs...)
	args = append(args, query.Limit+1, query.Offset)

	//nolint:gosec // G202: SQL is assembled solely from fixed predicates and parameterized placeholders.
	statement := `WITH RECURSIVE ` + rootSessionsAllCTE + `, ` + faultCTE + `
SELECT rt.root_orchestrator_id
FROM sessions s
JOIN roots rt ON rt.session_id = s.id
LEFT JOIN fault_overrides fo ON fo.session_id = s.id AND fo.expected_seq = s.last_event_seq
WHERE ` + whereSQL + `
GROUP BY rt.root_orchestrator_id
ORDER BY
    MAX(CASE WHEN COALESCE(fo.status, s.status) IN ` + activeStatuses + ` THEN 1 ELSE 0 END) DESC,
    MAX(COALESCE(s.last_turn_at_ms, s.updated_at_ms)) DESC,
    MAX(s.updated_at_ms) DESC,
    MAX(s.rowid) DESC,
    rt.root_orchestrator_id DESC
LIMIT ? OFFSET ?`

	rows, err := tx.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, false, fmt.Errorf("query project orchestrator group page: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	groupIDs := make([]string, 0, min(query.Limit+1, maxInitialPageCap))
	for rows.Next() {
		var groupID string
		if scanErr := rows.Scan(&groupID); scanErr != nil {
			return nil, false, fmt.Errorf("scan project orchestrator group id: %w", scanErr)
		}
		groupIDs = append(groupIDs, groupID)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, false, rowsErr
	}

	hasMore := false
	if len(groupIDs) > query.Limit {
		hasMore = true
		groupIDs = groupIDs[:query.Limit]
	}
	return groupIDs, hasMore, nil
}

func queryProjectSessionPageTx(
	ctx context.Context,
	tx *sql.Tx,
	query *webmonitor.ProjectSessionsQuery,
) (_ []webmonitor.SessionRecord, _ bool, err error) {
	groupIDs, hasMore, err := queryProjectGroupIDsPageTx(ctx, tx, query)
	if err != nil {
		return nil, false, err
	}
	if len(groupIDs) == 0 {
		return make([]webmonitor.SessionRecord, 0), false, nil
	}

	faultCTE, args := buildFaultOverridesCTE(query.Faults)
	filterPreds, filterArgs := buildOptionalFilterPredicates(query)
	matchedExpr := "1"
	if len(filterPreds) > 0 {
		matchedExpr = "(" + strings.Join(filterPreds, " AND ") + ")"
		args = append(args, filterArgs...)
	}
	args = append(args, query.ProjectGitDir, query.ProjectDir)
	placeholders := make([]string, len(groupIDs))
	groupRank := make(map[string]int, len(groupIDs))
	for i, id := range groupIDs {
		placeholders[i] = "?"
		groupRank[id] = i
		args = append(args, id)
	}

	//nolint:gosec // G202: SQL is assembled solely from fixed predicates and parameterized placeholders.
	statement := `WITH RECURSIVE ` + rootSessionsAllCTE + `, ` + faultCTE + `
SELECT ` + webSessionBaseColumns + `, (fo.session_id IS NOT NULL), ` + matchedExpr +
		webSessionLaunchColumns + currentResult + `
JOIN roots rt ON rt.session_id = s.id
JOIN orchestrators so ON so.id = s.orchestrator_id
LEFT JOIN fault_overrides fo ON fo.session_id = s.id AND fo.expected_seq = s.last_event_seq
WHERE rt.project_git_dir = ? AND rt.project_dir = ?
  AND rt.root_orchestrator_id IN (` + strings.Join(placeholders, ",") + `)
ORDER BY (COALESCE(fo.status, s.status) IN ` + activeStatuses + `) DESC,
    COALESCE(s.last_turn_at_ms, s.updated_at_ms) DESC,
    s.updated_at_ms DESC,
    s.rowid DESC`

	rows, err := tx.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, false, fmt.Errorf("query project sessions page: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	records := make([]webmonitor.SessionRecord, 0, min(query.Limit, maxInitialPageCap))
	matchedByID := make(map[string]bool)
	for rows.Next() {
		record, matched, scanErr := scanWebSession(rows)
		if scanErr != nil {
			return nil, false, fmt.Errorf("scan project session: %w", scanErr)
		}
		matchedByID[record.View.ID] = matched
		records = append(records, record)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, false, rowsErr
	}

	if len(filterPreds) > 0 {
		records = pruneUnmatchedAncestors(records, matchedByID)
	}
	slices.SortStableFunc(records, func(a, b webmonitor.SessionRecord) int {
		return cmp.Compare(groupRank[a.RootOrchestratorID], groupRank[b.RootOrchestratorID])
	})
	return records, hasMore, nil
}

func pruneUnmatchedAncestors(
	records []webmonitor.SessionRecord,
	matchedByID map[string]bool,
) []webmonitor.SessionRecord {
	parentByID := make(map[string]mo.Option[string], len(records))
	for i := range records {
		parentByID[records[i].View.ID] = records[i].ParentSessionID
	}

	keep := make(map[string]bool, len(records))
	for i := range records {
		id := records[i].View.ID
		if !matchedByID[id] {
			continue
		}
		keep[id] = true
		cur := id
		for {
			parent, hasParent := parentByID[cur].Get()
			if !hasParent || keep[parent] {
				break
			}
			keep[parent] = true
			cur = parent
		}
	}

	kept := make([]webmonitor.SessionRecord, 0, len(keep))
	for i := range records {
		id := records[i].View.ID
		if !keep[id] {
			continue
		}
		records[i].ContextOnly = !matchedByID[id]
		kept = append(kept, records[i])
	}
	return kept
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

func buildOptionalFilterPredicates(query *webmonitor.ProjectSessionsQuery) (predicates []string, args []any) {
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
	return predicates, args
}

func buildProjectFilterWhere(query *webmonitor.ProjectSessionsQuery) (where string, args []any) {
	const baseProjectPredicateCount = 2
	filterPreds, filterArgs := buildOptionalFilterPredicates(query)
	predicates := make([]string, 0, baseProjectPredicateCount+len(filterPreds))
	predicates = append(predicates, "rt.project_git_dir = ?", "rt.project_dir = ?")
	predicates = append(predicates, filterPreds...)

	args = make([]any, 0, baseProjectPredicateCount+len(filterArgs))
	args = append(args, query.ProjectGitDir, query.ProjectDir)
	args = append(args, filterArgs...)
	return strings.Join(predicates, " AND "), args
}

func escapeLikePattern(raw string) string {
	escaped := strings.ToLower(raw)
	escaped = strings.ReplaceAll(escaped, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `%`, `\%`)
	escaped = strings.ReplaceAll(escaped, `_`, `\_`)
	return "%" + escaped + "%"
}

func scanWebSession(rows *sql.Rows) (webmonitor.SessionRecord, bool, error) {
	var record webmonitor.SessionRecord
	var parentSessionID sql.NullString
	var createdMS, updatedMS, lastActivityMS, latestMS int64
	var turnStartedMS, lastTurnMS sql.NullInt64
	var matched bool

	view, err := scanView(
		rows,
		&record.Owner,
		&record.RootOrchestratorID,
		&parentSessionID,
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
		&matched,
		&record.Launch.Snapshot,
		&record.Launch.HasManagedAgent,
	)
	if err != nil {
		return webmonitor.SessionRecord{}, false, err
	}
	record.View = view
	if parentSessionID.Valid && parentSessionID.String != "" {
		record.ParentSessionID = mo.Some(parentSessionID.String)
	}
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
	return record, matched, nil
}
