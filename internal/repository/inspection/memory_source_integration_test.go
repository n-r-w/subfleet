//go:build integration

package inspection

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	policy "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// memoryFixture builds a managed tree with worktree siblings, a private project, and an external tree.
func memoryFixture(t *testing.T) (*Service, *sqlite.Service) {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const fixture = `
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd,git_common_dir,archived_at_ms) VALUES
 ('orch-1',1,'/main','/main/.git',NULL),('orch-2',2,'/linked','/main/.git',3),
 ('orch-3',3,'/private',NULL,NULL),('external',4,'/main','/main/.git',NULL);
 INSERT INTO managed_chats(orchestrator_id,configuration,title) VALUES
 ('orch-1','role','Edited title'),('orch-2','role','Archived'),('orch-3','role','Private');
 INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms,memory_excluded)
 VALUES (?1,'Private','/private',1,1,1),(?2,'Main project','/main',1,1,0);
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json)
 VALUES ('sf-1','orch-1','sf-1','worker','local','pi_rpc','owner','/other','/other','description',
 'running',2,5,'h','1',4,300,300,'{}','{}'),('external-child','external','sf-1','worker','local','pi_rpc','owner',
 '/main','/main','external','idle',1,0,'h','1',4,400,400,'{}','{}');
 INSERT INTO orchestrators(id,initialized_at_ms,parent_session_id) VALUES
 ('child-owner-a',1,'sf-1'),('child-owner-b',1,'sf-1');
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json)
 VALUES ('sf-2','child-owner-a','sf-1','one','local','pi_rpc','owner','/other','/other','child',
 'idle',1,2,'h','1',4,160,160,'{}','{}'),('sf-3','child-owner-b','sf-1','two','local','pi_rpc','owner',
 '/other','/other','child','idle',1,0,'h','1',4,170,170,'{}','{}');
 INSERT INTO session_events VALUES
 ('sf-1',1,1,'turn_accepted','{"prompt":"delegated prompt"}',71),
 ('sf-1',2,1,'output','{"kind":"text","text":"answer"}',72),
 ('sf-1',3,1,'turn_finished','{"outcome":"completed"}',73),
 ('sf-1',4,2,'turn_accepted','{"prompt":"open prompt"}',74),
 ('sf-1',5,2,'output','{"kind":"text","text":"open answer"}',75),
 ('sf-2',1,1,'turn_accepted','{"prompt":"nested prompt"}',61),
 ('sf-2',2,1,'turn_finished','{"outcome":"completed"}',62);
 INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms)
 VALUES ('sf-1',1,'completed','answer',73,2),('sf-2',1,'completed','',62,1);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq)
 SELECT 'orch-1',s.orchestrator_id,e.session_id,e.seq FROM session_events e JOIN sessions s ON s.id=e.session_id
 ORDER BY e.created_at_ms;
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,2,'working');
 INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES
 ('orch-1',1,'acknowledged','completed'),('orch-1',2,'acknowledged',NULL);
 INSERT INTO managed_messages(owner,id,revision,body,pending) VALUES('orch-1',1,1,?3,0);
 INSERT INTO managed_members(owner,attempt_id,position,message_id,item_id) VALUES('orch-1',1,0,1,'user');
 INSERT INTO managed_image_blobs(owner,part_id,content) VALUES('orch-1','img',x'0102');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body,outcome) VALUES
 (1,'orch-1',1,'input_sent','user',NULL,NULL),
 (2,'orch-1',1,'turn_finished','finish',NULL,'completed'),
 (3,'orch-1',2,'output','open','open output',NULL),
 (4,'orch-1',1,'steer_admitted','correction',NULL,NULL),
 (5,'orch-1',1,'outgoing_change','correction','{"exception":{"diagnostic":"private failure detail"}}',NULL),
 (6,'orch-1',1,'steer_posted','correction',NULL,NULL);
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,disposition,input,diagnostic)
 VALUES ('correction','steer','orch-1','','orch-1',1,1,'failed','saved correction','private failure detail');
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms,visibility) VALUES
 ('orch-1','orch-1',1,90,0),('orch-1','orch-1',4,90,2),('orch-1','orch-1',5,90,1),('orch-1','orch-1',6,90,0),
 ('orch-1','orch-1',2,91,0),('orch-1','orch-1',3,92,0);
 INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool,target_id,caller_session,caller_prompt) VALUES
 ('spawn','orch-1',0,1,'subagent_start','sf-1',NULL,NULL),
 ('nested','child-owner-a',0,NULL,'subagent_wait',NULL,'sf-1',1),
 ('flow','orch-1',0,1,'workflow_transition','run',NULL,NULL);
 INSERT INTO call_targets(call_id,ordinal,local_id,session_id) VALUES('nested',0,'sf-1','sf-2');
 INSERT INTO session_activity(task_id,caller_id,call_id,phase,created_at_ms) VALUES
 ('orch-1','orch-1','spawn','tool_call',93),('orch-1','child-owner-a','nested','tool_call',94),
 ('orch-1','orch-1','flow','tool_call',95),('orch-1','orch-1','flow','tool_effect',96);
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id)
 VALUES ('run','flow','','','','{}','[]','[]','next',2,'active',96,97,'orch-1');
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,to_stage_id,created_at_ms)
 VALUES ('run',2,'transition','flow','next',97);
 INSERT INTO session_activity(task_id,caller_id,run_id,revision,created_at_ms,workflow_subms_ns)
 VALUES ('orch-1','orch-1','run',2,97,0);`
		_, err := tx.ExecContext(
			ctx,
			fixture,
			projectid.Key("", "/private"),
			projectid.Key("/main/.git", "/main"),
			strings.Repeat("界", 250),
		)
		return err
	}))
	return New(db.Reader), db
}

