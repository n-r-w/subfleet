//go:build integration

package memory_test

import (
	"context"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/repository/memorydb"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

// literalService binds the real source to an optional derived index without background catch-up.
func literalService(t *testing.T, source memory.HistorySource, store memory.IndexStore) *memory.Service {
	t.Helper()
	svc := memory.New(store, source, nil, nil, nil, literalConfig())
	t.Cleanup(func() { require.NoError(t, svc.Close(context.WithoutCancel(t.Context()))) })
	return svc
}

// TestExactCorpusParity compares full replay and indexed retrieval across categories and scopes.
func TestExactCorpusParity(t *testing.T) {
	t.Parallel()
	// Arrange thousands of small blocks, tied timestamps, a second root and more prefix hits than one page.
	source, db := memoryHistory(t)
	ctx := t.Context()
	appendNestedMemoryHistory(
		t,
		db,
		`INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) VALUES ('orch-2',1,'/memory');
 INSERT INTO managed_chats(orchestrator_id,configuration,title) VALUES ('orch-2','role','Other');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-2','{}',1,1,'idle');
 INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES ('orch-2',1,'acknowledged','completed');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES (4,'orch-2',1,'text','other','other beacon'),
 (2021,'orch-2',1,'text','tie','tie beacon');
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms) VALUES ('orch-2','orch-2',4,501),
 ('orch-2','orch-2',2021,500);
 WITH RECURSIVE n(i) AS (VALUES(5) UNION ALL SELECT i+1 FROM n WHERE i<2020)
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body)
 SELECT i,'orch-1',1,CASE WHEN i%2=0 THEN 'thinking' ELSE 'text' END,'row'||i,
 CASE WHEN i=5 THEN printf('%01030d',1)||'`+strings.Repeat("界", 170)+`finish'||printf('%0600d',1)
 WHEN i=7 THEN printf('%01040d',1)||'edgecase'||printf('%0800d',1)
 WHEN i<80 THEN '`+strings.Repeat("界", 160)+`false' ELSE 'beacon '||i END FROM n;
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms)
 SELECT 'orch-1','orch-1',id,CASE WHEN id=5 THEN 100 ELSE 500 END FROM managed_events
 WHERE id BETWEEN 5 AND 2020 ORDER BY id;`,
	)
	store := memorydb.New(ctx, t.TempDir())
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	indexed := literalService(t, source, store)
	fallback := literalService(t, source, nil)
	roots, err := source.ListDirtyCandidates(ctx, nil, true)
	require.NoError(t, err)
	require.Len(t, roots, 2)
	for pass := range 2 {
		if pass == 1 {
			require.NoError(t, store.Recreate(ctx))
			roots[0], roots[1] = roots[1], roots[0]
		}
		for _, c := range roots {
			_, err = memory.IndexConversationForTest(ctx, indexed, c, memory.Watermark{})
			require.NoError(t, err)
		}
		for _, query := range []string{"beacon", "edgecase", strings.Repeat("界", 170) + "finish", "beacon 201"} {
			req := globalSearch(query, true)
			req.Limit = 2
			switch query {
			case "edgecase":
				req.Scope = policy.ScopeCurrent
				req.TaskID = mo.Some("orch-1")
			case "beacon 201":
				req.Scope = policy.ScopeWorkspace
				req.ProjectKey = mo.Some(roots[0].ProjectKey)
				req.BlockKinds = []policy.BlockFilter{policy.BlockFilterThinking}
			}
			// Act with the same request against both stores.
			want, err := fallback.SearchHistory(ctx, req)
			require.NoError(t, err)
			got, err := indexed.SearchHistory(ctx, req)
			// Assert complete snippets, anchors and stable tie ordering independent of row IDs.
			require.NoError(t, err)
			require.NotEmpty(t, want.Hits)
			require.Equal(t, want, got)
			if query == "beacon" {
				require.Len(t, got.Hits, 2)
				require.Equal(t, "orch-2", got.Hits[0].TaskID)
				require.Equal(t, "beacon 2019", got.Hits[1].Snippet)
			}
		}
	}
}

// TestExactLateCall preserves later settled attempts when an earlier invocation completes.
func TestExactLateCall(t *testing.T) {
	t.Parallel()
	// Arrange two indexed attempts with a verified call in the first.
	source, db := memoryHistory(t)
	ctx := t.Context()
	appendNestedMemoryHistory(
		t,
		db,
		`INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool) VALUES ('wait','orch-1',0,1,'subagent_wait');
 INSERT INTO session_activity(task_id,caller_id,call_id,phase,created_at_ms)
 VALUES ('orch-1','orch-1','wait','tool_call',93);
 INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES ('orch-1',2,'acknowledged','completed');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body,outcome) VALUES
 (4,'orch-1',2,'text','second','later answer',NULL),(5,'orch-1',2,'turn_finished','end',NULL,'completed');
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms)
 VALUES ('orch-1','orch-1',4,95),('orch-1','orch-1',5,96);`,
	)
	store := memorydb.New(ctx, t.TempDir())
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	svc := literalService(t, source, store)
	identity, err := source.ResolveConversationIdentity(ctx, "orch-1")
	require.NoError(t, err)
	c := identity.MustGet()
	after, err := memory.IndexConversationForTest(ctx, svc, c, memory.Watermark{})
	require.NoError(t, err)
	appendNestedMemoryHistory(
		t,
		db,
		`INSERT INTO session_activity(task_id,caller_id,call_id,phase,created_at_ms)
 VALUES ('orch-1','orch-1','wait','tool_result',101);`,
	)
	for pass := range 2 {
		// Act both during lag and after the late result has been indexed.
		if pass == 1 {
			next, indexErr := memory.IndexConversationForTest(ctx, svc, c, after)
			require.NoError(t, indexErr)
			require.Greater(t, next.SourceCursor, after.SourceCursor)
		}
		out, searchErr := svc.SearchHistory(ctx, globalSearch("answer", true))
		// Assert the later turn survives replacement without duplicating either answer.
		require.NoError(t, searchErr)
		require.Len(t, out.Hits, 2)
		require.EqualValues(t, 2, out.Hits[0].TurnOrdinal)
		require.EqualValues(t, 1, out.Hits[1].TurnOrdinal)
	}
}
