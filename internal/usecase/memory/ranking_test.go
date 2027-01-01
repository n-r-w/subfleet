//go:build !integration

package memory

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// TestRankFusion preserves semantic precedence for weak incidental terms and deduplicates overlaps.
func TestRankFusion(t *testing.T) {
	t.Parallel()
	// Arrange a strong semantic result, a rank-2 weak vector candidate, an absent lexical-only hit, and an overlap.
	strong := rankChunk(2, 11, memory.BlockAssistant, "cross-lingual paraphrase")
	weak := rankChunk(3, 12, memory.BlockToolOutput, "need")
	overlap := rankChunk(4, 12, memory.BlockToolOutput, "need and second")
	exactOnly := rankChunk(5, 13, memory.BlockToolOutput, "ErrTokenExpired")
	vectors := []vectorMatch{
		{chunk: strong, score: 1},
		{chunk: weak, score: .01},
	}
	// Act with a single-term lexical hit on rank-2 vector, a lexical-only single-term hit, and a two-term overlap.
	low := mergeRanks([]LexicalMatch{
		{Chunk: weak, MatchedTerms: 1},
		{Chunk: exactOnly, MatchedTerms: 1},
	}, vectors, 2)
	high := mergeRanks([]LexicalMatch{{Chunk: weak, MatchedTerms: 1}, {Chunk: overlap, MatchedTerms: 2}}, vectors, 2)
	lexicalOnly := mergeRanks([]LexicalMatch{
		{Chunk: weak, MatchedTerms: 1},
		{Chunk: strong, MatchedTerms: 2},
	}, nil, 2)
	// Assert single-token noise keeps lexical provenance without beating semantic #1, and BM25 order holds.
	require.Equal(t, strong.ID, low[0].chunk.ID)
	require.True(t, low[0].vector)
	require.False(t, low[0].lexical)
	require.Equal(t, weak.ID, low[1].chunk.ID)
	require.True(t, low[1].vector)
	require.True(t, low[1].lexical)
	require.InDelta(t, 1.0/float64(rankOffset+2), low[1].score, 1e-9)
	root := testRoot(strong.RootID, strong.ProjectKey)
	conv := testConversation(root.RootID, root.ProjectKey)
	require.True(t, webHit(&low[0], "need rollback", conv, root).SemanticOnly)
	require.False(t, webHit(&low[1], "need rollback", conv, root).SemanticOnly)
	require.Len(t, low, 3)
	require.Equal(t, exactOnly.ID, low[2].chunk.ID)
	require.True(t, low[2].lexical)
	require.False(t, low[2].vector)
	require.Equal(t, weak.ID, lexicalOnly[0].chunk.ID)
	require.Len(t, high, len(vectors))
	for i := range high {
		if high[i].chunk.AnchorCursor == weak.AnchorCursor {
			require.True(t, high[i].lexical && high[i].vector)
		}
	}
	// Act by merging two overlapping lexical chunks on the same anchor without vectors.
	dedup := mergeRanks([]LexicalMatch{{Chunk: weak, MatchedTerms: 1}, {Chunk: overlap, MatchedTerms: 2}}, nil, 2)
	// Assert overlapping lexical chunks deduplicate to the higher-ranked chunk.
	require.Len(t, dedup, 1)
	require.Equal(t, weak.ID, dedup[0].chunk.ID)
	require.Equal(t, []string{"тест", "query"}, queryTerms("И тест AND query тест"))
	require.Equal(t, []string{"the", "и"}, queryTerms("the и the"))
}

// TestQueryTermsCompoundIdentifiersAndStopwords keeps internal identifier separators intact while dropping noise words.
func TestQueryTermsCompoundIdentifiersAndStopwords(t *testing.T) {
	t.Parallel()
	// Arrange queries with compound identifiers, sentence punctuation, and high-frequency stopwords.
	cases := []struct {
		query string
		want  []string
	}{
		{query: "zqxw987654_no_such_marker", want: []string{"zqxw987654_no_such_marker"}},
		{
			query: "check (AC-3.7) in subagent_start and recall.go.",
			want:  []string{"check", "ac-3.7", "subagent_start", "recall.go"},
		},
		{
			query: "hello. world foo...bar alpha--beta -flag _private end.",
			want:  []string{"hello", "world", "foo", "bar", "alpha", "beta", "flag", "private", "end"},
		},
		{query: "no not such into без если или уже все marker", want: []string{"marker"}},
		{query: "no not such", want: []string{"no", "not", "such"}},
		{query: ":: --- ___ ...", want: nil},
	}
	for _, tc := range cases {
		// Act by tokenizing each query.
		got := queryTerms(tc.query)
		present := hasQueryTerms(tc.query)
		// Assert compound tokens survive whole while surrounding punctuation and stopwords are removed.
		require.Equal(t, tc.want, got, "query=%q", tc.query)
		require.Equal(t, len(got) != 0, present, "query=%q", tc.query)
	}
}

