//go:build integration

package memorydb

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	domain "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
)

const testFingerprint = "model-a"

func openTestStore(t *testing.T, dir string) *Service {
	t.Helper()
	s := New(t.Context(), dir)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	return s
}

func indexed(key, root, project string) memory.IndexedConversation {
	c := memory.Conversation{
		Key:            key,
		RootID:         root,
		ParentID:       mo.None[string](),
		LocalSessionID: mo.None[string](),
		Role:           mo.None[string](),
		ProjectKey:     project,
	}
	if key != root {
		c.ParentID, c.LocalSessionID, c.Role = mo.Some(root), mo.Some("sf-1"), mo.Some("coder")
	}
	return memory.IndexedConversation{
		Conversation: c,
		Watermark: memory.Watermark{
			SourceCursor: 42,
			EventSeq:     7,
		},
		UpdatedAt: time.UnixMilli(4000).UTC(),
	}
}

func passage(c memory.IndexedConversation, turn, cursor int64, kind domain.BlockKind, text string) memory.Chunk {
	return memory.Chunk{
		ID:              0,
		ConversationKey: c.Conversation.Key,
		RootID:          c.Conversation.RootID,
		ProjectKey:      c.Conversation.ProjectKey,
		Turn:            turn,
		Index:           0,
		AnchorCursor:    cursor,
		AnchorSlot:      0,
		Kind:            kind,
		CreatedAt:       time.UnixMilli(cursor * 1000).UTC(),
		Text:            text,
		ContentHash:     "hash:" + text,
	}
}

// mustBlockSet parses a test block filter slice through the production parser.
func mustBlockSet(filters []domain.BlockFilter) domain.BlockSet {
	set, err := domain.ParseSearchBlockSet(filters)
	if err != nil {
		panic(err)
	}
	return set
}

func filterFor(keys ...string) memory.ChunkFilter {
	return memory.ChunkFilter{
		ConversationKeys: keys,
		Blocks: mustBlockSet([]domain.BlockFilter{
			domain.BlockFilterConversation,
			domain.BlockFilterThinking,
			domain.BlockFilterToolCall,
			domain.BlockFilterToolOutput,
		}),
		Since: mo.None[time.Time](),
		Until: mo.None[time.Time](),
	}
}

func search(
	t *testing.T,
	s *Service,
	filter memory.ChunkFilter,
	prose, tool int,
	terms ...string,
) []memory.LexicalMatch {
	t.Helper()
	hits, err := s.SearchFTS(t.Context(), memory.FTSQuery{
		Filter:     filter,
		Terms:      terms,
		ProseLimit: prose,
		ToolLimit:  tool,
	})
	require.NoError(t, err)
	return hits
}

func upsert(t *testing.T, s *Service, c memory.IndexedConversation, first int64, chunks ...memory.Chunk) {
	t.Helper()
	require.NoError(t, s.UpsertConversationChunks(t.Context(), memory.ConversationChunks{
		Conversation: c,
		FirstTurn:    first,
		Chunks:       chunks,
	}))
}

func embedding(c memory.Chunk) memory.ChunkEmbedding {
	return memory.ChunkEmbedding{
		ChunkID:     c.ID,
		ContentHash: c.ContentHash,
		Vector:      []float32{0.6, 0.8},
	}
}

// TestFTS checks bilingual, diacritic-insensitive matching and quotas before truncation.
func TestFTS(t *testing.T) {
	t.Parallel()
	// Arrange one prose passage and several tool rows with stronger lexical matches.
	s := openTestStore(t, t.TempDir())
	require.NoError(t, s.StorageError())
	c := indexed("orch-1", "orch-1", "p")
	chunks := []memory.Chunk{passage(c, 1, 1, domain.BlockAssistant, "Café, привет миру with unrelated prose")}
	for i := int64(2); i < 8; i++ {
		chunks = append(chunks, passage(c, 1, i, domain.BlockToolOutput, "cafe привет"))
	}
	upsert(t, s, c, 1, chunks...)
	f := filterFor(c.Conversation.Key)
	// Act with mixed case, duplicate terms, accents and FTS-looking punctuation.
	got := search(t, s, f, 1, 1, "cafe", "ПРИВЕТ", "привет", `we"ird`, "NEAR", "*")
	// Assert the prose quota preserved the weaker prose candidate and both real terms matched.
	require.Len(t, got, 2)
	require.Equal(t, domain.BlockAssistant, got[1].Chunk.Kind)
	require.Equal(t, 2, got[1].MatchedTerms)
	require.Equal(t, 2, got[0].MatchedTerms)
	// Act with an explicit category and an inclusive timestamp window.
	toolOnly, err := domain.ParseSearchBlockSet([]domain.BlockFilter{domain.BlockFilterToolOutput})
	require.NoError(t, err)
	f.Blocks = toolOnly
	f.Since, f.Until = mo.Some(chunks[3].CreatedAt), mo.Some(chunks[4].CreatedAt)
	got = search(t, s, f, 6, 0, "cafe")
	// Assert the explicit category uses the full prose quota, stays in the window, and reports one matched term.
	require.Len(t, got, 2)
	require.Equal(t, 1, got[0].MatchedTerms)
	require.Equal(t, chunks[3].AnchorCursor, got[0].Chunk.AnchorCursor)
	require.Equal(t, chunks[4].AnchorCursor, got[1].Chunk.AnchorCursor)
	// Act with no terms, no tokens, or no eligible conversations.
	noTerms := search(t, s, f, 1, 1)
	noTokens := search(t, s, f, 1, 1, "()", `"`, "*")
	noScope := search(t, s, filterFor(), 1, 1, "cafe")
	// Assert none can produce a candidate.
	require.Empty(t, noTerms)
	require.Empty(t, noTokens)
	require.Empty(t, noScope)

	// Arrange chunks containing only component words and chunks containing exact compound identifiers.
	compound := indexed("orch-compound", "orch-compound", "p")
	upsert(
		t,
		s,
		compound,
		1,
		passage(compound, 1, 1, domain.BlockAssistant, "there is no such marker here, only AC and 3 and 7 separately"),
		passage(compound, 1, 2, domain.BlockAssistant, "verified requirement AC-3.7 in subagent_start"),
	)
	cf := filterFor(compound.Conversation.Key)
	// Act by querying compound identifier tokens as exact quoted FTS5 phrases.
	missing := search(t, s, cf, 10, 0, "zqxw987654_no_such_marker")
	matched := search(t, s, cf, 10, 0, "ac-3.7")
	// Assert absent compound identifier returns no false component hits and exact phrase hits only the matching chunk.
	require.Empty(t, missing)
	require.Len(t, matched, 1)
	require.Equal(t, int64(2), matched[0].Chunk.AnchorCursor)
}

