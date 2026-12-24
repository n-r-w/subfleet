package inspection

import (
	"database/sql"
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

// scanWebSession decodes a web session row.
func scanWebSession(rows *sql.Rows) (webmonitor.SessionRecord, error) {
	var record webmonitor.SessionRecord
	var parentSessionID sql.NullString
	var createdMS, updatedMS, lastActivityMS, latestMS int64
	var turnStartedMS, lastTurnMS sql.NullInt64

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
		&record.Launch.Snapshot,
		&record.Launch.HasManagedAgent, &record.Waiting,
	)
	if err != nil {
		return webmonitor.SessionRecord{}, err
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
	return record, nil
}