// TestBalancedMatchesPreservesTopOneAndFillsSlots checks prose reservation without starving limit=1 or underfilling.
func TestBalancedMatchesPreservesTopOneAndFillsSlots(t *testing.T) {
	t.Parallel()
	// Arrange 19 high-ranked tool outputs followed by one prose hit.
	items := make([]rankedMatch, 0, 20)
	for i := range 19 {
		items = append(items, rankedMatch{
			chunk:   rankChunk(int64(i+1), int64(i+1), memory.BlockToolOutput, "log"),
			score:   float64(100 - i),
			best:    float64(100 - i),
			lexical: true,
			vector:  false,
		})
	}
	prose := rankedMatch{
		chunk:   rankChunk(100, 100, memory.BlockAssistant, "decision"),
		score:   1,
		best:    1,
		lexical: true,
		vector:  false,
	}
	items = append(items, prose)
	// Act with limit=1 and limit=20 on mixed prose and tool results.
	topOne := balancedMatches(items, testAllBlocks(t), 1)
	full := balancedMatches(items, testAllBlocks(t), 20)
	// Assert limit=1 keeps the #1 tool output and limit=20 fills all slots while retaining prose.
	require.Len(t, topOne, 1)
	require.EqualValues(t, 1, topOne[0].chunk.ID)
	require.Len(t, full, 20)
	require.Equal(t, prose.chunk.ID, full[19].chunk.ID)
}

// TestNonPositiveVectorsDoNotBoostLexicalNoise verifies that only semantic matches earn vector rank.
func TestNonPositiveVectorsDoNotBoostLexicalNoise(t *testing.T) {
	t.Parallel()
	// Arrange one true semantic hit and lexical noise with orthogonal and opposite vectors.
	store := NewMockIndexStore(gomock.NewController(t))
	service := New(store, nil, nil, nil, nil, enabledMemory())
	g := service.snapshot()
	filter := chunkFilter([]Conversation{testConversation("orch-1", "work")}, testAllBlocks(t),
		mo.None[time.Time](), mo.None[time.Time]())
	strong := rankChunk(1, 1, memory.BlockAssistant, "cross-lingual architecture decision")
	orthogonal := rankChunk(2, 2, memory.BlockToolOutput, "noise")
	opposite := rankChunk(3, 3, memory.BlockToolOutput, "other noise")
	store.EXPECT().ScanVectors(gomock.Any(), filter, g.fingerprint, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ ChunkFilter, _ string, visit func(VectorChunk) error) error {
			for _, row := range []VectorChunk{
				{Chunk: strong, Vector: []float32{1, 0}},
				{Chunk: orthogonal, Vector: []float32{0, 1}},
				{Chunk: opposite, Vector: []float32{-1, 0}},
			} {
				if err := visit(row); err != nil {
					return err
				}
			}
			return nil
		})

	// Act by scanning vectors and fusing both incidental lexical matches.
	vectors, err := service.vectorCandidates(t.Context(), g, filter, []float32{1, 0})
	require.NoError(t, err)
	ranked := mergeRanks([]LexicalMatch{
		{Chunk: orthogonal, MatchedTerms: 1}, {Chunk: opposite, MatchedTerms: 1},
	}, vectors, 2)

	// Assert the decision ranks first and the other hits have only lexical provenance.
	require.Len(t, ranked, 3)
	require.Equal(t, strong.ID, ranked[0].chunk.ID)
	require.True(t, ranked[0].vector)
	for _, hit := range ranked[1:] {
		require.True(t, hit.lexical)
		require.False(t, hit.vector)
	}
}

