package memory

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Recall bounds agent excerpts and the optional reranker work.
const (
	rerankMinCandidates = 15
	rerankMaxCandidates = 20
	rerankLimitFactor   = 2
	rerankTimeout       = 15 * time.Second
	recallSnippetLimit  = 500
)

// Recall query hints describe conflicting selectors using only caller-visible arguments.
const (
	recallTargetScopeHint     = "Use either target_id or scope, not both."
	recallTargetSelectionHint = "Use target_id as the only location selector."
	recallTargetExcludeHint   = "Use either target_id or exclude_current, not both."
	recallCurrentExcludeHint  = "For exclude_current, choose a scope wider than current."
)

// rerankCandidateLimit scales reranker work with the requested result count while staying bounded.
func rerankCandidateLimit(limit int) int {
	return min(max(limit*rerankLimitFactor, rerankMinCandidates), rerankMaxCandidates)
}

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
	scope, err := recallScope(caller, req)
	if err != nil {
		return mcp.RecallResponse{}, err
	}
	limit, err := requestLimit(req.Limit, subfleetmcp.RecallDefaultLimit, subfleetmcp.RecallMaxLimit)
	if err != nil {
		return mcp.RecallResponse{}, err
	}
	if strings.TrimSpace(req.Query) == "" {
		return mcp.RecallResponse{}, memory.NewQueryError(blankQueryHint)
	}
	if invalidDates(req.Since, req.Until) {
		return mcp.RecallResponse{}, memory.NewQueryError(invertedDatesHint)
	}
	blocks, err := memory.ParseSearchBlockSet(req.BlockTypes)
	if err != nil {
		return mcp.RecallResponse{}, err
	}
	ctx, cancel := generationContext(ctx, g)
	defer cancel()
	eligible, err := s.recallEligible(ctx, g, caller, req, scope)
	if err != nil {
		return mcp.RecallResponse{}, err
	}
	// Keep the caller's checkout from the eligibility snapshot even when excluding its tree.
	callerRoot, listed := eligible.Roots[caller.RootID]
	checkout := mo.TupleToOption(callerRoot.CheckoutPath, listed)
	if req.ExcludeCurrent {
		delete(eligible.Roots, caller.RootID)
		eligible.Conversations = slices.DeleteFunc(eligible.Conversations, func(c Conversation) bool {
			return c.RootID == caller.RootID
		})
	}
	if subagent, ok := req.Subagent.Get(); ok {
		eligible.Conversations = slices.DeleteFunc(
			eligible.Conversations,
			func(c Conversation) bool { return !c.ParentID.IsSome() || c.Role.OrEmpty() != subagent },
		)
	}
	filter := chunkFilter(eligible.Conversations, blocks, req.Since, req.Until)
	rerankActive := g.cfg.Reranker.IsSome() && s.reranker != nil
	candidateLimit := limit + 1
	if rerankActive {
		candidateLimit = rerankCandidateLimit(limit)
	}
	pool, err := s.rankedPool(ctx, g, req.Query, eligible, filter, candidateLimit)
	if err != nil {
		return mcp.RecallResponse{}, err
	}
	matches := pool.matches
	if rerankActive {
		matches = s.rerank(ctx, g, req.Query, matches, blocks, limit)
	}
	return s.formatCurrentRecall(
		ctx,
		g,
		req.Query,
		caller.RootID,
		scope,
		checkout,
		eligible,
		matches,
		blocks,
		pool.mode,
		limit,
	)
}

// recallScope validates location selectors before resolving any durable conversation.
func recallScope(caller mcp.CallerContext, req mcp.RecallRequest) (memory.Scope, error) {
	if req.ExcludeCurrent && caller.MaxScope <= memory.ScopeCurrent {
		return memory.ScopeNone, memory.ErrScopeDenied
	}
	if req.TargetID.IsSome() {
		switch {
		case req.Scope.IsSome():
			if caller.MaxScope <= memory.ScopeCurrent {
				return memory.ScopeNone, memory.NewQueryError(recallTargetSelectionHint)
			}
			return memory.ScopeNone, memory.NewQueryError(recallTargetScopeHint)
		case req.ExcludeCurrent:
			return memory.ScopeNone, memory.NewQueryError(recallTargetExcludeHint)
		default:
			return memory.ScopeCurrent, nil
		}
	}
	scope, err := agentScope(caller, req.Scope)
	if err == nil && req.ExcludeCurrent && scope == memory.ScopeCurrent {
		return memory.ScopeNone, memory.NewQueryError(recallCurrentExcludeHint)
	}
	return scope, err
}

// recallEligible resolves the requested scope, user chat tree, or individual subagent.
func (s *Service) recallEligible(
	ctx context.Context, g generation, caller mcp.CallerContext, req mcp.RecallRequest, scope memory.Scope,
) (EligibleConversations, error) {
	filter := HistoryFilter{
		IncludeWatermarks: len(queryTerms(req.Query)) == 0,
		Scope:             scope,
		RootID:            caller.RootID,
		ProjectKey:        caller.RootProjectKey,
		GroupFilter:       projectgroup.Filter{},
		ConversationKey:   mo.None[string](),
		IncludeArchived:   true,
		IncludeDelegated:  true,
	}
	if target := req.TargetID; target.IsSome() {
		conversation, root, err := s.resolveTarget(ctx, g, caller, target)
		if err != nil {
			return EligibleConversations{}, err
		}
		if conversation.ParentID.IsSome() && !filter.IncludeWatermarks {
			return EligibleConversations{
				Watermarks:              nil,
				Conversations:           []Conversation{conversation},
				Roots:                   map[string]RootEligibility{root.RootID: root},
				ExcludedProjectsOmitted: false,
			}, nil
		}
		filter.RootID, filter.ProjectKey = root.RootID, root.ProjectKey
		if conversation.ParentID.IsSome() {
			filter.ConversationKey = mo.Some(conversation.Key)
		}
	}
	return s.history.ResolveEligibleConversations(ctx, filter)
}

