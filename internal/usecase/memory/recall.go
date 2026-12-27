package memory

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Recall bounds agent results, neighbor excerpts, and the optional reranker work.
const (
	defaultRecallLimit  = 8
	maxRecallLimit      = 20
	rerankLimit         = 25
	rerankTimeout       = 15 * time.Second
	onelineLimit        = 160
	recallSnippetLimit  = 640
	contextExcerptLimit = 480
)

// Recall retrieves authorized ranked passages and optionally rescores them with the configured provider.
func (s *Service) Recall(
	ctx context.Context,
	caller mcp.CallerContext,
	req mcp.RecallRequest,
) (mcp.RecallResponse, error) {
	g := s.snapshot()
	if err := authorizeAgent(g, caller); err != nil {
		return mcp.RecallResponse{}, err
	}
	scope, err := agentScope(caller, req.Scope)
	if err != nil {
		return mcp.RecallResponse{}, err
	}
	limit, err := requestLimit(req.Limit, defaultRecallLimit, maxRecallLimit)
	if err != nil || strings.TrimSpace(req.Query) == "" || invalidDates(req.Since, req.Until) {
		return mcp.RecallResponse{}, memory.ErrInvalidQuery
	}
	blocks, err := blockFilter(req.BlockType)
	if err != nil {
		return mcp.RecallResponse{}, err
	}
	ctx, cancel := generationContext(ctx, g)
	defer cancel()
	eligible, err := s.history.ResolveEligibleConversations(ctx, HistoryFilter{
		Scope:            scope,
		RootID:           caller.RootID,
		ProjectKey:       caller.RootProjectKey,
		ConversationKey:  mo.None[string](),
		IncludeArchived:  true,
		IncludeDelegated: true,
	})
	if err != nil {
		return mcp.RecallResponse{}, err
	}
	if role, ok := req.Role.Get(); ok {
		eligible.Conversations = slices.DeleteFunc(
			eligible.Conversations,
			func(c Conversation) bool { return c.Role.OrEmpty() != role },
		)
	}
	filter := chunkFilter(eligible.Conversations, blocks, req.Since, req.Until)
	pool, err := s.rankedPool(ctx, g, req.Query, eligible.Conversations, filter, limit+1)
	if err != nil {
		return mcp.RecallResponse{}, err
	}
	matches := pool.matches
	if g.cfg.Reranker.IsSome() && s.reranker != nil && len(matches) != 0 {
		matches = s.rerank(ctx, g, req.Query, matches)
	}
	return s.formatCurrentRecall(ctx, g, req, eligible, matches, blocks, pool.mode, limit)
}

// formatCurrentRecall keeps provider fallback, but discards a result invalidated by exclusion.
func (s *Service) formatCurrentRecall(
	ctx context.Context, g generation, req mcp.RecallRequest, eligible EligibleConversations,
	matches []rankedMatch, blocks memory.BlockFilter, mode memory.RetrievalMode, limit int,
) (mcp.RecallResponse, error) {
	if canceled := firstError(ctx.Err(), g.ctx.Err()); canceled != nil {
		return mcp.RecallResponse{}, canceled
	}
	total := len(matches)
	if mode != memory.ModeExact {
		matches = balancedMatches(matches, blocks, limit)
	} else {
		matches = matches[:min(limit, len(matches))]
	}
	out := mcp.RecallResponse{
		Mode:    mode,
		Total:   total,
		HasMore: total > len(matches),
		Hits:    make([]mcp.RecallHit, 0, len(matches)),
	}
	out, err := s.formatRecall(ctx, req, eligible, matches, out)
	if canceled := firstError(ctx.Err(), g.ctx.Err()); canceled != nil {
		return mcp.RecallResponse{}, canceled
	}
	return out, err
}