// TestVectorCandidateQuotas checks that mixed-category vector scans retain only bounded prose hits.
func TestVectorCandidateQuotas(t *testing.T) {
	t.Parallel()
	// Arrange non-prose rows alongside more prose vectors than the mixed-category prose quota.
	store := NewMockIndexStore(gomock.NewController(t))
	service := New(store, nil, nil, nil, nil, enabledMemory())
	g := service.snapshot()
	filter := chunkFilter(
		[]Conversation{testConversation("orch-1", "work")},
		testAllBlocks(t),
		mo.None[time.Time](),
		mo.None[time.Time](),
	)
	store.EXPECT().ScanVectors(gomock.Any(), filter, g.fingerprint, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ ChunkFilter, _ string, visit func(VectorChunk) error) error {
			for i := range 90 {
				kind, vector := memory.BlockToolOutput, []float32{1, 0}
				if i < 20 {
					kind = memory.BlockThinking
				}
				if i >= 45 {
					kind, vector = memory.BlockAssistant, []float32{.6, .8}
				}
				if err := visit(VectorChunk{
					Chunk:  rankChunk(int64(i), int64(i), kind, "substantive prose passage for quota test"),
					Vector: vector,
				}); err != nil {
					return err
				}
			}
			return nil
		})
	// Act by streaming and ranking the candidate set.
	matches, err := service.vectorCandidates(t.Context(), g, filter, []float32{1, 0})
	require.NoError(t, err)
	final := balancedMatches(mergeRanks(nil, matches, 1), filter.Blocks, 10)
	// Assert non-prose vectors are excluded and prose candidates cap at the mixed-category prose quota.
	require.Len(t, matches, proseCandidates)
	require.Len(t, final, 10)
	for i := range matches {
		require.True(t, matches[i].chunk.Kind.IsProse())
	}
}

// TestQueryFailureDegrades checks that query embedding gets a capped deadline and sanitized payload.
func TestQueryFailureDegrades(t *testing.T) {
	t.Parallel()
	// Arrange one lexical match and a configured but failing query embedding provider.
	control := gomock.NewController(t)
	store, provider := NewMockIndexStore(control), NewMockEmbedder(control)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("model"))
	service := New(store, nil, nil, provider, nil, cfg)
	g := service.snapshot()
	conversations := []Conversation{testConversation("orch-1", "work")}
	filter := chunkFilter(conversations, testAllBlocks(t), mo.None[time.Time](), mo.None[time.Time]())
	providerErr := errors.New("upstream 503")
	lexical := LexicalMatch{
		Chunk:        rankChunk(1, 1, memory.BlockAssistant, "needle"),
		MatchedTerms: 1,
	}
	store.EXPECT().SearchFTS(gomock.Any(), gomock.Any()).Return([]LexicalMatch{lexical}, nil)
	provider.EXPECT().
		Embed(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, req EmbedRequest) ([][]float32, error) {
			require.NotContains(t, req.Texts[0], "sfo_hidden")
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			if time.Until(deadline) > 5*time.Second {
				return nil, fmt.Errorf("query timeout not capped")
			}
			return nil, providerErr
		})
	// Act by ranking the query.
	pool, err := service.rankedPool(
		t.Context(),
		g,
		"needle sfo_hidden",
		EligibleConversations{
			Conversations:           conversations,
			Watermarks:              nil,
			Roots:                   nil,
			ExcludedProjectsOmitted: false,
		},
		filter,
		1,
	)
	// Assert the full original failure is retained, lexical content still returns, and provenance is truthful.
	require.NoError(t, err)
	require.ErrorIs(t, pool.diagnostic, providerErr)
	require.Equal(t, memory.ModeFullTextFallback, pool.mode)
	require.Len(t, pool.matches, 1)
	root := testRoot("orch-1", "work")
	hit := webHit(&pool.matches[0], "different", conversations[0], root)
	require.False(t, hit.SemanticOnly)
	require.ErrorIs(t, service.diagnostics.embeddingErr, providerErr)
}