// TestFTSRespectsSubMillisecondSince checks that indexed lower bounds round up past sub-millisecond instants.
func TestFTSRespectsSubMillisecondSince(t *testing.T) {
	t.Parallel()
	// Arrange one indexed passage timestamped at an exact millisecond instant.
	s := openTestStore(t, t.TempDir())
	c := indexed("orch-1", "orch-1", "p")
	stamp := time.Date(2026, 12, 27, 13, 41, 4, 590_000_000, time.UTC)
	chunk := passage(c, 1, 1, domain.BlockUser, "scopebeacon")
	chunk.CreatedAt = stamp
	upsert(t, s, c, 1, chunk)
	f := filterFor(c.Conversation.Key)

	// Act by querying the exact instant and one nanosecond later.
	f.Since, f.Until = mo.Some(stamp), mo.Some(stamp)
	exact := search(t, s, f, 5, 0, "scopebeacon")
	after := stamp.Add(time.Nanosecond)
	f.Since, f.Until = mo.Some(after), mo.Some(after)
	excluded := search(t, s, f, 5, 0, "scopebeacon")

	// Assert the exact millisecond matches and the sub-millisecond lower bound excludes it.
	require.Len(t, exact, 1)
	require.Empty(t, excluded)
}

// TestReconciliation checks rollback, stable chunk identity and stale embedding prevention.
func TestReconciliation(t *testing.T) {
	t.Parallel()
	// Arrange older, unchanged, replaced, obsolete prose passages plus non-embedded thinking and tool outputs.
	s := openTestStore(t, t.TempDir())
	c := indexed("sf-8", "orch-1", "p")
	older := passage(c, 1, 1, domain.BlockUser, "older")
	stable := passage(c, 2, 2, domain.BlockAssistant, "stable")
	changed := passage(c, 2, 3, domain.BlockOutcome, "previous")
	obsolete := passage(c, 3, 4, domain.BlockAssistant, "obsolete")
	thinkingOnly := passage(c, 2, 5, domain.BlockThinking, "thinkingonly")
	toolOnly := passage(c, 2, 6, domain.BlockToolOutput, "toolonly")
	upsert(t, s, c, 1, older, stable, changed, obsolete, thinkingOnly, toolOnly)
	f := filterFor(c.Conversation.Key)
	old := search(t, s, f, 4, 4, "previous")
	require.Len(t, old, 1)
	require.Len(t, search(t, s, f, 4, 4, "thinkingonly"), 1)
	require.Len(t, search(t, s, f, 4, 4, "toolonly"), 1)
	pending, err := s.NextUnembeddedBatch(t.Context(), testFingerprint, nil, 10)
	require.NoError(t, err)
	require.Len(t, pending, 4)
	for _, chunk := range pending {
		require.True(t, chunk.Kind.IsProse())
		require.NotEqual(t, domain.BlockThinking, chunk.Kind)
		require.NoError(t, s.SaveEmbeddings(t.Context(), testFingerprint, []memory.ChunkEmbedding{embedding(chunk)}))
	}
	// Act with a valid change followed by a row violating the schema.
	next := c
	next.Watermark.SourceCursor++
	changed.Text, changed.ContentHash = "replacement", "new-hash"
	invalid := passage(c, 2, 5, "invalid", "bad")
	err = s.UpsertConversationChunks(t.Context(), memory.ConversationChunks{
		Conversation: next,
		FirstTurn:    2,
		Chunks:       []memory.Chunk{changed, invalid},
	})
	// Assert all previous state survived the rollback.
	require.Error(t, err)
	listed, err := s.ListIndexedConversations(t.Context())
	require.NoError(t, err)
	require.Equal(t, []memory.IndexedConversation{c}, listed)
	require.Len(t, search(t, s, f, 4, 4, "previous", "obsolete"), 2)
	vectors, err := s.LoadConversationVectors(t.Context(), c.Conversation.Key, testFingerprint)
	require.NoError(t, err)
	require.Len(t, vectors, 4)
	// Act with the valid replacement only, then try saving a vector computed from the old text.
	upsert(t, s, next, 2, stable, changed)
	require.NoError(
		t,
		s.SaveEmbeddings(
			t.Context(),
			testFingerprint,
			[]memory.ChunkEmbedding{embedding(old[0].Chunk), embedding(pending[3])},
		),
	)
	// Assert the indexes changed atomically; the stable embeddings remained and the obsolete ones did not.
	require.Empty(t, search(t, s, f, 4, 4, "previous", "obsolete"))
	hits := search(t, s, f, 4, 4, "replacement")
	require.Len(t, hits, 1)
	require.Equal(t, old[0].Chunk.ID, hits[0].Chunk.ID)
	vectors, err = s.LoadConversationVectors(t.Context(), c.Conversation.Key, testFingerprint)
	require.NoError(t, err)
	require.Len(t, vectors, 2)
	require.Equal(t, older.Text, vectors[0].Chunk.Text)
	require.Equal(t, stable.Text, vectors[1].Chunk.Text)
	listed, err = s.ListIndexedConversations(t.Context())
	require.NoError(t, err)
	require.Equal(t, []memory.IndexedConversation{next}, listed)
}

