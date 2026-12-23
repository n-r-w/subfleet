package inspection

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// directChildEvents follows the parent registration, its sessions and their event positions in index order.
const directChildEvents = `FROM orchestrators child_owner
 CROSS JOIN sessions child ON child.orchestrator_id=child_owner.id
 CROSS JOIN session_events x ON x.session_id=child.id AND x.kind IN ` + settlementKinds + `
 CROSS JOIN session_activity a ON a.session_id=x.session_id AND a.seq=x.seq`

// webSessionBaseColumns is the common summary layout for all session list and detail queries.
func webSessionBaseColumns() string {
	return viewrow.Columns + `, s.orchestrator_id, rt.root_orchestrator_id, so.parent_session_id,
 s.initiator, s.backend, s.driver,
 s.cwd, s.physical_cwd, rt.project_git_dir, rt.project_dir,
 s.created_at_ms, s.updated_at_ms, s.last_activity_at_ms, s.turn_started_at_ms, s.last_turn_at_ms,
 COALESCE(s.last_turn_at_ms, s.updated_at_ms),
 max(
   coalesce((SELECT max(a.cursor) FROM session_activity a WHERE a.session_id=s.id),0),
   coalesce((SELECT max(a.cursor) FROM managed_calls c
    JOIN session_activity a ON a.call_id=c.id AND a.phase IN ('tool_call','tool_effect','tool_result')
    WHERE c.caller_session=s.id AND c.tool IN ` + verifiedToolsSQL() + `),0),
   coalesce((SELECT max(a.cursor) ` + directChildEvents + ` WHERE child_owner.parent_session_id=s.id),0)
 )`
}

// queryProjectSummaryTx loads aggregate session counters for one canonical project identity.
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
    ` + projectCounts + `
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

// queryProjectRolesTx lists the distinct agent roles present in the given project.
func queryProjectRolesTx(
	ctx context.Context,
	tx *sql.Tx,
	projectGitDir, projectDir string,
) (_ []string, err error) {
	const statement = `WITH RECURSIVE ` + rootSessionsAllCTE + `
SELECT DISTINCT s.agent
FROM sessions s
` + activeProjectRoots + `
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

// queryProjectMatchingStatsTx counts matching sessions and root orchestrator groups under query filters.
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
` + statusSource + `
` + activeProjectRoots + `
WHERE ` + whereSQL

	if scanErr := tx.QueryRowContext(ctx, statement, args...).Scan(&totalMatching, &totalGroups); scanErr != nil {
		return 0, 0, fmt.Errorf("count matching project sessions: %w", scanErr)
	}
	return totalMatching, totalGroups, nil
}

// queryProjectGroupIDsPageTx returns one ordered page of root orchestrator IDs matching query filters.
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
` + statusSource + `
` + activeProjectRoots + `
WHERE ` + whereSQL + `
GROUP BY rt.root_orchestrator_id
ORDER BY
    MAX(` + sessionActive + `) DESC,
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

// queryProjectSessionPageTx loads sessions for one page of root orchestrator groups, preserving matching ancestors.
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
SELECT ` + webSessionBaseColumns() + `, (fo.session_id IS NOT NULL), ` + matchedExpr +
		webSessionLaunchColumns + viewrow.CurrentResult + activeProjectRoots + `
JOIN orchestrators so ON so.id = s.orchestrator_id
` + faultOverrideJoin + `
WHERE rt.project_git_dir = ? AND rt.project_dir = ?
  AND rt.root_orchestrator_id IN (` + strings.Join(placeholders, ",") + `)
ORDER BY (` + sessionActive + `) DESC,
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

// pruneUnmatchedAncestors retains only matching sessions and their ancestor chain, marking ancestors as context-only.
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

// buildOptionalFilterPredicates translates status, role, and search query filters into SQL predicates and args.
func buildOptionalFilterPredicates(query *webmonitor.ProjectSessionsQuery) (predicates []string, args []any) {
	if status, ok := query.Status.Get(); ok {
		predicates = append(predicates, sessionStatus+" = ?")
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

// buildProjectFilterWhere combines project identity predicates with optional session filters.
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

// escapeLikePattern lowercases raw text and escapes SQL LIKE wildcards for substring matching.
func escapeLikePattern(raw string) string {
	escaped := strings.ToLower(raw)
	escaped = strings.ReplaceAll(escaped, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `%`, `\%`)
	escaped = strings.ReplaceAll(escaped, `_`, `\_`)
	return "%" + escaped + "%"
}

// scanWebSession decodes a web monitor session row together with its filter-match flag.
func scanWebSession(rows *sql.Rows) (webmonitor.SessionRecord, bool, error) {
	var record webmonitor.SessionRecord
	var parentSessionID sql.NullString
	var createdMS, updatedMS, lastActivityMS, latestMS int64
	var turnStartedMS, lastTurnMS sql.NullInt64
	var matched bool

	view, err := viewrow.Scan(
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
		&record.TranscriptCursor,
		&record.HasWriteFault,
		&matched,
		&record.Launch.Snapshot,
		&record.Launch.HasManagedAgent, &record.Waiting,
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