// formatCurrentRecall keeps provider fallback, but discards a result invalidated by exclusion.
func (s *Service) formatCurrentRecall(
	ctx context.Context, g generation, query, callerRootID string, scope memory.Scope, checkout mo.Option[string],
	eligible EligibleConversations, matches []rankedMatch, blocks memory.BlockSet, mode memory.RetrievalMode, limit int,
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
		HasMore: total > len(matches),
		Hits:    make([]mcp.RecallHit, 0, len(matches)),
	}
	out, err := s.formatRecall(ctx, query, callerRootID, scope, checkout, eligible, matches, out)
	if canceled := firstError(ctx.Err(), g.ctx.Err()); canceled != nil {
		return mcp.RecallResponse{}, canceled
	}
	return out, err
}

// formatRecall maps ranked passages to durable turn ordinals and bounded excerpts.
func (s *Service) formatRecall(
	ctx context.Context,
	query, callerRootID string,
	scope memory.Scope,
	callerCheckout mo.Option[string],
	eligible EligibleConversations,
	matches []rankedMatch,
	out mcp.RecallResponse,
) (mcp.RecallResponse, error) {
	conversations := conversationMap(eligible.Conversations)
	histories := make(map[string][]historyTurn)
	checkout, checkoutKnown := callerCheckout.Get()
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
		// Only returned hits can require a separate caller checkout lookup.
		if !checkoutKnown && needsCallerCheckout(root, callerRootID) {
			var err error
			checkout, err = s.resolveCallerCheckout(ctx, callerRootID)
			if err != nil {
				return out, err
			}
			checkoutKnown = true
		}
		// Prefer a literal anywhere in this rendered block, never in another entry of the turn.
		text := chunk.Text
		for _, block := range turns[index].blocks {
			if block.cursor == chunk.AnchorCursor && block.slot == chunk.AnchorSlot && block.kind == chunk.Kind {
				text = block.text
				break
			}
		}
		snippet, ranges := literalSnippet(text, query)
		if len(ranges) == 0 {
			snippet = unmatchedSnippet(chunk, recallSnippetLimit)
		}
		out.Hits = append(out.Hits, mcp.RecallHit{
			Branch:        worktreeBranch(root),
			OtherWorktree: isOtherWorktree(root, checkout),

			TargetID:  memory.EncodeRef(c.Key, c.ParentID.IsSome()),
			Title:     sanitize(root.Title),
			Project:   projectForScope(scope, root.ProjectName),
			Subagent:  c.Role,
			Archived:  root.Archived,
			BlockType: chunk.Kind,
			Turn:      int64(index + 1),
			Timestamp: chunk.CreatedAt,
			Snippet:   clip(snippet, recallSnippetLimit),
		})
	}
	return out, nil
}

// rerank verifies every distinct root again before admitting sanitized, bounded passages to the provider.
func (s *Service) rerank(
	ctx context.Context,
	g generation,
	query string,
	matches []rankedMatch,
	blocks memory.BlockSet,
	limit int,
) []rankedMatch {
	if len(matches) == 0 {
		return matches
	}
	// Reserve space for prose before the provider cutoff can discard unscored matches.
	indices := balancedMatchIndices(matches, blocks, limit, rerankCandidateLimit(limit))
	provider := g.cfg.Reranker.OrEmpty()
	provider.Timeout = positiveTimeout(provider.Timeout, rerankTimeout)
	req := RerankRequest{
		Provider: provider,
		Query:    sanitize(query),
		Passages: make([]string, 0, len(indices)),
	}
	checked := make(map[string]bool)
	for _, index := range indices {
		match := &matches[index]
		id := match.chunk.RootID
		if !checked[id] {
			if err := s.checkRoot(ctx, g, id); err != nil {
				return matches
			}
			checked[id] = true
		}
		req.Passages = append(req.Passages, clip(sanitize(match.chunk.Text), passageCap))
	}
	if ctx.Err() != nil {
		return matches
	}
	call, stop := context.WithTimeout(ctx, provider.Timeout)
	defer stop()
	scores, err := s.reranker.Rerank(call, req)
	s.recordProvider(ctx, g, false, err)
	if err != nil || ctx.Err() != nil {
		return matches
	}
	return applyScores(matches, indices, scores, provider.MinScore)
}

// applyScores reorders matches using validated provider relevance scores and filters by minScore when configured.
func applyScores(
	matches []rankedMatch,
	indices []int,
	scores []RerankScore,
	minScore mo.Option[float64],
) []rankedMatch {
	scores = slices.Clone(scores)
	slices.SortStableFunc(scores, func(a, b RerankScore) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Index, b.Index))
	})
	floor, hasFloor := minScore.Get()
	seen := make([]bool, len(matches))
	out := make([]rankedMatch, 0, len(matches))
	for _, score := range scores {
		if score.Index < 0 || score.Index >= len(indices) {
			continue
		}
		index := indices[score.Index]
		if seen[index] {
			continue
		}
		seen[index] = true
		if hasFloor && score.Score < floor {
			continue
		}
		out = append(out, matches[index])
	}
	if hasFloor {
		// Unscored candidates have not met the configured relevance threshold.
		return out
	}
	for i := range matches {
		if !seen[i] {
			out = append(out, matches[i])
		}
	}
	return out
}