// TestReconciliationMovesEarlierChunks checks that a turn shift keeps row IDs and removes only stale vectors.
func TestReconciliationMovesEarlierChunks(t *testing.T) {
	t.Parallel()
	// Arrange three passages from a previous turn, each with a stored vector.
	s := openTestStore(t, t.TempDir())
	c := indexed("sf-8", "orch-1", "p")
	untouched := passage(c, 0, 1, domain.BlockOutcome, "untouched")
	stable := passage(c, 0, 2, domain.BlockOutcome, "stable")
	changed := passage(c, 0, 3, domain.BlockOutcome, "previous")
	upsert(t, s, c, 0, untouched, stable, changed)
	pending, err := s.NextUnembeddedBatch(t.Context(), testFingerprint, nil, 10)
	require.NoError(t, err)
	require.Len(t, pending, 3)
	for _, chunk := range pending {
		require.NoError(t, s.SaveEmbeddings(t.Context(), testFingerprint, []memory.ChunkEmbedding{embedding(chunk)}))
	}
	before, err := s.LoadConversationVectors(t.Context(), c.Conversation.Key, testFingerprint)
	require.NoError(t, err)
	require.Len(t, before, 3)

	// Act by replaying the settled turn, reassigning two previously indexed passages.
	stable.Turn, changed.Turn = 1, 1
	stable.CreatedAt = stable.CreatedAt.Add(time.Second)
	changed.Text, changed.ContentHash = "replacement", "new-hash"
	added := passage(c, 1, 4, domain.BlockUser, "additional")
	upsert(t, s, c, 1, stable, changed, added)

	// Assert the unchanged vector survives with its row ID, new turn, and new timestamp.
	after, err := s.LoadConversationVectors(t.Context(), c.Conversation.Key, testFingerprint)
	require.NoError(t, err)
	require.Len(t, after, 2)
	require.Equal(t, before[0], after[0])
	require.Equal(t, before[1].Chunk.ID, after[1].Chunk.ID)
	require.Equal(t, before[1].Vector, after[1].Vector)
	require.EqualValues(t, 1, after[1].Chunk.Turn)
	require.Equal(t, stable.CreatedAt, after[1].Chunk.CreatedAt)
	// Assert changed text is searchable at the new turn with the original ID, as is the new passage.
	f := filterFor(c.Conversation.Key)
	require.Empty(t, search(t, s, f, 4, 0, "previous"))
	replacement := search(t, s, f, 4, 0, "replacement")
	require.Len(t, replacement, 1)
	require.Equal(t, before[2].Chunk.ID, replacement[0].Chunk.ID)
	require.EqualValues(t, 1, replacement[0].Chunk.Turn)
	extra := search(t, s, f, 4, 0, "additional")
	require.Len(t, extra, 1)
	require.EqualValues(t, 1, extra[0].Chunk.Turn)
}

