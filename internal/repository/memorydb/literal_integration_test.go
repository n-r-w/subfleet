//go:build integration

package memorydb

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	domain "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

func literalFilter(probe string, conversations ...memory.Conversation) memory.LiteralQuery {
	return memory.LiteralQuery{
		Conversations: conversations,
		Blocks:        mustBlockSet(nil),
		Probe:         probe,
		Since:         mo.None[time.Time](),
		Until:         mo.None[time.Time](),
		Before:        mo.None[memory.ChunkCursor](),
	}
}

func candidates(t *testing.T, s *Service, q memory.LiteralQuery) []memory.Chunk {
	t.Helper()
	var chunks []memory.Chunk
	err := s.ScanLiteralCandidates(
		t.Context(),
		q,
		func(c memory.Chunk) bool { chunks = append(chunks, c); return true },
	)
	require.NoError(t, err)
	return chunks
}

// TestLiteralPlans checks ordered index streams and bounded posting lookups.
func TestLiteralPlans(t *testing.T) {
	t.Parallel()
	// Arrange weak LIKE selectivity with all seek bounds enabled.
	s := openTestStore(t, t.TempDir())
	q := literalFilter("/sss", indexed("a", "a", "p").Conversation)
	q.Since = mo.Some(time.UnixMilli(1))
	q.Until = mo.Some(time.UnixMilli(4))
	q.Before = mo.Some(memory.ChunkCursor{
		CreatedAt: time.UnixMilli(3),
		ID:        10,
	})
	plan := func(root, project, ids string) string {
		stmt, args := literalSQL(q, root, project, ids)
		return strings.Join(explainPlan(t, s.reader, stmt, args...), "\n")
	}
	// Act and assert the limited posting probe streams from FTS without materialization.
	postings := strings.Join(explainPlan(t, s.reader, literalPostingSQL,
		sql.Named("expr", literalFTSExpression(q.Probe)), sql.Named("cap", literalPostingCap+1)), "\n")
	require.Contains(t, postings, "CO-ROUTINE")
	require.Contains(t, postings, "memory_chunks_fts VIRTUAL TABLE INDEX")
	require.NotContains(t, postings, "TEMP B-TREE")

	// Act and assert primary-key probes even for a single category.
	for _, blocks := range []domain.BlockSet{
		mustBlockSet(nil),
		mustBlockSet([]domain.BlockFilter{domain.BlockFilterToolOutput}),
	} {
		q.Blocks = blocks
		details := plan("", "", "[1,2]")
		require.Contains(t, details, "SCAN j")
		require.Contains(t, details, "SEARCH c USING INTEGER PRIMARY KEY")
	}
	// Act and assert one streaming plan per width, from one to six kinds.
	for _, blocks := range []domain.BlockSet{
		mustBlockSet([]domain.BlockFilter{domain.BlockFilterThinking}),
		mustBlockSet([]domain.BlockFilter{domain.BlockFilterThinking, domain.BlockFilterToolCall}),
		mustBlockSet(nil),
		mustBlockSet([]domain.BlockFilter{domain.BlockFilterConversation, domain.BlockFilterThinking}),
		mustBlockSet([]domain.BlockFilter{
			domain.BlockFilterConversation, domain.BlockFilterThinking, domain.BlockFilterToolCall,
		}),
		filterFor().Blocks,
	} {
		q.Blocks = blocks
		for _, scope := range []struct{ root, project, index string }{
			{"a", "p", "memory_chunks_root_time"},
			{"", "p", "memory_chunks_project_kind_recency"},
			{"", "", "memory_chunks_kind_recency"},
		} {
			details := plan(scope.root, scope.project, "")
			require.NotContains(t, details, "TEMP B-TREE")
			require.Contains(t, details, scope.index)
			if scope.root == "" && len(selectedKinds(blocks)) > 1 {
				require.Contains(t, details, "MERGE (UNION ALL)")
			}
		}
	}
}

// TestLiteralCandidates retains folded substrings across selective and streaming paths.
func TestLiteralCandidates(t *testing.T) {
	t.Parallel()
	// Arrange real FTS postings for each probe, including longer words at either edge.
	s := openTestStore(t, t.TempDir())
	a, b := indexed("a", "a", "p"), indexed("b", "b", "q")
	for i, tc := range []struct{ text, probe string }{
		{"xxFIRST/Prefix", "first/pre"},
		{"/Key ſample", "/key sam"},
		{"/CAFÉ!", "/café!"},
		{"Мой ПРИВЕТ МИРУ", "мой привет мир"},
		{`a%_\🙂`, `%_\🙂`},
		{"a\x00b", "a\x00b"},
	} {
		n := int64(i + 1)
		upsert(t, s, a, n, passage(a, n, n, domain.BlockUser, tc.text))
		// Act and assert the matching chunk reaches exact verification.
		got := candidates(t, s, literalFilter(tc.probe, a.Conversation, b.Conversation))
		require.NotEmpty(t, got, tc.probe)
		require.Equal(t, tc.text, got[0].Text)
	}
	// Act and assert a missing posting eliminates even weak LIKE matches.
	require.Empty(t, candidates(t, s, literalFilter("мой ответ", a.Conversation, b.Conversation)))

	// Arrange an unavailable posting table to distinguish scans that must bypass it.
	_, err := s.writer.ExecContext(t.Context(), "DROP TABLE memory_chunks_fts")
	require.NoError(t, err)
	// Act and assert narrow scopes and short lone prefixes still work.
	require.Len(t, candidates(t, s, literalFilter("/prefix", a.Conversation)), 1)
	require.Len(t, candidates(t, s, literalFilter("/pr", a.Conversation, b.Conversation)), 1)
}

