//go:build !integration

package memory

import (
	"context"
	"errors"
	"fmt"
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
	// Arrange a strong semantic result, several hundred weak vector candidates, and overlapping lexical hits.
	strong := rankChunk(2, 11, memory.BlockAssistant, "cross-lingual paraphrase")
	weak := rankChunk(3, 12, memory.BlockToolOutput, "need")
	overlap := rankChunk(4, 12, memory.BlockToolOutput, "need and second")
	vectors := []vectorMatch{{chunk: strong, score: 1}}
	for i := range 58 {
		vectors = append(vectors, vectorMatch{
			chunk: rankChunk(int64(i)+5, int64(i)+100, memory.BlockAssistant, "other"),
			score: .5,
		})
	}
	vectors = append(vectors, vectorMatch{
		chunk: weak,
		score: .01,
	})
	// Act with one lexical term matched, then with a stronger overlapping lexical hit.
	low := mergeRanks([]LexicalMatch{{Chunk: weak, MatchedTerms: 1}}, vectors, 2)
	high := mergeRanks([]LexicalMatch{{Chunk: weak, MatchedTerms: 1}, {Chunk: overlap, MatchedTerms: 2}}, vectors, 2)
	// Assert weak incidental lexical noise cannot displace the best semantic hit, and each anchor appears once.
	require.Equal(t, strong.ID, low[0].chunk.ID)
	require.True(t, low[0].vector)
	require.False(t, low[0].lexical)
	require.Len(t, high, len(vectors))
	for i := range high {
		if high[i].chunk.AnchorCursor == weak.AnchorCursor {
			require.Equal(t, overlap.ID, high[i].chunk.ID)
			require.True(t, high[i].lexical && high[i].vector)
		}
	}
	require.Equal(t, []string{"тест", "query"}, queryTerms("И тест AND query тест"))
	require.Equal(t, []string{"the", "и"}, queryTerms("the и the"))
}

// TestNonPositiveVectorsDoNotBoostLexicalNoise verifies that only semantic matches earn vector rank.
func TestNonPositiveVectorsDoNotBoostLexicalNoise(t *testing.T) {
	t.Parallel()
	// Arrange one true semantic hit and lexical noise with orthogonal and opposite vectors.
	store := NewMockIndexStore(gomock.NewController(t))
	service := New(store, nil, nil, nil, nil, enabledMemory())
	g := service.snapshot()
	filter := chunkFilter([]Conversation{testConversation("orch-1", "work")}, memory.BlockFilterAll,
		mo.None[time.Time](), mo.None[time.Time]())
	strong := rankChunk(1, 1, memory.BlockAssistant, "cross-lingual decision")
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

// TestVectorCandidateQuotas checks pre-truncation quotas under a tool-output flood.
func TestVectorCandidateQuotas(t *testing.T) {
	t.Parallel()
	// Arrange more high-ranked tool hits than the entire candidate pool can hold.
	store := NewMockIndexStore(gomock.NewController(t))
	service := New(store, nil, nil, nil, nil, enabledMemory())
	g := service.snapshot()
	filter := chunkFilter(
		[]Conversation{testConversation("orch-1", "work")},
		memory.BlockFilterAll,
		mo.None[time.Time](),
		mo.None[time.Time](),
	)
	store.EXPECT().ScanVectors(gomock.Any(), filter, g.fingerprint, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ ChunkFilter, _ string, visit func(VectorChunk) error) error {
			for i := range 90 {
				kind, vector := memory.BlockToolOutput, []float32{1, 0}
				if i >= 50 {
					kind, vector = memory.BlockAssistant, []float32{.6, .8}
				}
				if err := visit(VectorChunk{
					Chunk:  rankChunk(int64(i), int64(i), kind, "passage"),
					Vector: vector,
				}); err != nil {
					return err
				}
			}
			return nil
		})
	// Act by streaming and then balancing the results after fusion.
	matches, err := service.vectorCandidates(t.Context(), g, filter, []float32{1, 0})
	require.NoError(t, err)
	final := balancedMatches(mergeRanks(nil, matches, 1), filter.Blocks, 10)
	// Assert that the tool flood did not evict prose and the final balance caps tool outputs.
	require.Len(t, matches, 60)
	require.Len(t, final, 10)
	var tool int
	for i := range final {
		if final[i].chunk.Kind == memory.BlockToolOutput {
			tool++
		}
	}
	require.Equal(t, 5, tool)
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
	filter := chunkFilter(conversations, memory.BlockFilterAll, mo.None[time.Time](), mo.None[time.Time]())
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
	pool, err := service.rankedPool(t.Context(), g, "needle sfo_hidden", conversations, filter, 1)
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

// TestFilteredVectorPool keeps the highest-scoring sixty chunks without splitting a filtered pool.
func TestFilteredVectorPool(t *testing.T) {
	t.Parallel()
	// Arrange an increasing stream of tool output vectors to force replacement at the heap boundary.
	store := NewMockIndexStore(gomock.NewController(t))
	service := New(store, nil, nil, nil, nil, enabledMemory())
	g := service.snapshot()
	filter := chunkFilter([]Conversation{testConversation("orch-1", "work")}, memory.BlockFilterToolOutput,
		mo.None[time.Time](), mo.None[time.Time]())
	store.EXPECT().ScanVectors(gomock.Any(), filter, g.fingerprint, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ ChunkFilter, _ string, visit func(VectorChunk) error) error {
			for i := range 70 {
				vector, _ := normalized([]float32{float32(i + 1), 1})
				c := rankChunk(int64(i), int64(i), memory.BlockToolOutput, "result")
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
	filter := chunkFilter(conversations, memory.BlockFilterAll, mo.None[time.Time](), mo.None[time.Time]())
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
	pool, err := service.rankedPool(t.Context(), g, "needle", conversations, filter, 1)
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
	}
}
