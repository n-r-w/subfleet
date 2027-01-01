//go:build integration

package inspection

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// measuredSessionReader observes decoded rows while all reads still run against real SQLite snapshots.
type measuredSessionReader struct {
	*Service
	decoded int // Number of native events decoded across all intervals in a request.
}

// WithReadSnapshot wraps the pinned reader without replacing its queries.
func (r *measuredSessionReader) WithReadSnapshot(
	ctx context.Context,
	call func(webmonitor.SessionReadSnapshot) error,
) error {
	return r.Service.WithReadSnapshot(ctx, func(read webmonitor.SessionReadSnapshot) error {
		return call(&measuredSnapshot{
			SessionReadSnapshot: read,
			owner:               r,
		})
	})
}

// measuredSnapshot counts native bodies returned to the projector.
type measuredSnapshot struct {
	webmonitor.SessionReadSnapshot
	owner *measuredSessionReader
}

// ReadWebEventPage counts decoded native rows without changing the query or the returned facts.
func (r *measuredSnapshot) ReadWebEventPage(
	ctx context.Context,
	query webmonitor.WebEventQuery,
) ([]execution.HistoryEvent, error) {
	events, err := r.SessionReadSnapshot.ReadWebEventPage(ctx, query)
	r.owner.decoded += len(events)
	return events, err
}

// TestSessionWindowReadsBoundedAtomicGroups checks existing index use, bounded decode and retry isolation on SQLite.
func TestSessionWindowReadsBoundedAtomicGroups(t *testing.T) {
	t.Parallel()
	// Arrange short prompt intervals, a stopped event with two appended entries, and direct child retry data.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	seedSessionWindow(t, db)
	repo := &measuredSessionReader{
		Service: New(db.Reader),
		decoded: 0,
	}
	source := live.New()
	monitor := webmonitor.New(
		repo,
		source,
		nil,
		nil,
		"",
		mo.None[string](),
		gitworktree.New(hostfile.New(), 0),
		nil,
		nil,
		nil,
		nil,
	)
	query := web.SessionQuery{
		ID: "parent",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        1,
		},
	}

	// Act by reading the tail and explaining the same parent-first join used by the shared summary query.
	tail, err := monitor.GetSessionDetail(ctx, query)
	require.NoError(t, err)
	plan := explainSessionChildren(t, db.Reader)

	// Assert the empty child result is distinct from the refused candidate and the index walk starts from its parent.
	require.Len(t, tail.History, 1)
	require.Equal(t, mo.Some(""), tail.History[0].ChildSettlement.MustGet().Response)
	require.True(t, tail.HasBefore)
	require.False(t, tail.HasAfter)
	require.Equal(t, tail.History[0].Cursor, tail.Session.Summary.TranscriptCursor)
	require.NotContains(t, tail.SubagentRoles, "local-1")
	require.Contains(t, plan, "registrations_by_parent")
	require.Contains(t, plan, "session_id=? AND seq=?")
	require.NotContains(t, plan, "SCAN x")
	t.Logf("direct child plan: %s; native rows decoded for latest one-item read: %d / 65", plan, repo.decoded)
	require.LessOrEqual(t, repo.decoded, 3)

	// Act by stepping backwards through the refused candidate and then the multi-slot cursor.
	query.Page.Before = mo.Some(tail.History[0].Cursor)
	refused, err := monitor.GetSessionDetail(ctx, query)
	require.NoError(t, err)
	require.Len(t, refused.History, 1)
	require.True(t, refused.History[0].ChildSettlement.MustGet().Response.IsNone())
	require.EqualValues(t, "failed", refused.History[0].ChildSettlement.MustGet().Outcome)
	query.Page.Before = mo.Some(refused.History[0].Cursor)
	repo.decoded = 0
	paired, err := monitor.GetSessionDetail(ctx, query)
	require.NoError(t, err)

	// Assert both slots are returned atomically in append order; both page directions remain open.
	require.Len(t, paired.History, 2)
	require.Equal(t, paired.History[0].Cursor, paired.History[1].Cursor)
	require.Zero(t, paired.History[0].Slot)
	require.Equal(t, 1, paired.History[1].Slot)
	require.Equal(t, "answer", paired.History[0].Entry.MustGet().Kind)
	require.Equal(t, "interrupt_diagnostic", paired.History[1].Entry.MustGet().Kind)
	require.True(t, paired.HasBefore)
	require.True(t, paired.HasAfter)
	t.Logf("native rows decoded for the multi-slot cut and both probes: %d / 65", repo.decoded)
	require.Equal(t, 3, repo.decoded)
	query.Page.After, query.Page.Before = mo.Some(paired.History[0].Cursor-1), mo.None[int64]()
	forward, err := monitor.GetSessionDetail(ctx, query)
	require.NoError(t, err)
	require.Equal(t, paired.History, forward.History)

	// Act by seeking to the same committed rank without walking intervening prompts.
	repo.decoded = 0
	query.Page.After = mo.None[int64]()
	query.Page.Seek = mo.Some(paired.Position.Indices[0])
	sought, err := monitor.GetSessionDetail(ctx, query)
	require.NoError(t, err)

	// Assert both slots share one source rank and seeking decodes only the destination and its probes.
	require.Equal(t, paired.History, sought.History)
	require.Equal(t, paired.Position, sought.Position)
	require.Equal(t, sought.Position.Indices[0], sought.Position.Indices[1])
	require.EqualValues(t, 1, sought.Position.Within)
	require.LessOrEqual(t, repo.decoded, 3)

	// Act by reading the same session through task detail.
	task, err := monitor.GetTask(ctx, web.TaskQuery{
		ID: "root",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        1,
		},
	})
	require.NoError(t, err)

	// Assert the child settlement advances the same cursor in task and session detail.
	var cursor int64
	for _, session := range task.Sessions {
		if session.ID == query.ID {
			cursor = session.TranscriptCursor
		}
	}
	require.Equal(t, tail.Session.Summary.TranscriptCursor, cursor)

	// Act by comparing both pagination directions with chronological canonical replay.
	assertSessionPageReplay(t, monitor, query.ID)
	assertChildOnlySessionUpdate(t, db, monitor, source)
}