// TestMemorySourcePlans checks that activity reads are driven by scoped index lookups.
func TestMemorySourcePlans(t *testing.T) {
	t.Parallel()
	// Arrange the production schema.
	_, db := memoryFixture(t)
	const activityScan = `SCAN (a|h|session_activity)\b`
	for _, cursor := range []int64{0, 10} {
		// Act on full and incremental managed reads.
		plan := explainTaskQuery(t, db, managedAttemptPositions, "orch-1", cursor, true)
		// Assert both journal branches probe unique activity keys.
		require.Contains(t, plan, "managed_items")
		require.Contains(t, plan, "call_evidence")
		require.Regexp(
			t,
			`SEARCH a USING COVERING INDEX sqlite_autoindex_session_activity_\d+ \(managed_event=\?\)`,
			plan,
		)
		require.Regexp(t, `SEARCH a USING COVERING INDEX sqlite_autoindex_session_activity_\d+ \(call_id=\?\)`, plan)
		require.NotRegexp(t, activityScan, plan)
	}
	// Act on both eligibility projections.
	roots := explainTaskQuery(t, db, memoryRootQuery(false, true))
	children := explainTaskQuery(t, db, memoryChildrenQuery(true), "")
	// Assert each watermark component has a scoped access path.
	plainRoots := explainTaskQuery(t, db, memoryRootQuery(false, false))
	plainChildren := explainTaskQuery(t, db, memoryChildrenQuery(false), "")
	require.Equal(t, strings.Count(plainRoots, "task_cursor")+1, strings.Count(roots, "task_cursor"))
	require.NotContains(t, plainChildren, "session_activity")
	require.NotContains(t, plainChildren, "caller_actions")
	require.NotRegexp(t, activityScan, roots)
	for _, key := range []string{
		"caller_actions", "(call_id=?)", "(session_id=? AND attempt_id=?)",
		"registrations_by_parent", "settlement_events", "(session_id=?)", "(session_id=? AND seq=?)",
	} {
		require.Contains(t, children, key)
	}
	require.NotRegexp(t, activityScan, children)
}

// TestMemorySourceWatermarks distinguishes parent evidence from unrelated descendant activity.
func TestMemorySourceWatermarks(t *testing.T) {
	t.Parallel()
	// Arrange a root with a nested caller and a child awaiting admission.
	source, db := memoryFixture(t)
	ctx := t.Context()
	filter := memory.HistoryFilter{
		Scope:             policy.ScopeCurrent,
		RootID:            "orch-1",
		ProjectKey:        "",
		GroupFilter:       projectgroup.Filter{},
		ConversationKey:   mo.None[string](),
		IncludeArchived:   false,
		IncludeDelegated:  true,
		IncludeWatermarks: false,
	}
	resolve := func() map[string]memory.Watermark {
		t.Helper()
		eligible, err := source.ResolveEligibleConversations(ctx, filter)
		require.NoError(t, err)
		return eligible.Watermarks
	}
	latest := func() int64 {
		t.Helper()
		var cursor int64
		require.NoError(t, db.Reader.QueryRowContext(ctx, "SELECT max(cursor) FROM session_activity").Scan(&cursor))
		return cursor
	}
	root := memory.Watermark{
		SourceCursor: latest(),
		EventSeq:     0,
	}
	// Act and assert: bounds are opt-in, including a zero bound for an inactive child.
	require.Nil(t, resolve())
	filter.IncludeWatermarks = true
	initial := resolve()
	require.Equal(t, root, initial["orch-1"])
	require.Contains(t, initial, "sf-3")
	require.Zero(t, initial["sf-3"])
	// Act and assert: a nested action changes only the delegated caller.
	memoryExec(
		t,
		db,
		`INSERT INTO managed_calls(id,owner,epoch,tool,target_id,target_attempt,caller_session,caller_prompt)
 VALUES ('start','child-owner-b',0,'subagent_start','sf-3',1,'sf-1',2);
 INSERT INTO session_activity(task_id,caller_id,call_id,phase,created_at_ms)
 VALUES ('orch-1','child-owner-b','start','tool_call',110)`,
	)
	called := resolve()
	require.Equal(t, root, called["orch-1"])
	require.Equal(t, memory.Watermark{
		SourceCursor: latest(),
		EventSeq:     5,
	}, called["sf-1"])
	// Act and assert: delayed target admission advances both caller evidence and native activity.
	memoryExec(t, db, `INSERT INTO session_events VALUES ('sf-3',1,1,'turn_accepted','{}',111);
 INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase,evidence_seq)
 VALUES ('sf-3',1,1,'accepted',1);
 UPDATE sessions SET last_event_seq=1 WHERE id='sf-3';
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','child-owner-b','sf-3',1)`)
	admitted := resolve()
	require.Equal(t, memory.Watermark{
		SourceCursor: latest(),
		EventSeq:     5,
	}, admitted["sf-1"])
	require.Equal(t, memory.Watermark{
		SourceCursor: latest(),
		EventSeq:     1,
	}, admitted["sf-3"])
	// Act and assert: steering admission can arrive after the caller's last phase too.
	memoryExec(
		t,
		db,
		`INSERT INTO managed_calls(id,owner,epoch,tool,target_id,target_attempt,caller_session,caller_prompt)
 VALUES ('steer','child-owner-b',0,'subagent_send','sf-3',2,'sf-1',2);
 INSERT INTO session_activity(task_id,caller_id,call_id,phase,created_at_ms)
 VALUES ('orch-1','child-owner-b','steer','tool_call',111);
 INSERT INTO session_events VALUES ('sf-3',2,1,'turn_steered','{}',112);
 INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase,evidence_seq)
 VALUES ('sf-3',2,1,'accepted',2);
 UPDATE sessions SET last_event_seq=2 WHERE id='sf-3';
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','child-owner-b','sf-3',2)`,
	)
	require.Equal(t, memory.Watermark{
		SourceCursor: latest(),
		EventSeq:     5,
	}, resolve()["sf-1"])
	// Act: settle the child and then release its idle handle.
	memoryExec(t, db, `INSERT INTO session_events VALUES ('sf-3',3,1,'turn_finished','{}',113);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','child-owner-b','sf-3',3)`)
	settled := latest()
	memoryExec(t, db, `INSERT INTO session_events VALUES ('sf-3',4,1,'session_suspended','{}',114);
 UPDATE sessions SET last_event_seq=4 WHERE id='sf-3';
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','child-owner-b','sf-3',4)`)
	suspended := resolve()
	// Assert only settlement advances the parent, and neither event advances the root.
	require.Equal(t, root, suspended["orch-1"])
	require.Equal(t, memory.Watermark{
		SourceCursor: settled,
		EventSeq:     5,
	}, suspended["sf-1"])
	require.Equal(t, memory.Watermark{
		SourceCursor: latest(),
		EventSeq:     4,
	}, suspended["sf-3"])
}