// TestFilteredVectorPool keeps the highest-scoring sixty prose chunks for an explicit prose filter.
func TestFilteredVectorPool(t *testing.T) {
	t.Parallel()
	// Arrange an increasing stream of prose vectors to force replacement at the heap boundary.
	store := NewMockIndexStore(gomock.NewController(t))
	service := New(store, nil, nil, nil, nil, enabledMemory())
	g := service.snapshot()
	filter := chunkFilter([]Conversation{testConversation("orch-1", "work")}, testDefaultBlocks(t),
		mo.None[time.Time](), mo.None[time.Time]())
	store.EXPECT().ScanVectors(gomock.Any(), filter, g.fingerprint, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ ChunkFilter, _ string, visit func(VectorChunk) error) error {
			for i := range 70 {
				vector, _ := normalized([]float32{float32(i + 1), 1})
				c := rankChunk(int64(i), int64(i), memory.BlockAssistant, "substantive prose result for pool test")
				if err := visit(VectorChunk{
					Chunk:  c,
					Vector: vector,
				}); err != nil {
					return err
				}
			}
			return nil
		})
	// Act by ranking the filtered stream.
	hits, err := service.vectorCandidates(t.Context(), g, filter, []float32{1, 0})
	// Assert the full quota applies and the lowest scores in the stream were displaced.
	require.NoError(t, err)
	require.Len(t, hits, 60)
	require.EqualValues(t, 69, hits[0].chunk.ID)
	require.EqualValues(t, 10, hits[len(hits)-1].chunk.ID)
	require.Len(t, balancedMatches(mergeRanks(nil, hits, 1), filter.Blocks, 1), 1)
}

// TestAuxiliaryOnlyFilterSkipsQueryEmbedding runs lexical retrieval for thinking and tool categories without embedding.
func TestAuxiliaryOnlyFilterSkipsQueryEmbedding(t *testing.T) {
	t.Parallel()
	// Arrange configured embeddings and non-prose category filters; provider must never be called.
	control := gomock.NewController(t)
	store, provider := NewMockIndexStore(control), NewMockEmbedder(control)
	cfg := enabledMemory()
	cfg.Embeddings = mo.Some(testEmbedding("model"))
	service := New(store, nil, nil, provider, nil, cfg)
	g := service.snapshot()
	conversations := []Conversation{testConversation("orch-1", "work")}
	toolAndThinking, err := memory.ParseSearchBlockSet([]memory.BlockFilter{
		memory.BlockFilterThinking,
		memory.BlockFilterToolOutput,
	})
	require.NoError(t, err)
	filter := chunkFilter(conversations, toolAndThinking, mo.None[time.Time](), mo.None[time.Time]())
	lexical := LexicalMatch{
		Chunk:        rankChunk(1, 1, memory.BlockToolOutput, "exit code 127"),
		MatchedTerms: 2,
	}
	store.EXPECT().SearchFTS(gomock.Any(), gomock.Any()).Return([]LexicalMatch{lexical}, nil)
	// Act by running ranked retrieval on the thinking and tool categories.
	pool, err := service.rankedPool(
		t.Context(),
		g,
		"exit code",
		EligibleConversations{
			Conversations:           conversations,
			Watermarks:              nil,
			Roots:                   nil,
			ExcludedProjectsOmitted: false,
		},
		filter,
		5,
	)
	// Assert lexical results return directly in full-text mode without invoking the embedder.
	require.NoError(t, err)
	require.Equal(t, memory.ModeFullText, pool.mode)
	require.NoError(t, pool.diagnostic)
	require.Len(t, pool.matches, 1)
	require.Equal(t, lexical.Chunk.ID, pool.matches[0].chunk.ID)

	// Act and assert empty eligible scope on auxiliary-only categories reports full-text without calling the embedder.
	emptyPool, err := service.rankedPool(t.Context(), g, "exit code", EligibleConversations{}, filter, 5)
	require.NoError(t, err)
	require.Equal(t, memory.ModeFullText, emptyPool.mode)
	require.Empty(t, emptyPool.matches)
}

// TestPrefixedQueryRedactsStructuredMedia ensures query prefixes do not bypass standalone JSON media hygiene.
func TestPrefixedQueryRedactsStructuredMedia(t *testing.T) {
	t.Parallel()
	// Arrange an embeddings provider with a query prefix and a standalone JSON image query.
	control := gomock.NewController(t)
	provider := NewMockEmbedder(control)
	cfg := enabledMemory()
	model := testEmbedding("model")
	cfg.Embeddings = mo.Some(model)
	service := New(nil, nil, nil, provider, nil, cfg)
	g := service.snapshot()
	const payload = `{"type":"audio","data":"SECRET_AUDIO_BYTES"}`
	provider.EXPECT().Embed(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req EmbedRequest) ([][]float32, error) {
			require.Len(t, req.Texts, 1)
			require.True(t, strings.HasPrefix(req.Texts[0], model.QueryPrefix))
			require.Contains(t, req.Texts[0], binaryOmitted)
			require.NotContains(t, req.Texts[0], "SECRET_AUDIO_BYTES")
			return [][]float32{{1, 0}}, nil
		},
	)
	// Act by computing the query vector.
	vec, err := service.queryVector(t.Context(), g, payload)
	// Assert the sanitized request succeeded.
	require.NoError(t, err)
	require.Equal(t, []float32{1, 0}, vec)
}