// assertChildOnlySessionUpdate checks the standalone SSE comparator at an unchanged native sequence.
func assertChildOnlySessionUpdate(t *testing.T, db *sqlite.Service, monitor *webmonitor.Service, source *live.Service) {
	t.Helper()
	// Arrange a subscriber that has already consumed the parent's native events and initial summary.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	stream, err := monitor.OpenStream(ctx, web.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.Some("parent"),
		AfterSeq:    65,
	})
	require.NoError(t, err)
	t.Cleanup(stream.Close)
	nextSummary := func() web.SessionDetail {
		t.Helper()
		for {
			frame, err := stream.ReadNext(ctx)
			require.NoError(t, err)
			if frame.Kind == web.StreamEventSessionUpdated {
				return frame.Session.MustGet()
			}
		}
	}
	before := nextSummary()

	// Act by committing only a direct child's terminal event and notifying its owner.
	const sqlEvent = `INSERT INTO session_events VALUES('child-1',3,2,'submission_failed','{"detail":"new failure"}',164);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES('root','owner','child-1',3);
 UPDATE sessions SET last_event_seq=3 WHERE id='child-1';`
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, sqlEvent)
		return err
	}))
	source.CallCommitted("owner")
	after := nextSummary()

	// Assert the parent advances its transcript watermark but not its event sequence.
	require.Equal(t, before.LastEventSeq, after.LastEventSeq)
	require.Greater(t, after.Summary.TranscriptCursor, before.Summary.TranscriptCursor)
}

// assertSessionPageReplay walks complete cursor groups from either edge using only the public page flags.
func assertSessionPageReplay(t *testing.T, monitor *webmonitor.Service, id string) {
	t.Helper()
	q := web.SessionQuery{
		ID: id,
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.Some(int64(0)),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        200,
		},
	}
	full, err := monitor.GetSessionDetail(t.Context(), q)
	require.NoError(t, err)
	require.False(t, full.HasAfter)
	for _, limit := range []int{1, 2, 50} {
		for _, forward := range []bool{true, false} {
			q.Page = web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.TupleToOption(int64(0), forward),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        limit,
			}
			var all []web.SessionActivity
			for {
				page, err := monitor.GetSessionDetail(t.Context(), q)
				require.NoError(t, err)
				require.NotEmpty(t, page.History)
				if forward {
					all = append(all, page.History...)
					if !page.HasAfter {
						break
					}
					q.Page.After = mo.Some(page.History[len(page.History)-1].Cursor)
				} else {
					all = append(page.History, all...)
					if !page.HasBefore {
						break
					}
					q.Page.Before = mo.Some(page.History[0].Cursor)
				}
				require.Less(t, len(all), len(full.History), "pagination did not progress")
			}
			require.Equal(t, full.History, all, "limit=%d forward=%t", limit, forward)
		}
	}
}