// TestMemorySourceEligibility exercises authoritative scope, ownership, paging and dirty resolution.
func TestMemorySourceEligibility(t *testing.T) {
	t.Parallel()
	// Arrange an active and archived worktree chat, a private chat, and nested workers.
	source, _ := memoryFixture(t)
	ctx := t.Context()
	key := projectid.Key("/main/.git", "/main")
	filter := memory.HistoryFilter{
		IncludeWatermarks: false,
		Scope:             policy.ScopeAll,
		RootID:            "",
		ProjectKey:        "",
		GroupFilter:       projectgroup.Filter{},
		ConversationKey:   mo.None[string](),
		IncludeArchived:   false,
		IncludeDelegated:  true,
	}
	// Act and assert: archived, private and external roots cannot appear among active results.
	eligible, err := source.ResolveEligibleConversations(ctx, filter)
	require.NoError(t, err)
	require.True(t, eligible.ExcludedProjectsOmitted)
	require.Len(t, eligible.Roots, 1)
	require.Len(t, eligible.Conversations, 4)
	require.Equal(t, "sf-1", eligible.Conversations[0].Key)
	require.Equal(t, "Main project", eligible.Roots["orch-1"].ProjectName)
	// Act and assert: exact workspace targets inherit the root worktree key.
	filter.Scope, filter.ProjectKey, filter.IncludeArchived = policy.ScopeWorkspace, key, true
	filter.ConversationKey = mo.Some("sf-2")
	eligible, err = source.ResolveEligibleConversations(ctx, filter)
	require.NoError(t, err)
	require.False(t, eligible.ExcludedProjectsOmitted)
	require.Len(t, eligible.Conversations, 1)
	require.Equal(t, key, eligible.Conversations[0].ProjectKey)
	// Act and assert: paging hydrates only matching roots and preserves the historical opening prompt.
	filter.ConversationKey = mo.None[string]()
	page, err := source.ListSessionsPage(
		ctx,
		memory.SessionsQuery{
			Filter: filter,
			Limit:  1,
			Offset: 0,
			Since:  mo.None[time.Time](),
			Until:  mo.None[time.Time](),
		},
	)
	require.NoError(t, err)
	require.True(t, page.HasMore)
	require.Len(t, page.Sessions, 1)
	first := page.Sessions[0]
	require.Equal(t, "Edited title", first.Root.Title)
	require.Equal(t, strings.Repeat("界", 240), first.OpeningPrompt)
	require.Equal(t, 2, first.Turns)
	page, err = source.ListSessionsPage(
		ctx,
		memory.SessionsQuery{
			Filter: filter,
			Limit:  1,
			Offset: 1,
			Since:  mo.Some(time.UnixMilli(2)),
			Until:  mo.None[time.Time](),
		},
	)
	require.NoError(t, err)
	require.False(t, page.HasMore)
	require.Len(t, page.Sessions, 1)
	require.True(t, page.Sessions[0].Root.Archived)
	// Act and assert: colliding local IDs across registrations remain distinct.
	children, err := source.ResolveDirectChildren(ctx, "sf-1")
	require.NoError(t, err)
	require.Len(t, children, 2)
	require.Equal(t, children[0].LocalSessionID, children[1].LocalSessionID)
	require.Equal(t, "sf-2", children[0].Key)
	require.Equal(t, "sf-3", children[1].Key)
	require.Equal(t, key, children[0].ProjectKey)
	require.Equal(t, key, children[1].ProjectKey)
	// Act and assert: identity, durable exclusion, and counts distinguish nonexistence from exclusion.
	identity, err := source.ResolveConversationIdentity(ctx, "sf-2")
	require.NoError(t, err)
	require.Equal(t, "orch-1", identity.MustGet().RootID)
	unknown, err := source.ResolveConversationIdentity(ctx, "external-child")
	require.NoError(t, err)
	require.True(t, unknown.IsNone())
	excluded, err := source.ResolveRootEligibility(ctx, "orch-3")
	require.NoError(t, err)
	require.True(t, excluded.MustGet().MemoryExcluded)
	external, err := source.ResolveRootEligibility(ctx, "external")
	require.NoError(t, err)
	require.True(t, external.IsNone())
	counts, err := source.ResolveProjectCounts(ctx, key)
	require.NoError(t, err)
	require.Equal(t, memory.ProjectMemoryCounts{
		Excluded:           false,
		ChatsCount:         2,
		ArchivedChatsCount: 1,
	}, counts)
	// Act by reading nested and external session metadata under the same project policy.
	nested, found, err := source.GetWebSession(ctx, "sf-2")
	externalSession, externalFound, externalErr := source.GetWebSession(ctx, "external-child")
	// Assert the managed nested session is eligible but the external session is not.
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, nested.MemoryEligible)
	require.NoError(t, externalErr)
	require.True(t, externalFound)
	require.False(t, externalSession.MemoryEligible)

	// Act and assert: duplicate notifications don't duplicate candidates; a full scan sees archived chats too.
	dirty, err := source.ListDirtyCandidates(
		ctx,
		[]string{"external-child", "orch-3", "child-owner-a", "child-owner-a", "sf-2"},
		false,
	)
	require.NoError(t, err)
	require.Len(t, dirty, 3)
	require.ElementsMatch(t, []string{"orch-1", "sf-1", "sf-2"}, []string{dirty[0].Key, dirty[1].Key, dirty[2].Key})
	all, err := source.ListDirtyCandidates(ctx, nil, true)
	require.NoError(t, err)
	require.Len(t, all, 5)
	dirty, err = source.ListDirtyCandidates(ctx, nil, false)
	require.NoError(t, err)
	require.Empty(t, dirty)
}