// TestEmbeddingBacklog checks newest-first prose batches, hash reuse, fingerprints, and cascading purges.
func TestEmbeddingBacklog(t *testing.T) {
	t.Parallel()
	// Arrange a migrated store and inspect both phases of pending retrieval.
	s := openTestStore(t, t.TempDir())
	// Act and assert neither phase sorts pending rows.
	plan := strings.Join(
		explainPlan(
			t,
			s.reader,
			pendingQuery,
			sql.Named("fp", testFingerprint),
			sql.Named("skip", "[]"),
			sql.Named("limit", 10),
		),
		"\n",
	)
	require.Contains(t, plan, "memory_chunks_embed_order")
	require.Contains(t, plan, "memory_chunks_root_time (root_task_id=?)")
	require.NotContains(t, plan, "TEMP B-TREE")

	// Arrange an older root (with child + tool chunks) and a newer independent root.
	a, b, child := indexed(
		"orch-1",
		"orch-1",
		"alpha",
	), indexed(
		"orch-2",
		"orch-2",
		"beta",
	), indexed(
		"sf-1",
		"orch-1",
		"alpha",
	)
	upsert(
		t,
		s,
		a,
		1,
		passage(a, 1, 1, domain.BlockUser, "alpha"),
		passage(a, 1, 2, domain.BlockToolCall, "call alpha"),
		passage(a, 1, 3, domain.BlockToolOutput, "output alpha"),
	)
	upsert(t, s, b, 1, passage(b, 1, 10, domain.BlockUser, "beta"))
	upsert(t, s, child, 1, passage(child, 1, 4, domain.BlockUser, "gamma"))
	// Act by selecting the backlog and then skipping the newest root.
	first, err := s.NextUnembeddedBatch(t.Context(), testFingerprint, nil, 10)
	require.NoError(t, err)
	require.Len(t, first, 1)
	second, err := s.NextUnembeddedBatch(t.Context(), testFingerprint, []int64{first[0].ID}, 10)
	// Assert newest root comes first, older root returns its newest prose first, and tool chunks stay excluded.
	require.NoError(t, err)
	require.Equal(t, b.Conversation.RootID, first[0].RootID)
	require.Len(t, second, 2)
	require.Equal(t, a.Conversation.RootID, second[0].RootID)
	require.Equal(t, a.Conversation.RootID, second[1].RootID)
	require.Equal(t, "gamma", second[0].Text)
	require.Equal(t, "alpha", second[1].Text)
	for _, chunk := range second {
		require.True(t, chunk.Kind.IsProse())
	}
	// Act with limit=1 on the multi-passage root to confirm the newest passage wins over older turns.
	newestOnly, err := s.NextUnembeddedBatch(t.Context(), testFingerprint, []int64{first[0].ID}, 1)
	require.NoError(t, err)
	require.Len(t, newestOnly, 1)
	require.Equal(t, "gamma", newestOnly[0].Text)
	// Act by asking for no work, and by skipping every queued prose passage.
	zero, err := s.NextUnembeddedBatch(t.Context(), testFingerprint, nil, 0)
	require.NoError(t, err)
	skipped, err := s.NextUnembeddedBatch(
		t.Context(),
		testFingerprint,
		[]int64{first[0].ID, second[0].ID, second[1].ID},
		10,
	)
	// Assert neither request schedules work.
	require.NoError(t, err)
	require.Empty(t, zero)
	require.Empty(t, skipped)
	// Act by setting the active fingerprint, saving vectors, and looking up reusable vectors by hash.
	fp, err := s.ActiveEmbeddingFingerprint(t.Context())
	require.NoError(t, err)
	require.Empty(t, fp)
	require.NoError(t, s.SetActiveEmbeddingFingerprint(t.Context(), testFingerprint))
	require.NoError(t, s.SaveEmbeddings(t.Context(), testFingerprint, []memory.ChunkEmbedding{embedding(first[0])}))
	require.NoError(t, s.SaveEmbeddings(t.Context(), "old", []memory.ChunkEmbedding{embedding(second[0])}))
	cached, err := s.LookupEmbeddingsByHash(
		t.Context(),
		testFingerprint,
		[]string{first[0].ContentHash, second[0].ContentHash, "hash:missing"},
	)
	require.NoError(t, err)
	require.Len(t, cached, 1)
	require.Equal(t, embedding(first[0]).Vector, cached[first[0].ContentHash])
	require.NoError(t, s.ClearMismatchedEmbeddings(t.Context(), testFingerprint))
	// Assert fingerprint persistence, removal of incompatible vectors, and prose-only pending counts.
	fp, err = s.ActiveEmbeddingFingerprint(t.Context())
	require.NoError(t, err)
	require.Equal(t, testFingerprint, fp)
	alphaVecs, err := s.LoadConversationVectors(t.Context(), a.Conversation.Key, "old")
	require.NoError(t, err)
	require.Empty(t, alphaVecs)
	counts, err := s.StatusCounts(t.Context(), mo.Some("alpha"), testFingerprint)
	require.NoError(t, err)
	require.Equal(t, memory.IndexCounts{
		Chunks:            4,
		EmbeddingsPending: 2,
	}, counts)
	counts, err = s.StatusCounts(t.Context(), mo.None[string](), testFingerprint)
	require.NoError(t, err)
	require.Equal(t, memory.IndexCounts{
		Chunks:            5,
		EmbeddingsPending: 2,
	}, counts)
	counts, err = s.StatusCounts(t.Context(), mo.None[string](), "")
	require.NoError(t, err)
	require.Equal(t, memory.IndexCounts{
		Chunks:            5,
		EmbeddingsPending: 0,
	}, counts)
	// Act with root and project purges.
	require.NoError(t, s.DeleteByRoots(t.Context(), nil))
	require.NoError(t, s.DeleteByRoots(t.Context(), []string{a.Conversation.RootID}))
	require.NoError(t, s.DeleteByProject(t.Context(), b.Conversation.ProjectKey))
	// Assert no surviving FTS hits or status counts.
	require.Empty(
		t,
		search(
			t,
			s,
			filterFor(a.Conversation.Key, b.Conversation.Key, child.Conversation.Key),
			3,
			3,
			"alpha",
			"beta",
			"gamma",
		),
	)
	counts, err = s.StatusCounts(t.Context(), mo.None[string](), testFingerprint)
	require.NoError(t, err)
	require.Zero(t, counts)
}

