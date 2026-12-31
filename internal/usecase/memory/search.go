package memory

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/controller/web"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Operator search and find limits bound local and ranked responses.
const (
	defaultSearchLimit = 20
	maximumSearchLimit = 50
	findLimit          = 200
	queryDeadline      = 5 * time.Second
	day                = 24 * time.Hour
	week               = 7 * day
	month              = 30 * day
	periodAll          = "all"
	periodDay          = "1d"
	periodWeek         = "7d"
	periodMonth        = "30d"
)

// searchPool holds raw ranked or literal candidates and the mode that produced them.
type searchPool struct {
	matches    []rankedMatch        // Matching passages before the final presentation cap.
	mode       memory.RetrievalMode // Actual retrieval method.
	diagnostic error                // Recoverable loss of a configured stage.
}

// SearchHistory searches eligible durable history or the derived ranked index without reranking.
func (s *Service) SearchHistory(ctx context.Context, req web.SearchRequest) (web.SearchResponse, error) {
	g := s.snapshot()
	if !g.cfg.Enabled {
		return web.SearchResponse{}, memory.ErrMemoryDisabled
	}
	if strings.TrimSpace(req.Query) == "" {
		return web.SearchResponse{}, memory.ErrInvalidQuery
	}
	limit, err := requestLimit(req.Limit, defaultSearchLimit, maximumSearchLimit)
	if err != nil {
		return web.SearchResponse{}, err
	}
	ctx, cancel := generationContext(ctx, g)
	defer cancel()
	eligible, chunks, err := s.webSelection(ctx, req)
	if err != nil {
		return web.SearchResponse{}, err
	}
	var pool searchPool
	if req.Exact {
		pool, err = s.literalPool(ctx, req.Query, eligible.Conversations, chunks, limit)
	} else {
		pool, err = s.rankedPool(ctx, g, req.Query, eligible.Conversations, chunks, limit)
	}
	if err != nil {
		return web.SearchResponse{}, err
	}
	matches := pool.matches
	if pool.mode != memory.ModeExact {
		matches = balancedMatches(matches, chunks.Blocks, limit)
	}
	out := web.SearchResponse{
		Mode:                    pool.mode,
		DegradedReason:          errorText(pool.diagnostic),
		ExcludedProjectsOmitted: eligible.ExcludedProjectsOmitted,
		Hits:                    make([]web.SearchHit, 0, len(matches)),
	}
	conversations := conversationMap(eligible.Conversations)
	for i := range matches {
		match := &matches[i]
		out.Hits = append(
			out.Hits,
			webHit(match, req.Query, conversations[match.chunk.ConversationKey], eligible.Roots[match.chunk.RootID]),
		)
	}
	if pool.mode != memory.ModeExact {
		if snippetErr := s.completeWebSnippets(ctx, req.Query, matches, out.Hits); snippetErr != nil {
			return web.SearchResponse{}, snippetErr
		}
	}
	if canceled := firstError(ctx.Err(), g.ctx.Err()); canceled != nil {
		return web.SearchResponse{}, canceled
	}
	return out, nil
}

// webSelection validates public filters and resolves authoritative search candidates.
func (s *Service) webSelection(
	ctx context.Context,
	req web.SearchRequest,
) (EligibleConversations, ChunkFilter, error) {
	filter, err := webFilter(req)
	if err != nil {
		return EligibleConversations{}, ChunkFilter{}, err
	}
	if targetErr := s.resolveWebSession(ctx, req, &filter); targetErr != nil {
		return EligibleConversations{}, ChunkFilter{}, targetErr
	}
	blocks, err := memory.ParseSearchBlockSet(req.BlockKinds)
	if err != nil {
		return EligibleConversations{}, ChunkFilter{}, err
	}
	since, err := searchPeriod(req.Period)
	if err != nil {
		return EligibleConversations{}, ChunkFilter{}, err
	}
	eligible, err := s.history.ResolveEligibleConversations(ctx, filter)
	return eligible, chunkFilter(eligible.Conversations, blocks, since, mo.None[time.Time]()), err
}