// TestMemorySourceCheckoutProvenance verifies that ready and historical bindings share checkout identity.
func TestMemorySourceCheckoutProvenance(t *testing.T) {
	t.Parallel()
	// Arrange explicit and inferred roots, including a removed worktree whose path was reused.
	source, db := memoryFixture(t)
	ctx := t.Context()
	key := projectid.Key("/main/.git", "/main")
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const fixture = `
 INSERT INTO worktrees(id,project_key,path,ownership,last_known_branch,created_branch,status,
                       created_at_ms,updated_at_ms,removed_at_ms) VALUES
 ('a',?1,'/wt-a','managed','renamed','original','ready',1,1,NULL),
 ('nested',?1,'/wt-a/nested','managed','','nested-branch','ready',1,1,NULL),
 ('b',?1,'/wt-b','managed',NULL,'created','ready',1,1,NULL),
 ('gone',?1,'/wt-a','managed','historical','old','removed',1,1,2);
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd,git_common_dir,worktree_id) VALUES
 ('bound',5,'/wt-a','/main/.git','a'),('bound-subdir',6,'/wt-a/docs','/main/.git','a'),
 ('unbound',7,'/wt-a','/main/.git',NULL),('unbound-subdir',8,'/wt-a/docs','/main/.git',NULL),
 ('unbound-nested',9,'/wt-a/nested/docs','/main/.git',NULL),('created',10,'/wt-b','/main/.git','b'),
 ('removed',11,'/wt-a/docs','/main/.git','gone'),('sibling',12,'/wt-ab/docs','/main/.git',NULL);
 INSERT INTO managed_chats(orchestrator_id,configuration)
 SELECT id,'role' FROM orchestrators WHERE initialized_at_ms BETWEEN 5 AND 12;`
		_, err := tx.ExecContext(ctx, fixture, key)
		return err
	}))

	// Act by reading workspace results from one snapshot.
	eligible, err := source.ResolveEligibleConversations(ctx, memory.HistoryFilter{
		IncludeWatermarks: false,
		Scope:             policy.ScopeWorkspace,
		ProjectKey:        key,
		RootID:            "orch-1",
		GroupFilter:       projectgroup.Filter{},
		ConversationKey:   mo.None[string](),
		IncludeArchived:   true,
		IncludeDelegated:  false,
	})

	// Assert canonical checkout identity, branch precedence, and active state.
	require.NoError(t, err)
	type provenance struct {
		path   string
		branch mo.Option[string]
		active bool
	}
	want := map[string]provenance{
		"orch-1":         {path: "/main", branch: mo.None[string](), active: false},
		"bound":          {path: "/wt-a", branch: mo.Some("renamed"), active: true},
		"bound-subdir":   {path: "/wt-a", branch: mo.Some("renamed"), active: true},
		"unbound":        {path: "/wt-a", branch: mo.Some("renamed"), active: true},
		"unbound-subdir": {path: "/wt-a", branch: mo.Some("renamed"), active: true},
		"unbound-nested": {path: "/wt-a/nested", branch: mo.Some("nested-branch"), active: true},
		"created":        {path: "/wt-b", branch: mo.Some("created"), active: true},
		"removed":        {path: "/wt-a", branch: mo.Some("historical"), active: false},
		"sibling":        {path: "/wt-ab/docs", branch: mo.None[string](), active: false},
	}
	for id, expected := range want {
		root, ok := eligible.Roots[id]
		require.True(t, ok, id)
		require.Equal(t, expected, provenance{
			path:   root.CheckoutPath,
			branch: root.Branch,
			active: root.WorktreeActive,
		}, id)
	}
}

// TestMemorySourceBoundsAndPolicyError checks exact scope, recency bounds, and missing versus unreadable policy.
func TestMemorySourceBoundsAndPolicyError(t *testing.T) {
	t.Parallel()
	// Arrange with one project that has no registry entry, while retaining its managed roots.
	source, db := memoryFixture(t)
	ctx := t.Context()
	memoryExec(t, db, `DELETE FROM projects WHERE name='Main project'`)
	filter := memory.HistoryFilter{
		IncludeWatermarks: false,
		Scope:             policy.ScopeCurrent,
		RootID:            "orch-1",
		ProjectKey:        "",
		GroupFilter:       projectgroup.Filter{},
		ConversationKey:   mo.None[string](),
		IncludeArchived:   true,
		IncludeDelegated:  false,
	}
	// Act and assert: registry absence does not exclude the root and its name falls back to the navigation origin.
	eligible, err := source.ResolveEligibleConversations(ctx, filter)
	require.NoError(t, err)
	require.False(t, eligible.ExcludedProjectsOmitted)
	require.Len(t, eligible.Conversations, 1)
	require.Equal(t, "main", eligible.Roots["orch-1"].ProjectName)
	// Act and assert: an empty scope stays empty, and exact child keys cannot bypass root-only selection.
	noScope := filter
	noScope.Scope = policy.ScopeNone
	none, err := source.ResolveEligibleConversations(ctx, noScope)
	require.NoError(t, err)
	require.Empty(t, none.Conversations)
	query := memory.SessionsQuery{
		Filter: noScope,
		Limit:  1,
		Offset: 0,
		Since:  mo.None[time.Time](),
		Until:  mo.None[time.Time](),
	}
	page, err := source.ListSessionsPage(ctx, query)
	require.NoError(t, err)
	require.Empty(t, page.Sessions)
	require.False(t, page.HasMore)
	query.Filter = filter
	query.Filter.ConversationKey = mo.Some("sf-1")
	page, err = source.ListSessionsPage(ctx, query)
	require.NoError(t, err)
	require.Empty(t, page.Sessions)
	require.False(t, page.HasMore)
	query.Filter.ConversationKey, query.Until = mo.None[string](), mo.Some(time.UnixMilli(90))
	page, err = source.ListSessionsPage(ctx, query)
	require.NoError(t, err)
	require.Empty(t, page.Sessions)
	require.False(t, page.HasMore)
	query.Until, query.Since = mo.None[time.Time](), mo.Some(time.UnixMilli(200))
	page, err = source.ListSessionsPage(ctx, query)
	require.NoError(t, err)
	require.Empty(t, page.Sessions)
	require.False(t, page.HasMore)
	// Act and assert: missing or external parents and empty identifiers are not managed targets.
	children, err := source.ResolveDirectChildren(ctx, "external")
	require.NoError(t, err)
	require.Empty(t, children)
	root, err := source.ResolveRootEligibility(ctx, "")
	require.NoError(t, err)
	require.True(t, root.IsNone())

	// Act: make the policy store unreadable, rather than merely missing one project row.
	memoryExec(t, db, `ALTER TABLE projects RENAME TO unavailable_projects`)
	// Assert failure is propagated instead of interpreting it as an included project.
	_, err = source.ResolveEligibleConversations(ctx, filter)
	require.Error(t, err)
	_, err = source.ListSessionsPage(ctx, query)
	require.Error(t, err)
	_, err = source.ResolveProjectCounts(ctx, projectid.Key("/main/.git", "/main"))
	require.Error(t, err)
	_, err = source.ResolveConversationIdentity(ctx, "orch-1")
	require.Error(t, err)
	_, err = source.ResolveConversationIdentity(ctx, "sf-1")
	require.Error(t, err)
	_, err = source.ReadManagedConversation(ctx, memory.ConversationRead{
		Key:         "orch-1",
		After:       memory.Watermark{},
		SettledOnly: true,
	})
	require.Error(t, err)
	_, err = source.ReadDelegatedConversation(ctx, memory.ConversationRead{
		Key:         "sf-1",
		After:       memory.Watermark{},
		SettledOnly: true,
	})
	require.Error(t, err)
}