// TestVectorScan checks streaming filters, callback errors and cancellation between rows.
func TestVectorScan(t *testing.T) {
	t.Parallel()
	// Arrange two vector-bearing conversations with several kinds, dates and fingerprints.
	s := openTestStore(t, t.TempDir())
	a, b := indexed("orch-1", "orch-1", "p"), indexed("orch-2", "orch-2", "p")
	first := passage(a, 1, 1, domain.BlockUser, "early")
	chosen := passage(a, 2, 2, domain.BlockAssistant, "chosen")
	upsert(
		t,
		s,
		a,
		1,
		first,
		chosen,
		passage(a, 2, 3, domain.BlockToolCall, "tool"),
		passage(a, 3, 4, domain.BlockAssistant, "other fingerprint"),
	)
	upsert(t, s, b, 1, passage(b, 2, 2, domain.BlockAssistant, "other conversation"))
	scope := filterFor(a.Conversation.Key, b.Conversation.Key)
	for _, hit := range search(t, s, scope, 5, 5, "early", "chosen", "tool", "other") {
		fp := testFingerprint
		if hit.Chunk.AnchorCursor == 4 {
			fp = "old"
		}
		require.NoError(t, s.SaveEmbeddings(t.Context(), fp, []memory.ChunkEmbedding{embedding(hit.Chunk)}))
	}
	f := filterFor(a.Conversation.Key)
	f.Blocks, f.Since, f.Until = mustBlockSet(nil), mo.Some(
		chosen.CreatedAt,
	), mo.Some(
		time.UnixMilli(5000),
	)
	// Act by scanning vectors in the selected conversation, category and date range.
	var got []memory.VectorChunk
	require.NoError(
		t,
		s.ScanVectors(
			t.Context(),
			f,
			testFingerprint,
			func(v memory.VectorChunk) error { got = append(got, v); return nil },
		),
	)
	// Assert the only eligible vector and its decoded values.
	require.Len(t, got, 1)
	require.Equal(t, chosen.Text, got[0].Chunk.Text)
	require.Equal(t, embedding(chosen).Vector, got[0].Vector)
	// Act with no eligible conversations and with an auxiliary-only filter.
	got = nil
	err := s.ScanVectors(t.Context(), filterFor(), testFingerprint, func(v memory.VectorChunk) error {
		got = append(got, v)
		return nil
	})
	auxOnly := filterFor(a.Conversation.Key)
	auxFilter, parseErr := domain.ParseSearchBlockSet([]domain.BlockFilter{
		domain.BlockFilterThinking,
		domain.BlockFilterToolCall,
	})
	require.NoError(t, parseErr)
	auxOnly.Blocks = auxFilter
	auxErr := s.ScanVectors(t.Context(), auxOnly, testFingerprint, func(v memory.VectorChunk) error {
		got = append(got, v)
		return nil
	})
	// Assert neither an empty eligibility set nor an auxiliary-only category scans vectors.
	require.NoError(t, err)
	require.NoError(t, auxErr)
	require.Empty(t, got)
	// Act once with a callback error and once with cancellation during a callback.
	stop := errors.New("stop scan")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	visits := 0
	all := filterFor(a.Conversation.Key)
	err = s.ScanVectors(t.Context(), all, testFingerprint, func(memory.VectorChunk) error { return stop })
	canceled := s.ScanVectors(
		ctx,
		all,
		testFingerprint,
		func(memory.VectorChunk) error { visits++; cancel(); return nil },
	)
	// Assert no subsequent callbacks after cancellation and preserve the visitor's error.
	require.ErrorIs(t, err, stop)
	require.ErrorIs(t, canceled, context.Canceled)
	require.Equal(t, 1, visits)
}