// resolveWebSession verifies a delegated current-chat locator against its durable root.
func (s *Service) resolveWebSession(ctx context.Context, req web.SearchRequest, filter *HistoryFilter) error {
	if req.Scope != memory.ScopeCurrent || req.SessionID.IsNone() {
		return nil
	}
	identity, err := s.history.ResolveConversationIdentity(ctx, req.SessionID.OrEmpty())
	if err != nil {
		return err
	}
	conversation, found := identity.Get()
	if !found || conversation.ParentID.IsNone() || (filter.RootID != "" && filter.RootID != conversation.RootID) {
		return memory.ErrTargetNotFound
	}
	filter.RootID = conversation.RootID
	return nil
}

// webFilter maps operator scope to the durable eligibility query.
func webFilter(req web.SearchRequest) (HistoryFilter, error) {
	filter := HistoryFilter{
		Scope:            req.Scope,
		RootID:           req.TaskID.OrEmpty(),
		ProjectKey:       req.ProjectKey.OrEmpty(),
		GroupFilter:      req.GroupFilter,
		ConversationKey:  mo.None[string](),
		IncludeArchived:  req.IncludeArchived.OrElse(true),
		IncludeDelegated: req.IncludeSubagents.OrElse(true),
	}
	if req.GroupFilter.Active() && req.Scope != memory.ScopeAll {
		return filter, memory.ErrInvalidQuery
	}
	switch req.Scope {
	case memory.ScopeCurrent:
		filter.ConversationKey = req.SessionID
		if req.SessionID.IsSome() {
			filter.IncludeDelegated = true
		}
		if filter.RootID == "" && req.SessionID.IsNone() {
			return filter, memory.ErrInvalidQuery
		}
	case memory.ScopeWorkspace:
		if filter.ProjectKey == "" {
			return filter, memory.ErrInvalidQuery
		}
	case memory.ScopeAll:
	case memory.ScopeNone:
		return filter, memory.ErrInvalidQuery
	default:
		return filter, memory.ErrInvalidQuery
	}
	return filter, nil
}

// searchPeriod converts the supported rolling date filters to inclusive lower bounds.
func searchPeriod(value string) (mo.Option[time.Time], error) {
	switch value {
	case "", periodAll:
		return mo.None[time.Time](), nil
	case periodDay:
		return mo.Some(time.Now().Add(-day)), nil
	case periodWeek:
		return mo.Some(time.Now().Add(-week)), nil
	case periodMonth:
		return mo.Some(time.Now().Add(-month)), nil
	default:
		return mo.None[time.Time](), memory.ErrInvalidQuery
	}
}

// blockFilter defaults an omitted content filter and rejects unsupported categories.
func blockFilter(filter memory.BlockFilter) (memory.BlockFilter, error) {
	if filter == "" {
		return memory.BlockFilterAll, nil
	}
	return memory.ParseBlockFilter(string(filter))
}

// requestLimit applies the public operation's bounds without silently changing a requested value.
func requestLimit(value, defaultValue, maxValue int) (int, error) {
	if value == 0 {
		return defaultValue, nil
	}
	if value < 0 || value > maxValue {
		return 0, memory.ErrInvalidQuery
	}
	return value, nil
}

// chunkFilter scopes derived retrieval to authoritative conversation keys and passage dates.
func chunkFilter(
	conversations []Conversation,
	blocks memory.BlockSet,
	since, until mo.Option[time.Time],
) ChunkFilter {
	keys := make([]string, 0, len(conversations))
	for _, c := range conversations {
		keys = append(keys, c.Key)
	}
	return ChunkFilter{
		ConversationKeys: keys,
		Blocks:           blocks,
		Since:            since,
		Until:            until,
	}
}

// conversationMap provides the authoritative presentation identity for each indexed passage.
func conversationMap(conversations []Conversation) map[string]Conversation {
	out := make(map[string]Conversation, len(conversations))
	for _, c := range conversations {
		out[c.Key] = c
	}
	return out
}

