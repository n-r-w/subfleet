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
const stopWords = " a am an and are as at be been being but by could did do does for from had has have he her here " +
	"him his how if in into is it its just me my no not of on or our she should so such than that the their them " +
	"then there these they this those to too very was we were what when where which who why will with would you your " +
	"и в во на не но за к ко с со у о об по от до для из как что это я мы он она они ты вы при же или " +
	"без если уже все всё так еще ещё бы ли то тут там вот где когда чтобы того этого этой этот эта эти " +
	"его ее её их наш ваш меня мне него нее неё них был была было были быть есть нет да под над про через " +
	"между после перед только даже очень можно нужно "

// isTermCore reports whether r is a lexical character that can start, continue, or end a query term.
func isTermCore(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// isTermJoiner reports whether r links compound identifier segments when flanked by lexical characters.
func isTermJoiner(r rune) bool {
	return r == '_' || r == '-' || r == '.'
}

// splitQueryTokens extracts lowercase terms while keeping internal compound identifier separators intact.
func splitQueryTokens(query string) []string {
	runes := []rune(strings.ToLower(query))
	var tokens []string
	for i := 0; i < len(runes); {
		if !isTermCore(runes[i]) {
			i++
			continue
		}
		start := i
		i++
		for i < len(runes) {
			if isTermCore(runes[i]) {
				i++
				continue
			}
			if isTermJoiner(runes[i]) && i+1 < len(runes) && isTermCore(runes[i+1]) {
				i += 2
				continue
			}
			break
		}
		tokens = append(tokens, string(runes[start:i]))
	}
	return tokens
}

// hasQueryTerms detects lexical input without allocating the ranked query's tokens.
func hasQueryTerms(query string) bool { return strings.ContainsFunc(query, isTermCore) }

// queryTerms extracts distinct candidate words, preserving all tokens for a stopword-only query.
func queryTerms(query string) []string {
	raw := splitQueryTokens(query)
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

// candidateLimits splits pools when mixing conversation prose with auxiliary blocks, otherwise uses the full pool.
func candidateLimits(filter memory.BlockSet) (prose, tools int) {
	if filter.SplitsPools() {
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

// balancedMatches reserves prose slots when mixed results have limit > 1 without underfilling.
func balancedMatches(items []rankedMatch, filter memory.BlockSet, limit int) []rankedMatch {
	indices := balancedMatchIndices(items, filter, limit, limit)
	out := make([]rankedMatch, len(indices))
	for i, index := range indices {
		out[i] = items[index]
	}
	return out
}

// balancedMatchIndices selects an ordered window that reserves up to half of the result page for available prose.
func balancedMatchIndices(items []rankedMatch, filter memory.BlockSet, limit, window int) []int {
	window = min(window, len(items))
	const proseShare = 2
	var neededProse int
	if filter.SplitsPools() && limit >= proseShare && window < len(items) {
		for i := range items {
			if items[i].chunk.Kind.IsProse() {
				neededProse++
				if neededProse == limit/proseShare {
					break
				}
			}
		}
	}
	indices := make([]int, 0, window)
	for i := range items {
		if len(indices) == window {
			break
		}
		if items[i].chunk.Kind.IsProse() {
			neededProse = max(0, neededProse-1)
		} else if len(indices)+neededProse >= window {
			continue
		}
		indices = append(indices, i)
	}
	return indices
}