// TestIncompatibleQueryDimensionsDegrade checks that a mismatched model response does not imply semantic success.
func TestIncompatibleQueryDimensionsDegrade(t *testing.T) {
	t.Parallel()
	// Arrange an authorized lexical hit and a query vector incompatible with the active stored vectors.
	control := gomock.NewController(t)
	store, provider := NewMockIndexStore(control), NewMockEmbedder(control)
	cfg := enabledMemory()
	model := testEmbedding("model")
	cfg.Embeddings = mo.Some(model)
	service := New(store, nil, nil, provider, nil, cfg)
	g := service.snapshot()
	conversations := []Conversation{testConversation("orch-1", "work")}
	filter := chunkFilter(conversations, testAllBlocks(t), mo.None[time.Time](), mo.None[time.Time]())
	chunk := rankChunk(1, 1, memory.BlockAssistant, "needle")
	store.EXPECT().SearchFTS(gomock.Any(), gomock.Any()).Return([]LexicalMatch{{Chunk: chunk, MatchedTerms: 1}}, nil)
	model.Timeout = queryDeadline
	provider.EXPECT().Embed(gomock.Any(), EmbedRequest{
		Provider: model,
		Texts:    []string{"query: needle"},
	}).Return([][]float32{{1, 0}}, nil)
	store.EXPECT().ScanVectors(gomock.Any(), filter, g.fingerprint, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ ChunkFilter, _ string, visit func(VectorChunk) error) error {
			if err := visit(VectorChunk{
				Chunk:  rankChunk(2, 2, memory.BlockAssistant, "unrelated"),
				Vector: []float32{1, 0},
			}); err != nil {
				return err
			}
			return visit(VectorChunk{
				Chunk:  chunk,
				Vector: []float32{1, 0, 0},
			})
		})
	// Act by running hybrid retrieval with incompatible document and query dimensions.
	pool, err := service.rankedPool(
		t.Context(),
		g,
		"needle",
		EligibleConversations{
			Conversations:           conversations,
			Watermarks:              nil,
			Roots:                   nil,
			ExcludedProjectsOmitted: false,
		},
		filter,
		1,
	)
	store.EXPECT().StatusCounts(gomock.Any(), mo.None[string](), g.fingerprint).Return(IndexCounts{}, nil)
	store.EXPECT().StorageError().Return(nil)
	status, statusErr := service.Status(t.Context(), false, mo.None[string]())
	// Assert the response and operator status truthfully describe the lexical fallback.
	require.NoError(t, err)
	require.Error(t, pool.diagnostic)
	require.Equal(t, memory.ModeFullTextFallback, pool.mode)
	require.Len(t, pool.matches, 1)
	require.False(t, pool.matches[0].vector)
	require.Equal(t, chunk.ID, pool.matches[0].chunk.ID)
	require.NoError(t, statusErr)
	require.Equal(t, memory.ModeFullTextFallback, status.InteractiveMode)
	require.Equal(t, memory.ProviderUnavailable, status.Embeddings.Status)
	require.Contains(t, status.Embeddings.Error.OrEmpty(), "dimensions")
	require.True(t, status.Index.StorageError.IsNone())
}

// testAllBlocks builds a four-category block set through the production parser.
func testAllBlocks(t *testing.T) memory.BlockSet {
	t.Helper()
	set, err := memory.ParseSearchBlockSet([]memory.BlockFilter{
		memory.BlockFilterConversation,
		memory.BlockFilterThinking,
		memory.BlockFilterToolCall,
		memory.BlockFilterToolOutput,
	})
	require.NoError(t, err)
	return set
}

// testDefaultBlocks builds the default conversation block set through the production parser.
func testDefaultBlocks(t *testing.T) memory.BlockSet {
	t.Helper()
	set, err := memory.ParseSearchBlockSet(nil)
	require.NoError(t, err)
	return set
}