// rankedPool retrieves lexical and vector candidates and degrades when either stage fails.
func (s *Service) rankedPool(
	ctx context.Context,
	g generation,
	query string,
	conversations []Conversation,
	filter ChunkFilter,
	limit int,
) (searchPool, error) {
	mode := retrievalMode(g, nil)
	if g.fingerprint != "" && !filter.Blocks.HasProse() {
		mode = memory.ModeFullText
	}
	if len(conversations) == 0 {
		return searchPool{
			matches:    nil,
			mode:       mode,
			diagnostic: nil,
		}, nil
	}
	terms := queryTerms(query)
	var lexical []LexicalMatch
	var vector []vectorMatch
	var degraded error
	if len(terms) != 0 {
		prose, tool := candidateLimits(filter.Blocks)
		rows, err := s.store.SearchFTS(ctx, FTSQuery{
			Filter:     filter,
			Terms:      terms,
			ProseLimit: prose,
			ToolLimit:  tool,
		})
		if err != nil {
			if ctx.Err() == nil && g.ctx.Err() == nil {
				s.recordStorage(ctx, err)
			}
			degraded = err
		} else {
			lexical = rows
		}
	}
	if g.fingerprint != "" && filter.Blocks.HasProse() {
		vector, mode, degraded = s.semanticStage(ctx, g, query, filter, mode, degraded)
	}
	if err := ctx.Err(); err != nil {
		return searchPool{}, err
	}
	if len(terms) == 0 && mode != memory.ModeHybrid {
		pool, err := s.literalPool(ctx, query, conversations, filter, limit)
		if degraded != nil {
			pool.mode, pool.diagnostic = mode, degraded
		}
		return pool, err
	}
	return searchPool{
		matches:    mergeRanks(lexical, vector, len(terms)),
		mode:       mode,
		diagnostic: degraded,
	}, nil
}

// semanticStage embeds the query and scans eligible prose vectors, degrading cleanly on error.
func (s *Service) semanticStage(
	ctx context.Context,
	g generation,
	query string,
	filter ChunkFilter,
	mode memory.RetrievalMode,
	degraded error,
) ([]vectorMatch, memory.RetrievalMode, error) {
	queryVector, err := s.queryVector(ctx, g, query)
	if err == nil {
		var vector []vectorMatch
		vector, err = s.vectorCandidates(ctx, g, filter, queryVector)
		if err == nil {
			return vector, mode, degraded
		}
	}
	return nil, memory.ModeFullTextFallback, firstError(degraded, err)
}