// formatRecall maps durable turn ordinals and bounded exchange excerpts onto ranked passages.
func (s *Service) formatRecall(
	ctx context.Context,
	req mcp.RecallRequest,
	eligible EligibleConversations,
	matches []rankedMatch,
	out mcp.RecallResponse,
) (mcp.RecallResponse, error) {
	conversations := conversationMap(eligible.Conversations)
	histories := make(map[string][]historyTurn)
	for i := range matches {
		chunk := &matches[i].chunk
		c, found := conversations[chunk.ConversationKey]
		if !found {
			continue
		}
		root := eligible.Roots[c.RootID]
		turns, loaded := histories[c.Key]
		if !loaded {
			history, err := s.readHistory(ctx, c, Watermark{}, true)
			if err != nil {
				return out, err
			}
			turns = readableTurns(history.turns)
			histories[c.Key] = turns
		}
		index, hasTurn := slices.BinarySearchFunc(
			turns,
			chunk.Turn,
			func(t historyTurn, n int64) int { return cmp.Compare(t.number, n) },
		)
		if !hasTurn {
			continue
		}
		snippet, ranges := literalSnippet(chunk.Text, req.Query)
		if len(ranges) == 0 {
			snippet = clip(chunk.Text, recallSnippetLimit)
		}
		item := mcp.RecallHit{
			TargetID:      encodeRef(c.Key, c.ParentID.IsSome()),
			Title:         sanitize(root.Title),
			Role:          c.Role,
			Archived:      root.Archived,
			BlockType:     chunk.Kind,
			Turn:          int64(index + 1),
			Timestamp:     chunk.CreatedAt,
			Snippet:       snippet,
			ContextBefore: mo.None[string](),
			ContextAfter:  mo.None[string](),
		}
		if req.Oneline {
			item.Snippet = clip(strings.Join(strings.Fields(snippet), " "), onelineLimit)
		} else {
			if index > 0 {
				item.ContextBefore = mo.EmptyableToOption(turnExcerpt(turns[index-1], contextExcerptLimit))
			}
			if index+1 < len(turns) {
				item.ContextAfter = mo.EmptyableToOption(turnExcerpt(turns[index+1], contextExcerptLimit))
			}
		}
		out.Hits = append(out.Hits, item)
	}
	return out, nil
}

// rerank verifies every distinct root again before admitting sanitized passages to the provider.
func (s *Service) rerank(ctx context.Context, g generation, query string, matches []rankedMatch) []rankedMatch {
	top := matches[:min(len(matches), rerankLimit)]
	provider := g.cfg.Reranker.OrEmpty()
	provider.Timeout = positiveTimeout(provider.Timeout, rerankTimeout)
	req := RerankRequest{
		Provider: provider,
		Query:    sanitize(query),
		Passages: make([]string, 0, len(top)),
	}
	checked := make(map[string]bool)
	ctx, cancel := generationContext(ctx, g)
	defer cancel()
	for i := range top {
		match := &top[i]
		id := match.chunk.RootID
		if !checked[id] {
			if err := s.checkRoot(ctx, g, id); err != nil {
				return matches
			}
			checked[id] = true
		}
		req.Passages = append(req.Passages, sanitize(match.chunk.Text))
	}
	if ctx.Err() != nil {
		return matches
	}
	call, stop := context.WithTimeout(ctx, provider.Timeout)
	defer stop()
	scores, err := s.reranker.Rerank(call, req)
	var ordered []rankedMatch
	if err == nil {
		ordered, err = applyScores(matches, scores, len(top))
	}
	s.recordProvider(ctx, g, false, err)
	if err != nil || ctx.Err() != nil {
		return matches
	}
	return ordered
}

// applyScores validates index provenance before applying finite relevance scores.
func applyScores(matches []rankedMatch, scores []RerankScore, top int) ([]rankedMatch, error) {
	seen := make(map[int]bool, len(scores))
	for _, score := range scores {
		if score.Index < 0 || score.Index >= top || seen[score.Index] {
			return nil, invalidRerankIndex(score.Index)
		}
		if math.IsInf(score.Score, 0) || math.IsNaN(score.Score) {
			return nil, fmt.Errorf("non-finite reranker score for index %d", score.Index)
		}
		seen[score.Index] = true
	}
	scores = slices.Clone(scores)
	slices.SortStableFunc(scores, func(a, b RerankScore) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Index, b.Index))
	})
	out := make([]rankedMatch, 0, len(matches))
	for _, score := range scores {
		out = append(out, matches[score.Index])
	}
	for i := range matches {
		if !seen[i] {
			out = append(out, matches[i])
		}
	}
	return out, nil
}

// turnExcerpt limits neighboring text to the first pieces of an exchange.
func turnExcerpt(turn historyTurn, limit int) string {
	text := make([]string, 0, len(turn.blocks))
	for _, block := range turn.blocks {
		text = append(text, clip(block.text, limit))
	}
	return clip(joinText(text...), limit)
}
