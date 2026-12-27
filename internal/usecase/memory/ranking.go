package memory

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Ranking constants control independently bounded candidate pools and reciprocal-rank fusion.
const (
	proseCandidates     = 40
	toolCandidates      = 20
	totalCandidates     = 60
	rankOffset          = 60
	lexicalWeight       = 0.65
	singleTermWeight    = 0.25
	minMultiTermMatches = 2
)

// stopWords drops high-frequency query noise in English and Russian.
const stopWords = " a an and are as at be by for from in is it of on or that the this to was were with you your " +
	"и в во на не но за к ко с со у о об по от до для из как что это я мы он она они ты вы при же или "

// queryTerms extracts distinct candidate words, preserving all tokens for a stopword-only query.
func queryTerms(query string) []string {
	raw := strings.FieldsFunc(
		strings.ToLower(query),
		func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) },
	)
	seen := make(map[string]bool, len(raw))
	var all, filtered []string
	for _, word := range raw {
		if seen[word] {
			continue
		}
		seen[word] = true
		all = append(all, word)
		if !strings.Contains(stopWords, " "+word+" ") {
			filtered = append(filtered, word)
		}
	}
	if len(filtered) != 0 {
		return filtered
	}
	return all
}

// candidateLimits gives explicitly filtered searches the entire pool.
func candidateLimits(filter memory.BlockFilter) (prose, tools int) {
	if filter == memory.BlockFilterAll {
		return proseCandidates, toolCandidates
	}
	return totalCandidates, 0
}

// blockKey identifies overlapping passages of one logical rendered block.
type blockKey struct {
	conversation string           // Owning conversation.
	cursor       int64            // Rendered cursor.
	slot         int              // Rendered slot.
	kind         memory.BlockKind // Logical category at that anchor.
}

// keyForBlock projects a stored passage to its deduplication key.
func keyForBlock(chunk *Chunk) blockKey {
	return blockKey{
		conversation: chunk.ConversationKey,
		cursor:       chunk.AnchorCursor,
		slot:         chunk.AnchorSlot,
		kind:         chunk.Kind,
	}
}

// rankedMatch tracks provenance independently of literal highlighting.
type rankedMatch struct {
	chunk   Chunk   // Best contributing excerpt.
	score   float64 // Combined reciprocal rank.
	best    float64 // Strongest single contribution, selecting the excerpt.
	lexical bool    // Whether a lexical stage retrieved this block.
	vector  bool    // Whether a vector stage retrieved this block.
}

// mergeRanks fuses the strongest passage per stage without counting overlapping chunks twice.
func mergeRanks(lexical []LexicalMatch, vectors []vectorMatch, termCount int) []rankedMatch {
	fused := make(map[blockKey]rankedMatch)
	for i := range vectors {
		candidate := &vectors[i]
		key := keyForBlock(&candidate.chunk)
		if fused[key].vector {
			continue
		}
		score := 1 / float64(rankOffset+i+1)
		fused[key] = rankedMatch{
			chunk:   candidate.chunk,
			score:   score,
			best:    score,
			lexical: false,
			vector:  true,
		}
	}
	lexicalScores := make(map[blockKey]float64)
	hybrid := len(vectors) > 0
	for i := range lexical {
		candidate := &lexical[i]
		key := keyForBlock(&candidate.Chunk)
		item := fused[key]
		incidental := hybrid && termCount > 1 && candidate.MatchedTerms < minMultiTermMatches
		// In hybrid mode, preserve lexical provenance without letting an incidental single-term hit boost a vector rank.
		if incidental && item.vector {
			item.lexical = true
			fused[key] = item
			continue
		}
		weight := 1.0
		if hybrid {
			weight = lexicalWeight
			if incidental {
				weight = singleTermWeight
			}
		}
		score := weight / float64(rankOffset+i+1)
		previous := lexicalScores[key]
		if score <= previous {
			continue
		}
		lexicalScores[key] = score
		if score > item.best {
			item.chunk, item.best = candidate.Chunk, score
		}
		item.lexical = true
		item.score += score - previous
		fused[key] = item
	}
	out := make([]rankedMatch, 0, len(fused))
	for key := range fused {
		out = append(out, fused[key])
	}
	slices.SortFunc(out, func(a, b rankedMatch) int {
		return cmp.Or(
			cmp.Compare(b.score, a.score),
			cmp.Compare(a.chunk.ID, b.chunk.ID),
			cmp.Compare(
				a.chunk.ConversationKey,
				b.chunk.ConversationKey,
			),
			cmp.Compare(a.chunk.AnchorCursor, b.chunk.AnchorCursor),
		)
	})
	return out
}

// isProseKind reports whether kind represents authored conversation prose rather than tool traffic.
func isProseKind(kind memory.BlockKind) bool {
	switch kind {
	case memory.BlockUser, memory.BlockAssistant, memory.BlockThinking, memory.BlockOutcome:
		return true
	case memory.BlockToolCall, memory.BlockToolOutput:
		return false
	default:
		return false
	}
}

// balancedMatches reserves prose slots when unfiltered results have limit > 1 without underfilling.
func balancedMatches(items []rankedMatch, filter memory.BlockFilter, limit int) []rankedMatch {
	if filter != memory.BlockFilterAll || limit <= 1 || len(items) == 0 {
		return items[:min(len(items), limit)]
	}
	var prose int
	for i := range items {
		if isProseKind(items[i].chunk.Kind) {
			prose++
		}
	}
	if prose == 0 {
		return items[:min(len(items), limit)]
	}
	const proseShare = 2
	needProse := min(prose, limit/proseShare)
	out := make([]rankedMatch, 0, min(len(items), limit))
	takenProse := 0
	for i := range items {
		item := &items[i]
		if isProseKind(item.chunk.Kind) {
			takenProse++
			out = append(out, *item)
		} else if len(out)+max(0, needProse-takenProse) < limit {
			// Admit non-prose hits only while remaining slots still cover up to half the limit in available prose.
			out = append(out, *item)
		}
		if len(out) == limit {
			break
		}
	}
	return out
}