// queryVector embeds an interactive query once under the caller's generation-bound context and deadline.
func (s *Service) queryVector(ctx context.Context, g generation, query string) ([]float32, error) {
	if s.embedder == nil {
		return nil, errors.New("embedding provider unavailable")
	}
	provider := g.cfg.Embeddings.OrEmpty()
	provider.Timeout = min(positiveTimeout(provider.Timeout, documentTimeout), queryDeadline)
	call, stop := context.WithTimeout(ctx, provider.Timeout)
	defer stop()
	records, err := s.embedder.Embed(call, EmbedRequest{
		Provider: provider,
		Texts:    []string{sanitize(provider.QueryPrefix + sanitize(query))},
	})
	var vector []float32
	if err == nil {
		if len(records) != 1 || len(records[0]) == 0 {
			err = fmt.Errorf("expected one non-empty query embedding, got %d", len(records))
		} else {
			vector = records[0]
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	s.recordProvider(ctx, g, true, err)
	return vector, err
}

// literalPool stops after collecting enough verified matches from recency-ordered conversations.
func (s *Service) literalPool(
	ctx context.Context,
	query string,
	conversations []Conversation,
	filter ChunkFilter,
	limit int,
) (searchPool, error) {
	out := searchPool{
		matches:    nil,
		mode:       memory.ModeExact,
		diagnostic: nil,
	}
	needle := foldText(query)
	for _, candidate := range conversations {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		history, err := s.readHistory(ctx, candidate, Watermark{}, true)
		if err != nil {
			return out, err
		}
		for _, turn := range history.turns {
			for _, block := range turn.blocks {
				if !filter.Blocks.Matches(block.kind) ||
					(filter.Since.IsSome() && block.stamp.Before(filter.Since.OrEmpty())) ||
					(filter.Until.IsSome() && block.stamp.After(filter.Until.OrEmpty())) {
					continue
				}
				if !containsFolded(block.text, needle) {
					continue
				}
				chunk := Chunk{
					ID:              0,
					ConversationKey: candidate.Key,
					RootID:          candidate.RootID,
					ProjectKey:      candidate.ProjectKey,
					Turn:            turn.number,
					Index:           0,
					AnchorCursor:    block.cursor,
					AnchorSlot:      block.slot,
					Kind:            block.kind,
					CreatedAt:       block.stamp,
					Text:            block.text,
					ContentHash:     "",
				}
				out.matches = append(out.matches, rankedMatch{
					chunk:   chunk,
					score:   0,
					best:    0,
					lexical: true,
					vector:  false,
				})
				if len(out.matches) >= limit {
					return out, nil
				}
			}
		}
	}
	return out, nil
}

// webHit maps a candidate to a stable timeline jump with truthful highlighting and provenance.
func webHit(match *rankedMatch, query string, c Conversation, root RootEligibility) web.SearchHit {
	chunk := &match.chunk
	snippet, ranges := literalSnippet(chunk.Text, query)
	if len(ranges) == 0 {
		const unmatchedSnippetLimit = 240
		snippet = unmatchedSnippet(chunk, unmatchedSnippetLimit)
	}
	session := mo.TupleToOption(c.Key, c.ParentID.IsSome())
	id := chunk.ConversationKey + ":" + strconv.FormatInt(
		chunk.AnchorCursor,
		10,
	) + ":" + strconv.Itoa(
		chunk.AnchorSlot,
	) + ":" + string(
		chunk.Kind,
	)
	return web.SearchHit{
		MemoryRef:    memory.EncodeRef(c.Key, c.ParentID.IsSome()),
		ID:           id,
		TaskID:       chunk.RootID,
		SessionID:    session,
		Title:        root.Title,
		ProjectKey:   root.ProjectKey,
		ProjectName:  root.ProjectName,
		Role:         c.Role,
		Archived:     root.Archived,
		BlockKind:    chunk.Kind,
		TurnOrdinal:  chunk.Turn,
		AnchorCursor: chunk.AnchorCursor,
		AnchorSlot:   chunk.AnchorSlot,
		CreatedAt:    chunk.CreatedAt,
		Snippet:      snippet,
		MatchRanges:  ranges,
		SemanticOnly: match.vector && !match.lexical && len(ranges) == 0,
	}
}

// FindInConversation searches visible durable entries even when global memory is disabled or excluded.
func (s *Service) FindInConversation(ctx context.Context, req web.FindRequest) (web.FindResponse, error) {
	if req.TaskID.IsSome() == req.SessionID.IsSome() || strings.TrimSpace(req.Query) == "" || req.Offset < 0 {
		return web.FindResponse{}, memory.ErrInvalidQuery
	}
	limit, err := requestLimit(req.Limit, findLimit, findLimit)
	if err != nil {
		return web.FindResponse{}, err
	}
	id := req.TaskID.OrElse(req.SessionID.OrEmpty())
	identity, err := s.history.ResolveConversationIdentity(ctx, id)
	if err != nil {
		return web.FindResponse{}, err
	}
	c, ok := identity.Get()
	if !ok || c.ParentID.IsSome() != req.SessionID.IsSome() {
		return web.FindResponse{}, memory.ErrTargetNotFound
	}
	history, err := s.readHistory(ctx, c, Watermark{}, false)
	if err != nil {
		return web.FindResponse{}, err
	}
	return findMatches(history.turns, req.Query, req.Offset, limit), nil
}

// findMatches counts rendered entries rather than separate blocks or occurrences.
func findMatches(turns []historyTurn, query string, offset, limit int) web.FindResponse {
	out := web.FindResponse{
		TotalEntries: 0,
		HasMore:      false,
		Matches:      make([]web.FindMatch, 0, limit),
	}
	needle := foldText(query)
	seen := make(map[blockKey]bool)
	for _, entry := range orderedFindBlocks(turns) {
		block := entry.block
		key := blockKey{
			conversation: "",
			cursor:       block.cursor,
			slot:         block.slot,
			kind:         "",
		}
		if seen[key] || !containsFolded(block.text, needle) {
			continue
		}
		seen[key] = true
		out.TotalEntries++
		if out.TotalEntries > offset && len(out.Matches) < limit {
			snippet, ranges := literalSnippet(block.text, query)
			out.Matches = append(out.Matches, web.FindMatch{
				AnchorCursor: block.cursor,
				AnchorSlot:   block.slot,
				TurnOrdinal:  entry.turn,
				BlockKind:    block.kind,
				CreatedAt:    block.stamp,
				Snippet:      snippet,
				MatchRanges:  ranges,
			})
		}
	}
	out.HasMore = out.TotalEntries-offset > len(out.Matches)
	return out
}

// clip bounds source text without breaking UTF-8.
func clip(text string, limit int) string {
	for i := range text {
		if limit == 0 {
			return text[:i]
		}
		limit--
	}
	return text
}