// TestRecreate checks degraded open, failed recreation, and recovery into a working store.
func TestRecreate(t *testing.T) {
	t.Parallel()
	// Arrange a corrupt file in the state directory.
	dir := t.TempDir()
	path := filepath.Join(dir, "memory.db")
	require.NoError(t, os.WriteFile(path, []byte("not a database"), 0o600))
	s := openTestStore(t, dir)
	// Act against degraded storage, then attempt a canceled rebuild.
	original := s.StorageError()
	_, statusErr := s.StatusCounts(t.Context(), mo.None[string](), "")
	_, queryErr := s.SearchFTS(t.Context(), memory.FTSQuery{})
	_, listErr := s.ListIndexedConversations(t.Context())
	_, fingerprintErr := s.ActiveEmbeddingFingerprint(t.Context())
	_, nextErr := s.NextUnembeddedBatch(t.Context(), testFingerprint, nil, 1)
	_, lookupErr := s.LookupEmbeddingsByHash(t.Context(), testFingerprint, []string{"hash:a"})
	_, loadErr := s.LoadConversationVectors(t.Context(), "orch-1", testFingerprint)
	scanErr := s.ScanVectors(t.Context(), filterFor(), testFingerprint, func(memory.VectorChunk) error { return nil })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	recreateErr := s.Recreate(ctx)
	// Assert diagnostics reach callers, including a no-op query, and track the latest failure.
	require.Error(t, original)
	require.ErrorIs(t, statusErr, original)
	for _, operationErr := range []error{queryErr, listErr, fingerprintErr, nextErr, lookupErr, loadErr, scanErr} {
		require.ErrorIs(t, operationErr, original)
	}
	require.ErrorIs(t, recreateErr, context.Canceled)
	require.ErrorIs(t, s.StorageError(), original)
	// Act by recreating again and writing and reading real chunks on the same Service.
	require.NoError(t, s.Recreate(t.Context()))
	c := indexed("orch-1", "orch-1", "p")
	upsert(t, s, c, 1, passage(c, 1, 1, domain.BlockUser, "recovered"))
	// Assert state is no longer degraded and the recreated schema is queryable.
	require.NoError(t, s.StorageError())
	require.Len(t, search(t, s, filterFor(c.Conversation.Key), 1, 1, "recovered"), 1)
	// Act by canceling recreation while a reader holds the pool lock.
	blocked, abort := context.WithCancel(t.Context())
	defer abort()
	finished := make(chan error, 1)
	s.mu.RLock()
	go func() { finished <- s.Recreate(blocked) }()
	// TryRLock starts failing only after recreation has queued its exclusive lock.
	for s.mu.TryRLock() {
		s.mu.RUnlock()
		runtime.Gosched()
	}
	abort()
	s.mu.RUnlock()
	// Assert the canceled rebuild leaves the live pools and existing index intact.
	require.ErrorIs(t, <-finished, context.Canceled)
	require.NoError(t, s.StorageError())
	require.Len(t, search(t, s, filterFor(c.Conversation.Key), 1, 1, "recovered"), 1)
	// Act by recreating again with live pools and a separate durable file beside the index.
	durable := filepath.Join(dir, "subfleet.db")
	require.NoError(t, os.WriteFile(durable, []byte("durable data"), 0o600))
	require.NoError(t, s.Recreate(t.Context()))
	// Assert the old derived index is gone but the durable store was not touched.
	require.Empty(t, search(t, s, filterFor(c.Conversation.Key), 1, 1, "recovered"))
	data, err := os.ReadFile(durable)
	require.NoError(t, err)
	require.Equal(t, "durable data", string(data))
}

// TestMigration002UpgradeCleansLegacyMediaAndToolVectors upgrades a v1 database cleanly without losing valid prose.
func TestMigration002UpgradeCleansLegacyMediaAndToolVectors(t *testing.T) {
	t.Parallel()
	// Arrange a Goose v1 derived database holding a clean prose+tool chat and a legacy media-bearing chat.
	dir := t.TempDir()
	dbPath := filepath.Join(dir, databaseFile)
	raw, err := sql.Open(driverName, dbPath)
	require.NoError(t, err)
	migrations, err := fs.Sub(migrationFiles, migrationsDir)
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, raw, migrations, goose.WithDisableGlobalRegistry(true))
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 1)
	require.NoError(t, err)
	_, err = raw.ExecContext(t.Context(), `
INSERT INTO memory_conversations(conversation_key, kind, root_task_id, project_key, last_source_cursor, updated_at_ms)
VALUES ('orch-clean', 'managed_chat', 'orch-clean', 'p', 10, 1000),
       ('orch-media', 'managed_chat', 'orch-media', 'p', 22, 2000);
INSERT INTO memory_chunks(id, conversation_key, root_task_id, project_key, turn_ordinal, chunk_index,
    anchor_cursor, anchor_slot, block_kind, created_at_ms, text, content_hash)
VALUES (1, 'orch-clean', 'orch-clean', 'p', 1, 0, 1, 0, 'assistant', 1000, 'clean decision', 'h-clean'),
       (2, 'orch-clean', 'orch-clean', 'p', 1, 0, 2, 0, 'tool_output', 1001, 'verbose log', 'h-tool'),
       (3, 'orch-media', 'orch-media', 'p', 1, 0, 3, 0, 'tool_output', 2000,
        '{"type":"image","data":"LEGACY_CANARY_BLOB"}', 'h-media');
INSERT INTO memory_embeddings(chunk_id, fingerprint, dims, vector, created_at_ms)
VALUES (1, ?, 2, ?, 1000), (2, ?, 2, ?, 1001), (3, ?, 2, ?, 2000);`,
		testFingerprint, encodeVector([]float32{1, 0}),
		testFingerprint, encodeVector([]float32{0, 1}),
		testFingerprint, encodeVector([]float32{1, 0}),
	)
	require.NoError(t, err)
	require.NoError(t, raw.Close())

	// Act by opening the v1 database through Service (running migration 002).
	s := openTestStore(t, dir)
	// Assert clean prose vector survived, legacy tool vector was dropped, and media conversation was reset for catch-up.
	require.NoError(t, s.StorageError())
	convs, err := s.ListIndexedConversations(t.Context())
	require.NoError(t, err)
	require.Len(t, convs, 1)
	require.Equal(t, "orch-clean", convs[0].Conversation.Key)
	require.Empty(t, search(t, s, filterFor("orch-media"), 5, 5, "LEGACY_CANARY_BLOB"))
	vecs, err := s.LoadConversationVectors(t.Context(), "orch-clean", testFingerprint)
	require.NoError(t, err)
	require.Len(t, vecs, 1)
	require.EqualValues(t, 1, vecs[0].Chunk.ID)
	// Act by closing and reopening after re-indexing a redacted media conversation.
	mediaConv := indexed("orch-media", "orch-media", "p")
	upsert(
		t,
		s,
		mediaConv,
		1,
		passage(mediaConv, 1, 3, domain.BlockToolOutput, `{"type":"image","data":"[binary omitted]"}`),
	)
	require.NoError(t, s.Close())
	reopened := openTestStore(t, dir)
	// Assert migration 002 does not repeat on subsequent opens.
	convs, err = reopened.ListIndexedConversations(t.Context())
	require.NoError(t, err)
	require.Len(t, convs, 2)
}

