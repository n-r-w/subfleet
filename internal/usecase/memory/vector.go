package memory

import (
	"cmp"
	"container/heap"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// minSemanticRunes excludes ultra-short fragments (e.g. slash commands or two-word thought headers)
// that cluster near embedding space hubs; they remain searchable via full-text and Exact.
const minSemanticRunes = 24

// normalized validates and normalizes a provider or mean vector without mutating its input.
func normalized(vector []float32) ([]float32, bool) {
	var squares float64
	for _, value := range vector {
		squares += float64(value) * float64(value)
	}
	if squares == 0 || math.IsNaN(squares) || math.IsInf(squares, 0) {
		return nil, false
	}
	out := make([]float32, len(vector))
	norm := math.Sqrt(squares)
	for i, value := range vector {
		out[i] = float32(float64(value) / norm)
	}
	return out, true
}

// cosine computes the similarity of normalized vectors of the same dimension.
func cosine(a, b []float32) float64 {
	var total float64
	for i, v := range a {
		total += float64(v) * float64(b[i])
	}
	return total
}

// vectorMatch associates one passage with its cosine score.
type vectorMatch struct {
	chunk Chunk   // Candidate passage.
	score float64 // Cosine similarity.
}

// vectorHeap keeps the worst retained candidate at its root.
type vectorHeap []vectorMatch

// Len reports heap occupancy.
func (h vectorHeap) Len() int { return len(h) }

// Less orders by weakest candidate first.
func (h vectorHeap) Less(i, j int) bool { return compareVector(h[i], h[j]) > 0 }

// Swap updates two heap slots.
func (h vectorHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

// Push appends the candidate inserted by the heap.
func (h *vectorHeap) Push(x any) { *h = append(*h, x.(vectorMatch)) }

// Pop removes the last candidate reordered by the heap.
func (h *vectorHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	old[len(old)-1] = vectorMatch{}
	*h = old[:len(old)-1]
	return x
}

// keep inserts a candidate only if it improves the bounded pool.
func (h *vectorHeap) keep(value vectorMatch, limit int) {
	if limit == 0 {
		return
	}
	if len(*h) < limit {
		heap.Push(h, value)
		return
	}
	if compareVector(value, (*h)[0]) < 0 {
		(*h)[0] = value
		heap.Fix(h, 0)
	}
}

// compareVector puts stronger matches first and uses deterministic passage IDs on ties.
func compareVector(a, b vectorMatch) int {
	return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.chunk.ID, b.chunk.ID))
}

// semanticMinScore returns a valid configured cosine floor or falls back to the default.
func semanticMinScore(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 || value >= 1 {
		return config.DefaultMemoryMinScore
	}
	return value
}

// vectorCandidates retains the highest-scoring prose vectors while streaming the durable scan.
func (s *Service) vectorCandidates(
	ctx context.Context,
	g generation,
	filter ChunkFilter,
	query []float32,
) ([]vectorMatch, error) {
	var prose vectorHeap
	proseLimit, _ := candidateLimits(filter.Blocks)
	minScore := semanticMinScore(g.cfg.Embeddings.OrEmpty().MinScore)
	var dimensionErr error
	err := s.store.ScanVectors(ctx, filter, g.fingerprint, func(row VectorChunk) error {
		if !row.Chunk.Kind.IsProse() {
			return ctx.Err()
		}
		if len(row.Vector) != len(query) {
			dimensionErr = fmt.Errorf(
				"query vector has %d dimensions, indexed vector has %d",
				len(query),
				len(row.Vector),
			)
			return dimensionErr
		}
		if utf8.RuneCountInString(strings.TrimSpace(row.Chunk.Text)) < minSemanticRunes {
			return ctx.Err()
		}
		value := vectorMatch{
			chunk: row.Chunk,
			score: cosine(query, row.Vector),
		}
		if math.IsNaN(value.score) || math.IsInf(value.score, 0) {
			return fmt.Errorf("non-finite cosine score for chunk %d", row.Chunk.ID)
		}
		// Weak cosine similarity is semantic noise and must not contribute to fusion.
		if value.score < minScore {
			return ctx.Err()
		}
		prose.keep(value, proseLimit)
		return ctx.Err()
	})
	if err != nil {
		// A failed scan cannot contribute a partial semantic ranking.
		if ctx.Err() == nil && g.ctx.Err() == nil {
			if dimensionErr != nil {
				s.recordProvider(ctx, g, true, err)
			} else {
				s.recordStorage(ctx, err)
			}
		}
		return nil, err
	}
	slices.SortFunc(prose, compareVector)
	return prose, nil
}