// TestMemorySourceReads exercises settled and open reads, repeat reads, and verified anchors.
func TestMemorySourceReads(t *testing.T) {
	t.Parallel()
	// Arrange recorded managed and native turns with independent journal and settlement points.
	source, db := memoryFixture(t)
	ctx := t.Context()
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE managed_messages SET images='[{"id":"img"}]' WHERE owner='orch-1'`)
		return err
	}))
	// Act without a memory index or enabled search provider.
	reader := memory.New(nil, source, nil, nil, nil, config.MemoryConfig{})
	history, err := reader.SuggestionHistory(ctx, "orch-1", 0)
	// Assert the open attempt affects eligibility but not settled context.
	require.NoError(t, err)
	require.Equal(t, "Edited title", history.Title)
	require.Equal(t, int64(2), history.LatestTurnID)
	require.True(t, history.LatestOutcome.IsNone())
	require.Len(t, history.Turns, 1)
	for _, fragment := range []string{"[image attached]", "saved correction", "subagent", "completed"} {
		require.Contains(t, history.Turns[0], fragment)
	}
	// Act and assert: the incremental managed source returns complete affected turns and no image metadata.
	managed, err := source.ReadManagedConversation(
		ctx,
		memory.ConversationRead{
			Key:         "orch-1",
			After:       memory.Watermark{},
			SettledOnly: true,
		},
	)
	require.NoError(t, err)
	require.Len(t, managed.Attempts, 1)
	attempt := managed.Attempts[0]
	require.Equal(t, int64(1), attempt.ID)
	require.Len(t, attempt.Items, 4)
	require.Empty(t, attempt.Items[0].Item.Images)
	require.Equal(t, strings.Repeat("界", 250), attempt.Items[0].Item.Text)
	require.Equal(t, execution.SteerPosted, attempt.Items[1].Kind)
	require.Equal(t, "saved correction", attempt.Items[1].Item.Text)
	require.Empty(t, attempt.Items[1].Item.Diagnostic)
	require.Equal(t, "sf-1", attempt.Calls[0].Action.TargetID.MustGet())
	require.Len(t, attempt.WorkflowCalls, 1)
	require.Equal(t, attempt.Items[3].Cursor, attempt.WorkflowCalls[0].EffectCursor.MustGet())
	require.True(t, attempt.Items[3].Workflow.IsSome())
	again, err := source.ReadManagedConversation(
		ctx,
		memory.ConversationRead{
			Key:         "orch-1",
			After:       managed.Watermark,
			SettledOnly: true,
		},
	)
	require.NoError(t, err)
	require.Empty(t, again.Attempts)
	open, err := source.ReadManagedConversation(
		ctx,
		memory.ConversationRead{
			Key:         "orch-1",
			After:       memory.Watermark{},
			SettledOnly: false,
		},
	)
	require.NoError(t, err)
	require.Len(t, open.Attempts, 2)

	// Arrange a later settled attempt already covered by the reader's cursor.
	memoryExec(t, db, `UPDATE managed_attempts SET outcome='completed' WHERE owner='orch-1' AND id=2;
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,outcome)
 VALUES (7,'orch-1',2,'turn_finished','end','completed');
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms) VALUES ('orch-1','orch-1',7,100)`)
	// Act from the previous settlement cursor.
	later, err := source.ReadManagedConversation(ctx, memory.ConversationRead{
		Key:         "orch-1",
		After:       managed.Watermark,
		SettledOnly: true,
	})
	// Assert only the newly settled attempt advanced.
	require.NoError(t, err)
	require.Len(t, later.Attempts, 1)
	require.Equal(t, int64(2), later.Attempts[0].ID)
	// Act: a late verified completion changes a settled attempt after the cursor.
	memoryExec(t, db, `INSERT INTO session_activity(task_id,caller_id,call_id,phase,created_at_ms)
 VALUES ('orch-1','orch-1','spawn','tool_result',101)`)
	updated, err := source.ReadManagedConversation(ctx, memory.ConversationRead{
		Key:         "orch-1",
		After:       later.Watermark,
		SettledOnly: true,
	})
	// Assert replay preserves the complete suffix and original invocation anchor.
	require.NoError(t, err)
	require.Len(t, updated.Attempts, 2)
	require.Equal(t, later.Attempts[0], updated.Attempts[1])
	require.Equal(t, attempt.Items, updated.Attempts[0].Items)
	require.Equal(t, attempt.Calls[0].Cursor, updated.Attempts[0].Calls[0].Cursor)
	require.Greater(t, updated.Watermark.SourceCursor, later.Watermark.SourceCursor)
	// Act and assert: settled replay has the journal call and nested terminal point but not open text.
	native, err := source.ReadDelegatedConversation(
		ctx,
		memory.ConversationRead{
			Key:         "sf-1",
			After:       memory.Watermark{},
			SettledOnly: true,
		},
	)
	require.NoError(t, err)
	require.Len(t, native.Events, 3)
	require.Len(t, native.Positions, 3)
	require.Len(t, native.Actions, 1)
	require.Len(t, native.Points, 2)
	require.Empty(t, native.Settlements[memory.ChildPointKey{
		SessionID: "sf-2",
		Seq:       2,
	}].Response.MustGet())
	require.Equal(t, int64(3), native.Watermark.EventSeq)

	// Act and assert: local Find also gets the committed text of the still-open prompt.
	local, err := source.ReadDelegatedConversation(ctx, memory.ConversationRead{
		Key:         "sf-1",
		After:       memory.Watermark{},
		SettledOnly: false,
	})
	require.NoError(t, err)
	require.Len(t, local.Events, 5)
	require.Equal(t, "open answer", local.Events[4].Facts.Text.MustGet())

	// Act and assert: an unchanged settled source does not return the open prompt or old points again.
	unchanged, err := source.ReadDelegatedConversation(ctx, memory.ConversationRead{
		Key:         "sf-1",
		After:       native.Watermark,
		SettledOnly: true,
	})
	require.NoError(t, err)
	require.Empty(t, unchanged.Events)
	require.Empty(t, unchanged.Points)
	require.Equal(t, native.Watermark, unchanged.Watermark)

	// Arrange delivered steering followed by late output from the predecessor and a final child result.
	memoryExec(t, db, `INSERT INTO session_events VALUES
 ('sf-1',6,3,'input_queued','{"prompt":"follow-up"}',102),
 ('sf-1',7,3,'turn_steered','{"prompt":"follow-up"}',103),
 ('sf-1',8,2,'output','{"kind":"text","text":"late predecessor evidence"}',104),
 ('sf-1',9,3,'turn_finished','{"outcome":"completed"}',105);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES
 ('orch-1','orch-1','sf-1',6),('orch-1','orch-1','sf-1',7),('orch-1','orch-1','sf-1',8),('orch-1','orch-1','sf-1',9);
 UPDATE sessions SET last_event_seq=9,prompt_number=3 WHERE id='sf-1';
 INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms)
 VALUES ('sf-1',3,'completed','child verdict',105,28)`)
	// Act by replaying the settled chain incrementally and from the beginning.
	settled, err := source.ReadDelegatedConversation(ctx, memory.ConversationRead{
		Key:         "sf-1",
		After:       native.Watermark,
		SettledOnly: true,
	})
	require.NoError(t, err)
	full, err := source.ReadDelegatedConversation(ctx, memory.ConversationRead{
		Key:         "sf-1",
		After:       memory.Watermark{},
		SettledOnly: true,
	})
	// Assert the settled replay includes the original prompt, its late output, and the final prompt.
	require.NoError(t, err)
	require.Len(t, settled.Events, 6)
	require.Equal(t, full.Events[3:], settled.Events)
	require.Equal(t, full.Watermark, settled.Watermark)
	require.EqualValues(t, 2, settled.Events[0].PromptNumber)
	require.EqualValues(t, 2, settled.Events[4].PromptNumber)
	require.EqualValues(t, 9, settled.Watermark.EventSeq)
	// Act using the agent Scan path and local parent Find with memory disabled.
	root, err := source.ResolveRootEligibility(ctx, "orch-1")
	require.NoError(t, err)
	var cfg config.MemoryConfig
	cfg.Enabled = true
	agent := memory.New(nil, source, nil, nil, nil, cfg)
	var caller mcp.CallerContext
	caller.RootID, caller.RootProjectKey, caller.ConversationKey = "orch-1", root.MustGet().ProjectKey, "sf-1"
	caller.MaxScope = policy.ScopeCurrent
	scan, scanErr := agent.Scan(ctx, caller, mcp.ScanRequest{
		Offset:    0,
		BlockType: "",
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Query:     "open answer",
		TargetID:  mo.None[string](),
		Limit:     1,
	})
	localOnly := memory.New(nil, source, nil, nil, nil, config.MemoryConfig{})
	found, findErr := localOnly.FindInConversation(ctx, web.FindRequest{
		TaskID:    mo.Some("orch-1"),
		SessionID: mo.None[string](),
		Query:     "child verdict",
		Offset:    0,
		Limit:     10,
	})
	// Assert pre-steer evidence remains searchable and the parent match uses the child's independent anchor.
	require.NoError(t, scanErr)
	require.Equal(t, 1, scan.TotalMatches)
	require.NoError(t, findErr)
	require.Equal(t, 1, found.TotalEntries)
	require.Len(t, found.Matches, 1)
	require.Equal(t, full.Positions[9].Cursor, found.Matches[0].AnchorCursor)
	require.Zero(t, found.Matches[0].AnchorSlot)
	settledParent, err := source.ReadManagedConversation(ctx, memory.ConversationRead{
		Key:         "orch-1",
		After:       memory.Watermark{},
		SettledOnly: true,
	})
	require.NoError(t, err)
	require.Empty(t, settledParent.ChildSettlements)
	_, err = source.ReadDelegatedConversation(
		ctx,
		memory.ConversationRead{
			Key:         "external-child",
			After:       memory.Watermark{},
			SettledOnly: false,
		},
	)
	require.ErrorIs(t, err, policy.ErrTargetNotFound)
	_, err = source.ReadManagedConversation(ctx, memory.ConversationRead{
		Key:         "sf-1",
		After:       memory.Watermark{},
		SettledOnly: false,
	})
	require.ErrorIs(t, err, policy.ErrTargetNotFound)
}

// TestSuggestionHistoryDelta assigns independent workflow and child points to the next settlement.
func TestSuggestionHistoryDelta(t *testing.T) {
	t.Parallel()
	// Arrange a journaled transition after the first settlement and standalone operator events.
	source, db := memoryFixture(t)
	ctx := t.Context()
	reader := memory.New(nil, source, nil, nil, nil, config.MemoryConfig{})
	first, err := reader.SuggestionHistory(ctx, "orch-1", 0)
	require.NoError(t, err)
	memoryExec(t, db, `UPDATE workflow_runs SET status='replaced',revision=3 WHERE id='run';
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,
 visited_json,stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id)
 VALUES ('new-run','other','','','','{}','[]','[]','start',1,'active',102,102,'orch-1');
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,successor_id,successor_workflow_id,created_at_ms)
 VALUES ('run',3,'replace','flow','new-run','other',101);
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,to_stage_id,created_at_ms)
 VALUES ('new-run',1,'activate','other','start',102);
 INSERT INTO session_activity(task_id,caller_id,run_id,revision,created_at_ms,workflow_subms_ns)
 VALUES ('orch-1','orch-1','run',3,101,0),('orch-1','orch-1','new-run',1,102,0);
 INSERT INTO session_events VALUES ('sf-1',6,2,'turn_finished','{"outcome":"completed"}',103);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','orch-1','sf-1',6);
 UPDATE managed_attempts SET outcome='stopped' WHERE owner='orch-1' AND id=2;
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,outcome,diagnostic)
 VALUES (7,'orch-1',2,'turn_finished','finish','stopped','canceled');
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms,visibility)
 VALUES ('orch-1','orch-1',7,104,0)`)
	// Act from the submitted cursor and from a fresh epoch.
	delta, err := reader.SuggestionHistory(ctx, "orch-1", first.Cursor)
	require.NoError(t, err)
	seed, err := reader.SuggestionHistory(ctx, "orch-1", 0)
	require.NoError(t, err)
	// Assert each transition appears once, including the tool event, only in the new snapshot.
	require.Positive(t, first.Cursor)
	require.Greater(t, delta.Cursor, first.Cursor)
	require.Len(t, delta.Turns, 1)
	require.Len(t, seed.Turns, 2)
	require.Equal(t, first.Turns[0], seed.Turns[0])
	require.Equal(t, seed.Turns[1], delta.Turns[0])
	require.Equal(t, int64(2), delta.LatestTurnID)
	require.Equal(t, mo.Some(execution.Stopped), delta.LatestOutcome)
	for _, fragment := range []string{"transition", "replace", "activate", "next", "other", "subagent", "canceled"} {
		require.Equal(t, 1, strings.Count(delta.Turns[0], fragment), fragment)
	}
	require.NotContains(t, delta.Turns[0], "run")
	// Act and assert: an empty suffix preserves the latest position and state.
	empty, err := reader.SuggestionHistory(ctx, "orch-1", delta.Cursor)
	require.NoError(t, err)
	require.Empty(t, empty.Turns)
	require.Equal(t, delta.Cursor, empty.Cursor)
	require.Equal(t, delta.LatestTurnID, empty.LatestTurnID)
}

// TestMemorySourceHoldsUnsettledChildPoints checks child-only changes during open prompts and between prompts.
func TestMemorySourceHoldsUnsettledChildPoints(t *testing.T) {
	t.Parallel()
	// Arrange a delegated parent starting its first prompt before its own child settles.
	source, db := memoryFixture(t)
	memoryExec(
		t,
		db,
		`INSERT INTO orchestrators(id,initialized_at_ms,parent_session_id) VALUES ('nested-owner',1,'sf-3');
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json)
 VALUES ('sf-4','nested-owner','sf-1','worker','local','pi_rpc','owner','/other','/other','child',
 'idle',1,1,'h','1',4,170,170,'{}','{}');
 INSERT INTO session_events VALUES
 ('sf-3',1,1,'turn_accepted','{"prompt":"first parent prompt"}',170),
 ('sf-4',1,1,'turn_finished','{"outcome":"completed"}',171);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES
 ('orch-1','child-owner-b','sf-3',1),('orch-1','nested-owner','sf-4',1);
 UPDATE sessions SET status='running',last_event_seq=1 WHERE id='sf-3';`,
	)
	read := memory.ConversationRead{
		Key:         "sf-3",
		After:       memory.Watermark{},
		SettledOnly: true,
	}
	firstChild := memory.ChildPointKey{
		SessionID: "sf-4",
		Seq:       1,
	}

	// Act by requesting both the indexing and local Find views while prompt 1 is open.
	pending, err := source.ReadDelegatedConversation(t.Context(), read)
	require.NoError(t, err)
	local := read
	local.SettledOnly = false
	open, err := source.ReadDelegatedConversation(t.Context(), local)
	require.NoError(t, err)
	// Assert only the local view includes the child, and the indexing watermark stays put.
	require.Contains(t, open.Settlements, firstChild)
	require.Empty(t, pending.Events)
	require.Empty(t, pending.Points)
	require.Equal(t, read.After, pending.Watermark)

	// Act by settling prompt 1 and resuming from the held read's watermark.
	memoryExec(t, db, `INSERT INTO session_events VALUES ('sf-3',2,1,'turn_finished','{"outcome":"completed"}',172);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','child-owner-b','sf-3',2);
 UPDATE sessions SET status='idle',last_event_seq=2 WHERE id='sf-3';`)
	read.After = pending.Watermark
	settled, err := source.ReadDelegatedConversation(t.Context(), read)
	// Assert the released point belongs within the replayed prompt.
	require.NoError(t, err)
	require.Len(t, settled.Events, 2)
	require.Contains(t, settled.Settlements, firstChild)
	require.Len(t, settled.Points, 1)
	require.Greater(t, settled.Points[0].Cursor, settled.Positions[1].Cursor)
	require.Less(t, settled.Points[0].Cursor, settled.Positions[2].Cursor)

	// Act by settling a background child turn while the parent is idle.
	memoryExec(t, db, `INSERT INTO session_events VALUES ('sf-4',2,2,'turn_finished','{"outcome":"completed"}',173);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','nested-owner','sf-4',2);`)
	read.After = settled.Watermark
	idle, err := source.ReadDelegatedConversation(t.Context(), read)
	// Assert the idle settlement is available immediately, without replaying prompt 1.
	require.NoError(t, err)
	require.Empty(t, idle.Events)
	require.Contains(t, idle.Settlements, memory.ChildPointKey{
		SessionID: "sf-4",
		Seq:       2,
	})

	// Act by opening prompt 2 and settling the child again.
	memoryExec(t, db, `INSERT INTO session_events VALUES
 ('sf-3',3,2,'turn_accepted','{"prompt":"second parent prompt"}',174),
 ('sf-4',3,3,'turn_finished','{"outcome":"completed"}',175);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES
 ('orch-1','child-owner-b','sf-3',3),('orch-1','nested-owner','sf-4',3);
 UPDATE sessions SET status='running',prompt_number=2,last_event_seq=3 WHERE id='sf-3';`)
	read.After = idle.Watermark
	pending, err = source.ReadDelegatedConversation(t.Context(), read)
	// Assert the prior settled prompt does not make the new settlement eligible.
	require.NoError(t, err)
	require.Empty(t, pending.Points)
	require.Equal(t, idle.Watermark, pending.Watermark)

	// Act by settling prompt 2 through a delivered steer.
	memoryExec(t, db, `INSERT INTO session_events VALUES
 ('sf-3',4,3,'turn_steered','{"prompt":"redirected parent prompt"}',176),
 ('sf-3',5,3,'turn_finished','{"outcome":"completed"}',177);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES
 ('orch-1','child-owner-b','sf-3',4),('orch-1','child-owner-b','sf-3',5);
 UPDATE sessions SET status='idle',prompt_number=3,last_event_seq=5 WHERE id='sf-3';`)
	read.After = pending.Watermark
	steered, err := source.ReadDelegatedConversation(t.Context(), read)
	// Assert the delivered predecessor and its held settlement replay with the finished prompt.
	require.NoError(t, err)
	require.Len(t, steered.Events, 3)
	require.EqualValues(t, 2, steered.Events[0].PromptNumber)
	require.Contains(t, steered.Settlements, memory.ChildPointKey{
		SessionID: "sf-4",
		Seq:       3,
	})
}