// TestMigration003ExcludesThinkingVectors purges legacy thinking embeddings while preserving conversation vectors.
func TestMigration003ExcludesThinkingVectors(t *testing.T) {
	t.Parallel()
	// Arrange a Goose v2 derived database with both assistant and legacy thinking embeddings.
	dir := t.TempDir()
	dbPath := filepath.Join(dir, databaseFile)
	raw, err := sql.Open(driverName, dbPath)
	require.NoError(t, err)
	migrations, err := fs.Sub(migrationFiles, migrationsDir)
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, raw, migrations, goose.WithDisableGlobalRegistry(true))
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 2)
	require.NoError(t, err)
	_, err = raw.ExecContext(t.Context(), `
INSERT INTO memory_conversations(conversation_key, kind, root_task_id, project_key, last_source_cursor, updated_at_ms)
VALUES ('orch-think', 'managed_chat', 'orch-think', 'p', 10, 1000);
INSERT INTO memory_chunks(id, conversation_key, root_task_id, project_key, turn_ordinal, chunk_index,
    anchor_cursor, anchor_slot, block_kind, created_at_ms, text, content_hash)
VALUES (1, 'orch-think', 'orch-think', 'p', 1, 0, 1, 0, 'assistant', 1000, 'assistant answer', 'h-a'),
       (2, 'orch-think', 'orch-think', 'p', 1, 0, 2, 0, 'thinking', 1001, '**Checking clock discrepancy**', 'h-t');
INSERT INTO memory_embeddings(chunk_id, fingerprint, dims, vector, created_at_ms)
VALUES (1, ?, 2, ?, 1000), (2, ?, 2, ?, 1001);`,
		testFingerprint, encodeVector([]float32{1, 0}),
		testFingerprint, encodeVector([]float32{0, 1}),
	)
	require.NoError(t, err)
	require.NoError(t, raw.Close())

	// Act by opening the v2 database through Service, applying migrations through 005.
	s := openTestStore(t, dir)

	// Assert the new schema version and that the prior migration still purges only thinking embeddings.
	require.NoError(t, s.StorageError())
	current, err := goose.NewProvider(goose.DialectSQLite3, s.writer, migrations, goose.WithDisableGlobalRegistry(true))
	require.NoError(t, err)
	version, err := current.GetDBVersion(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 5, version)
	vecs, err := s.LoadConversationVectors(t.Context(), "orch-think", testFingerprint)
	require.NoError(t, err)
	require.Len(t, vecs, 1)
	require.Equal(t, domain.BlockAssistant, vecs[0].Chunk.Kind)
	counts, err := s.StatusCounts(t.Context(), mo.None[string](), testFingerprint)
	require.NoError(t, err)
	require.Equal(t, memory.IndexCounts{
		Chunks:            2,
		EmbeddingsPending: 0,
	}, counts)

	// Act by querying FTS5 with a thinking-only block filter after migration.
	thinkingFilter, err := domain.ParseSearchBlockSet([]domain.BlockFilter{domain.BlockFilterThinking})
	require.NoError(t, err)
	f := filterFor("orch-think")
	f.Blocks = thinkingFilter
	hits := search(t, s, f, 5, 0, "discrepancy")

	// Assert the thinking chunk remains lexically searchable.
	require.Len(t, hits, 1)
	require.Equal(t, domain.BlockThinking, hits[0].Chunk.Kind)
}