// rankChunk creates a complete ranking passage with distinct durable identity.
func rankChunk(id, cursor int64, kind memory.BlockKind, text string) Chunk {
	return Chunk{
		ID:              id,
		ConversationKey: "orch-1",
		RootID:          "orch-1",
		ProjectKey:      "work",
		Turn:            1,
		Index:           0,
		AnchorCursor:    cursor,
		AnchorSlot:      0,
		Kind:            kind,
		CreatedAt:       time.Time{},
		Text:            text,
		ContentHash:     "",
	}
}

// testEmbedding returns an optional provider setting with an interactive deadline above the cap.
func testEmbedding(model string) config.MemoryEmbeddingsConfig {
	return config.MemoryEmbeddingsConfig{
		BaseURL:        "http://example.test",
		Model:          model,
		APIKeyEnv:      mo.None[string](),
		QueryPrefix:    "query: ",
		DocumentPrefix: "document: ",
		Timeout:        time.Minute,
		MinScore:       config.DefaultMemoryMinScore,
	}
}

// TestVectorCandidatesMinScore verifies weak scores and ultra-short hub fragments are excluded.
func TestVectorCandidatesMinScore(t *testing.T) {
	t.Parallel()
	// Arrange prose vectors spanning ultra-short hub noise, weak (0.42), borderline (0.48), and strong matches.
	ctl := gomock.NewController(t)
	store := NewMockIndexStore(ctl)
	cfg := enabledMemory()
	embed := testEmbedding("bge-m3")
	cfg.Embeddings = mo.Some(embed)
	service := New(store, nil, nil, nil, nil, cfg)
	unit := func(score float64) []float32 {
		return []float32{float32(score), float32(math.Sqrt(1 - score*score))}
	}
	rows := []VectorChunk{
		{Chunk: rankChunk(1, 1, memory.BlockUser, "/handoff"), Vector: unit(0.95)},
		{
			Chunk:  rankChunk(2, 2, memory.BlockAssistant, "Weak semantic candidate below the default threshold."),
			Vector: unit(0.42),
		},
		{
			Chunk:  rankChunk(3, 3, memory.BlockAssistant, "Moderate semantic match above the default floor."),
			Vector: unit(0.62),
		},
		{
			Chunk:  rankChunk(4, 4, memory.BlockAssistant, "Strong semantic match well above the strict threshold."),
			Vector: unit(0.85),
		},
		{
			Chunk:  rankChunk(5, 5, memory.BlockAssistant, "Borderline semantic match kept at the default floor."),
			Vector: unit(0.48),
		},
	}
	filter := ChunkFilter{
		ConversationKeys: []string{"orch-1"},
		Blocks:           testAllBlocks(t),
		Since:            mo.None[time.Time](),
		Until:            mo.None[time.Time](),
	}
	store.EXPECT().ScanVectors(gomock.Any(), filter, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ ChunkFilter, _ string, visit func(VectorChunk) error) error {
			for _, row := range rows {
				if err := visit(row); err != nil {
					return err
				}
			}
			return nil
		},
	).Times(2)

	// Act with default min_score (0.45).
	defaultHits, err := service.vectorCandidates(t.Context(), service.snapshot(), filter, []float32{1, 0})
	// Assert ultra-short /handoff and 0.42 noise are filtered out while 0.85, 0.62, and 0.48 are retained in score order.
	require.NoError(t, err)
	require.Len(t, defaultHits, 3)
	require.Equal(t, int64(4), defaultHits[0].chunk.ID)
	require.Equal(t, int64(3), defaultHits[1].chunk.ID)
	require.Equal(t, int64(5), defaultHits[2].chunk.ID)

	// Act after hot-reloading a stricter min_score (0.70) without changing model or document prefix.
	before := service.snapshot()
	embed.MinScore = 0.70
	cfg.Embeddings = mo.Some(embed)
	require.True(t, service.ApplyConfig(cfg))
	after := service.snapshot()
	// Assert fingerprint and write epoch stay unchanged (no vector invalidation) and 0.48 and 0.62 are now filtered out.
	require.Equal(t, before.fingerprint, after.fingerprint)
	require.Equal(t, before.epoch, after.epoch)
	strictHits, err := service.vectorCandidates(t.Context(), after, filter, []float32{1, 0})
	require.NoError(t, err)
	require.Len(t, strictHits, 1)
	require.Equal(t, int64(4), strictHits[0].chunk.ID)
	require.NoError(t, service.Close(t.Context()))
}