// TestMemorySourceGroupFilter scopes eligible roots and children by project groups before memory exclusion checks.
func TestMemorySourceGroupFilter(t *testing.T) {
	t.Parallel()
	// Arrange Main project in grp_work, excluded Private project in grp_private, and an ungrouped project.
	source, db := memoryFixture(t)
	ctx := t.Context()
	mainKey := projectid.Key("/main/.git", "/main")
	privateKey := projectid.Key("", "/private")
	memoryExec(t, db, `INSERT INTO project_groups(id,name,created_at_ms,updated_at_ms)
 VALUES('grp_work','Work',1,1),('grp_private','Private',1,1);
 INSERT INTO project_group_memberships(project_key,group_id,created_at_ms)
 VALUES('`+mainKey+`','grp_work',1),('`+privateKey+`','grp_private',1);
 INSERT INTO orchestrators(id,token_hash,initialized_at_ms,cwd,physical_cwd,git_common_dir)
 VALUES('ungrp-chat','tok-u',300,'/ungrp','/ungrp','');
 INSERT INTO managed_chats(orchestrator_id,configuration,title) VALUES('ungrp-chat','Review','Ungrouped chat');`)

	// Act by resolving conversations for grp_work only (excluding grp_private and ungrouped).
	workEligible, err := source.ResolveEligibleConversations(ctx, memory.HistoryFilter{
		IncludeWatermarks: false,
		Scope:             policy.ScopeAll,
		RootID:            "",
		ProjectKey:        "",
		GroupFilter: projectgroup.Filter{
			GroupIDs:         []string{"grp_work"},
			IncludeUngrouped: false,
		},
		ConversationKey:  mo.None[string](),
		IncludeArchived:  false,
		IncludeDelegated: true,
	})
	// Assert only Main project's root and children are eligible and out-of-scope Private exclusion is not reported.
	require.NoError(t, err)
	require.False(t, workEligible.ExcludedProjectsOmitted)
	require.Contains(t, workEligible.Roots, "orch-1")
	require.NotContains(t, workEligible.Roots, "ungrp-chat")
	require.Len(t, workEligible.Conversations, 4)

	// Act by resolving conversations for grp_private (which is memory-excluded).
	privateEligible, err := source.ResolveEligibleConversations(ctx, memory.HistoryFilter{
		IncludeWatermarks: false,
		Scope:             policy.ScopeAll,
		RootID:            "",
		ProjectKey:        "",
		GroupFilter: projectgroup.Filter{
			GroupIDs:         []string{"grp_private"},
			IncludeUngrouped: false,
		},
		ConversationKey:  mo.None[string](),
		IncludeArchived:  true,
		IncludeDelegated: true,
	})
	// Assert in-scope excluded project sets ExcludedProjectsOmitted without leaking conversations.
	require.NoError(t, err)
	require.True(t, privateEligible.ExcludedProjectsOmitted)
	require.Empty(t, privateEligible.Conversations)

	// Act by resolving Ungrouped conversations.
	ungrpEligible, err := source.ResolveEligibleConversations(ctx, memory.HistoryFilter{
		IncludeWatermarks: false,
		Scope:             policy.ScopeAll,
		RootID:            "",
		ProjectKey:        "",
		GroupFilter: projectgroup.Filter{
			GroupIDs:         nil,
			IncludeUngrouped: true,
		},
		ConversationKey:  mo.None[string](),
		IncludeArchived:  true,
		IncludeDelegated: true,
	})
	// Assert only the ungrouped chat is returned.
	require.NoError(t, err)
	require.False(t, ungrpEligible.ExcludedProjectsOmitted)
	require.Contains(t, ungrpEligible.Roots, "ungrp-chat")
	require.Len(t, ungrpEligible.Conversations, 1)
}

// memoryExec commits fixture changes so subsequent reads must observe a new durable snapshot.
func memoryExec(t *testing.T, db *sqlite.Service, statement string) {
	t.Helper()
	ctx := t.Context()
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, statement)
		return err
	}))
}