// TestMigration005ExactSearchIndexes verifies that catch-up can reuse existing vectors.
func TestMigration005ExactSearchIndexes(t *testing.T) {
	t.Parallel()
	// Arrange a delegated conversation with committed progress at schema version four.
	dir := t.TempDir()
	dbPath := filepath.Join(dir, databaseFile)
	raw, err := sql.Open(driverName, dbPath)
	require.NoError(t, err)
	migrations, err := fs.Sub(migrationFiles, migrationsDir)
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, raw, migrations, goose.WithDisableGlobalRegistry(true))
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 4)
	require.NoError(t, err)
	_, err = raw.ExecContext(t.Context(), `
 INSERT INTO memory_conversations(conversation_key,kind,root_task_id,project_key,
 last_source_cursor,last_event_seq,updated_at_ms)
 VALUES ('child','subagent','root','p',12,7,1000);
 INSERT INTO memory_chunks VALUES (1,'child','root','p',1,0,1,0,'assistant',1000,'answer','h');
 INSERT INTO memory_embeddings VALUES (1,?,2,?,1000);`, testFingerprint, encodeVector([]float32{1, 0}))
	require.NoError(t, err)
	require.NoError(t, raw.Close())
	// Act by upgrading on open.
	s := openTestStore(t, dir)
	// Assert the recency indexes replace project time, progress resets and vectors survive.
	require.NoError(t, s.StorageError())
	var indexes string
	require.NoError(
		t,
		s.reader.QueryRowContext(t.Context(), "SELECT group_concat(name) FROM pragma_index_list('memory_chunks')").
			Scan(&indexes),
	)
	require.Contains(t, indexes, "memory_chunks_kind_recency")
	require.Contains(t, indexes, "memory_chunks_project_kind_recency")
	require.NotContains(t, indexes, "memory_chunks_project_time")
	conversations, err := s.ListIndexedConversations(t.Context())
	require.NoError(t, err)
	require.Len(t, conversations, 1)
	require.Zero(t, conversations[0].Watermark)
	vectors, err := s.LoadConversationVectors(t.Context(), "child", testFingerprint)
	require.NoError(t, err)
	require.Len(t, vectors, 1)
}

// explainPlan returns SQLite EXPLAIN QUERY PLAN detail lines for a query and arguments.
func explainPlan(t *testing.T, db *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var details []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notUsed, &detail))
		details = append(details, detail)
	}
	require.NoError(t, rows.Err())
	return details
}

// TestStatusCountsUsesIndexes verifies StatusCounts accuracy and index-backed query plans across all scopes.
func TestStatusCountsUsesIndexes(t *testing.T) {
	t.Parallel()
	// Arrange two projects with prose, auxiliary, embedded, and stale-fingerprint chunks.
	s := openTestStore(t, t.TempDir())
	alpha := indexed("orch-alpha", "orch-alpha", "alpha")
	beta := indexed("orch-beta", "orch-beta", "beta")
	aUser := passage(alpha, 1, 1, domain.BlockUser, "alpha prompt")
	aTool := passage(alpha, 1, 2, domain.BlockToolOutput, "alpha tool output")
	aReply := passage(alpha, 1, 3, domain.BlockAssistant, "alpha answer")
	bOutcome := passage(beta, 1, 10, domain.BlockOutcome, "beta outcome")
	bThink := passage(beta, 1, 11, domain.BlockThinking, "beta thinking")
	upsert(t, s, alpha, 1, aUser, aTool, aReply)
	upsert(t, s, beta, 1, bOutcome, bThink)
	betaBatch, err := s.NextUnembeddedBatch(t.Context(), testFingerprint, nil, 10)
	require.NoError(t, err)
	require.Len(t, betaBatch, 1)
	alphaBatch, err := s.NextUnembeddedBatch(t.Context(), testFingerprint, []int64{betaBatch[0].ID}, 10)
	require.NoError(t, err)
	require.Len(t, alphaBatch, 2)
	require.NoError(
		t,
		s.SaveEmbeddings(t.Context(), testFingerprint, []memory.ChunkEmbedding{embedding(alphaBatch[0])}),
	)
	require.NoError(
		t,
		s.SaveEmbeddings(t.Context(), "stale-fingerprint", []memory.ChunkEmbedding{embedding(betaBatch[0])}),
	)

	// Act and assert exact counts for global and project scopes with and without a fingerprint.
	cases := []struct {
		name        string
		projectKey  mo.Option[string]
		fingerprint string
		want        memory.IndexCounts
	}{
		{
			name:        "global with fingerprint",
			projectKey:  mo.None[string](),
			fingerprint: testFingerprint,
			want: memory.IndexCounts{
				Chunks:            5,
				EmbeddingsPending: 2,
			},
		},
		{
			name:        "global without fingerprint",
			projectKey:  mo.None[string](),
			fingerprint: "",
			want: memory.IndexCounts{
				Chunks:            5,
				EmbeddingsPending: 0,
			},
		},
		{
			name:        "project without fingerprint",
			projectKey:  mo.Some("alpha"),
			fingerprint: "",
			want: memory.IndexCounts{
				Chunks:            3,
				EmbeddingsPending: 0,
			},
		},
		{
			name:        "project with fingerprint",
			projectKey:  mo.Some("alpha"),
			fingerprint: testFingerprint,
			want: memory.IndexCounts{
				Chunks:            3,
				EmbeddingsPending: 1,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by counting chunks and inspecting the SQLite query plan.
			got, err := s.StatusCounts(t.Context(), tc.projectKey, tc.fingerprint)
			require.NoError(t, err)
			query, args := statusCountsQuery(tc.projectKey, tc.fingerprint)
			plan := explainPlan(t, s.reader, query, args...)

			// Assert counts match and no step falls back to a full chunks scan or embeddings table lookup.
			require.Equal(t, tc.want, got)
			for _, step := range plan {
				if strings.HasPrefix(step, "SCAN ") && !strings.Contains(step, "CONSTANT ROW") {
					require.Contains(t, step, "INDEX ", "expected indexed scan in query plan: %v", plan)
				}
				require.NotContains(
					t,
					step,
					"USING INTEGER PRIMARY KEY",
					"avoid table PK probe on embeddings: %v",
					plan,
				)
			}
		})
	}
}