// TestLiteralContinuation combines eligibility, category, time and strict keyset bounds.
func TestLiteralContinuation(t *testing.T) {
	t.Parallel()
	// Arrange tied timestamps plus excluded neighbors.
	s := openTestStore(t, t.TempDir())
	a, b, c := indexed("a", "a", "p"), indexed("b", "b", "p"), indexed("c", "c", "p")
	upsert(
		t,
		s,
		a,
		1,
		passage(a, 1, 1, domain.BlockUser, "hit old"),
		passage(a, 1, 2, domain.BlockAssistant, "hit first"),
		passage(a, 1, 3, domain.BlockUser, "hit new"),
		passage(a, 1, 4, domain.BlockUser, "hit future"),
		passage(a, 1, 3, domain.BlockToolOutput, "hit tool"),
	)
	upsert(t, s, b, 1, passage(b, 1, 2, domain.BlockUser, "hit second"))
	upsert(t, s, c, 1, passage(c, 1, 2, domain.BlockUser, "hit excluded"))
	q := literalFilter("hit", a.Conversation, b.Conversation)
	q.Since = mo.Some(time.UnixMilli(1000).Add(time.Nanosecond))
	q.Until = mo.Some(time.UnixMilli(3000))
	// Act and assert newest first with descending row IDs at ties.
	got := candidates(t, s, q)
	require.Len(t, got, 3)
	require.Equal(t, "hit new", got[0].Text)
	require.Greater(t, got[1].ID, got[2].ID)
	require.ElementsMatch(t, []string{"hit first", "hit second"}, []string{got[1].Text, got[2].Text})
	// Act and assert continuation within the tie.
	q.Before = mo.Some(memory.ChunkCursor{
		CreatedAt: got[1].CreatedAt,
		ID:        got[1].ID,
	})
	require.Equal(t, got[2:], candidates(t, s, q))
}

// TestLiteralCommonTerm verifies fallback beyond the bounded posting list.
func TestLiteralCommonTerm(t *testing.T) {
	t.Parallel()
	// Arrange more matching rows than the probe can return.
	s := openTestStore(t, t.TempDir())
	a := indexed("a", "a", "p")
	upsert(t, s, a, 1, passage(a, 1, 1, domain.BlockUser, "/common"))
	_, err := s.writer.ExecContext(
		t.Context(),
		`WITH RECURSIVE n(i) AS (VALUES(2) UNION ALL SELECT i+1 FROM n WHERE i<:total)
 INSERT INTO memory_chunks SELECT NULL,'a','a','p',1,0,i,0,'user',i,'/common','h' FROM n`,
		sql.Named("total", literalPostingCap+2),
	)
	require.NoError(t, err)
	// Act and assert no posting cap leaks into the stream.
	require.Len(
		t,
		candidates(t, s, literalFilter("/common", a.Conversation, indexed("b", "b", "q").Conversation)),
		literalPostingCap+2,
	)
}

// TestLiteralStop checks visitor control, cancellation and unavailable pools.
func TestLiteralStop(t *testing.T) {
	t.Parallel()
	// Arrange two candidates so an unwanted second visit is visible.
	s := openTestStore(t, t.TempDir())
	a := indexed("a", "a", "p")
	upsert(t, s, a, 1, passage(a, 1, 1, domain.BlockUser, "one"), passage(a, 1, 2, domain.BlockUser, "two"))
	q := literalFilter("o", a.Conversation)
	calls := 0
	stop := func(memory.Chunk) bool { calls++; return false }
	// Act and assert stopping releases the reader, including on errors.
	require.NoError(t, s.ScanLiteralCandidates(t.Context(), q, stop))
	require.Equal(t, 1, calls)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	require.ErrorIs(
		t,
		s.ScanLiteralCandidates(ctx, q, func(memory.Chunk) bool { cancel(); return true }),
		context.Canceled,
	)
	require.Zero(t, s.reader.Stats().InUse)
	// Act and assert closed and degraded stores expose the original cause.
	require.NoError(t, s.Close())
	require.ErrorIs(t, s.ScanLiteralCandidates(t.Context(), q, stop), sql.ErrConnDone)
	degraded := openTestStore(t, t.TempDir()+"/\x00")
	require.Error(t, degraded.StorageError())
	require.ErrorIs(t, degraded.ScanLiteralCandidates(t.Context(), q, stop), degraded.StorageError())
}