// seedSessionWindow installs many prompt intervals plus immediate and unrelated child events.
func seedSessionWindow(t *testing.T, db *sqlite.Service) {
	t.Helper()
	const setup = `
INSERT INTO orchestrators(id,token_hash,initialized_at_ms,last_local_seq) VALUES('root','owner',1,1);
INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json)
VALUES ('parent','root','parent','owner','local','pi_rpc','owner','/x','/x','parent',
 'idle',32,65,'h','1',1,1,1,'{}','{}');
INSERT INTO orchestrators(id,token_hash,initialized_at_ms,last_local_seq,parent_session_id)
VALUES('owner','sub',1,1,'parent'),('owner-alias','other-parent',1,1,'parent'),('elsewhere','other',1,1,NULL);
INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json)
VALUES ('collision','owner-alias','local-1','other-role','local','pi_rpc','owner','/x','/x','collision',
 'idle',1,0,'h','1',1,1,1,'{}','{}');
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<81)
INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json)
SELECT 'child-'||i,CASE WHEN i=1 THEN 'owner' ELSE 'elsewhere' END,'local-'||i,'worker','local','pi_rpc','owner',
 '/x','/x','child','idle',1,2,'h','1',1,1,1,'{}','{}' FROM n;
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<64)
INSERT INTO session_events SELECT 'parent',i,(i+1)/2,
 CASE i%2 WHEN 1 THEN 'turn_accepted' ELSE 'output' END,
 CASE i%2 WHEN 1 THEN '{"prompt":"task"}' ELSE '{"kind":"text","text":"progress"}' END,i FROM n;
INSERT INTO session_events VALUES
 ('parent',65,32,'turn_finished','{"outcome":"stopped","response":"answer","detail":"interrupted"}',65);
INSERT INTO session_events SELECT id,1,1,'submission_failed','{"detail":"refused"}',162
 FROM sessions WHERE id LIKE 'child-%';
INSERT INTO session_events SELECT id,2,1,'turn_finished','{"outcome":"completed"}',163
 FROM sessions WHERE id LIKE 'child-%';
INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms)
VALUES('child-1',1,'completed','',163,1);
INSERT INTO session_activity(task_id,caller_id,session_id,seq)
SELECT CASE WHEN s.orchestrator_id='elsewhere' THEN 'elsewhere' ELSE 'root' END,s.orchestrator_id,e.session_id,e.seq
FROM session_events e JOIN sessions s ON s.id=e.session_id ORDER BY e.created_at_ms,e.session_id;`
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), setup)
		return err
	}))
}

// explainSessionChildren records the actual plan for the shared parent-first settlement join.
func explainSessionChildren(t *testing.T, db *sql.DB) string {
	t.Helper()
	const query = `EXPLAIN QUERY PLAN SELECT max(a.cursor) ` + directChildEvents + ` WHERE child_owner.parent_session_id=?`
	rows, err := db.QueryContext(t.Context(), query, "parent")
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var plan string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
		plan += detail + "\n"
	}
	require.NoError(t, rows.Err())
	return plan
}

// TestReviewDirectories orders sessions across owners by launch time and stable ID.
func TestReviewDirectories(t *testing.T) {
	t.Parallel()
	// Arrange two sessions in one millisecond and a later child with a lower ID.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	seedSessionWindow(t, db)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(ctx, "UPDATE sessions SET created_at_ms=2 WHERE id='child-1'")
		return updateErr
	}))
	// Act across the full owner tree.
	origins, err := New(db.Reader).ReviewDirectories(ctx, "root")
	// Assert chat first, then time and ID irrespective of owner.
	require.NoError(t, err)
	require.Len(t, origins, 4)
	require.True(t, origins[0].SessionID.IsNone())
	require.Equal(t, "collision", origins[1].SessionID.OrEmpty())
	require.Equal(t, "parent", origins[2].SessionID.OrEmpty())
	require.Equal(t, "child-1", origins[3].SessionID.OrEmpty())
}
