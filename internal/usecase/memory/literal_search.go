package memory

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// literalPool combines committed passages with settled history not yet covered by the index.
func (s *Service) literalPool(
	ctx context.Context,
	g generation,
	query string,
	eligible EligibleConversations,
	filter ChunkFilter,
	limit int,
) (searchPool, error) {
	out := searchPool{
		matches:    nil,
		mode:       memory.ModeExact,
		diagnostic: nil,
	}
	needle := foldText(query)
	// A rebuild can hold the store lock even for StorageError. Never wait for it here.
	s.fenceMu.Lock()
	rebuilding := s.diagnostics.rebuilding
	s.fenceMu.Unlock()
	var positions map[string]Watermark
	if s.store != nil && !rebuilding && s.store.StorageError() == nil {
		rows, err := s.store.ListIndexedConversations(ctx)
		if err != nil {
			if canceled := firstError(ctx.Err(), g.ctx.Err()); canceled != nil {
				return out, canceled
			}
			s.recordStorage(ctx, err)
		} else {
			positions = indexedWatermarks(rows)
		}
	}
	tail, stale, err := s.literalTail(ctx, eligible, positions, filter, needle, limit)
	if err != nil || stale == nil {
		out.matches = tail
		return out, err
	}
	out.matches, err = s.indexedLiteral(ctx, eligible.Conversations, filter, query, needle, limit, tail, stale)
	if err == nil {
		return out, nil
	}
	if canceled := firstError(ctx.Err(), g.ctx.Err()); canceled != nil {
		return out, canceled
	}
	s.recordStorage(ctx, err)
	// Replay from scratch on index failure; partial answers cannot establish the cutoff.
	out.matches, _, err = s.literalTail(ctx, eligible, nil, filter, needle, limit)
	return out, err
}

// literalTail replays only uncovered suffixes. A nil stale map means no indexed rows are usable.
func (s *Service) literalTail(
	ctx context.Context,
	eligible EligibleConversations,
	positions map[string]Watermark,
	filter ChunkFilter,
	needle string,
	limit int,
) ([]rankedMatch, map[string]int64, error) {
	stale := make(map[string]int64)
	var matches []rankedMatch
	usable := false
	for _, c := range eligible.Conversations {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		after, indexed := positions[c.Key]
		durable, known := eligible.Watermarks[c.Key]
		switch {
		case after != (Watermark{}):
			usable = true
			if known && durable.SourceCursor <= after.SourceCursor && durable.EventSeq <= after.EventSeq {
				continue
			}
		case indexed:
			// Reset watermarks invalidate even rows beyond the current durable history.
			stale[c.Key] = 0
		case known && durable == (Watermark{}):
			continue
		}
		history, first, err := s.readSettledReplacement(ctx, c, after)
		if errors.Is(err, memory.ErrTargetNotFound) {
			stale[c.Key] = 0
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if after != (Watermark{}) && len(history.turns) > 0 {
			stale[c.Key] = first
		}
		matches = appendLiteralBlocks(matches, c, history.turns, filter, needle, limit)
	}
	if !usable {
		stale = nil
	}
	return newestLiteral(matches, limit), stale, nil
}

// appendLiteralBlocks applies the same category and date scope to unsplit durable blocks.
func appendLiteralBlocks(
	matches []rankedMatch,
	c Conversation,
	turns []historyTurn,
	filter ChunkFilter,
	needle string,
	limit int,
) []rankedMatch {
	for _, turn := range turns {
		for _, block := range turn.blocks {
			if !filter.Blocks.Matches(block.kind) ||
				(filter.Since.IsSome() && block.stamp.Before(filter.Since.OrEmpty())) ||
				(filter.Until.IsSome() && block.stamp.After(filter.Until.OrEmpty())) ||
				!containsFolded(block.text, needle) {
				continue
			}
			matches = append(
				matches,
				literalMatch(
					Chunk{
						ID:              0,
						ConversationKey: c.Key,
						RootID:          c.RootID,
						ProjectKey:      c.ProjectKey,
						Turn:            turn.number,
						Index:           0,
						AnchorCursor:    block.cursor,
						AnchorSlot:      block.slot,
						Kind:            block.kind,
						CreatedAt:       block.stamp,
						Text:            block.text,
						ContentHash:     "",
					},
				),
			)
		}
	}
	// Only the newest page can survive later merges; release discarded block text now.
	if len(matches) > limit {
		return slices.Clone(newestLiteral(matches, limit))
	}
	return matches
}

// literalMatch marks a verified literal as lexical evidence for presentation and optional reranking.
func literalMatch(chunk Chunk) rankedMatch {
	return rankedMatch{
		chunk:   chunk,
		score:   0,
		best:    0,
		lexical: true,
		vector:  false,
	}
}

// newestLiteral keeps the first copy of each block (durable before derived), then orders by fragment recency.
func newestLiteral(matches []rankedMatch, limit int) []rankedMatch {
	seen := make(map[blockKey]bool)
	unique := matches[:0]
	for i := range matches {
		key := keyForBlock(&matches[i].chunk)
		if !seen[key] {
			seen[key] = true
			unique = append(unique, matches[i])
		}
	}
	slices.SortFunc(unique, func(a, b rankedMatch) int {
		x, y := &a.chunk, &b.chunk
		return cmp.Or(
			y.CreatedAt.Compare(x.CreatedAt),
			cmp.Compare(y.AnchorCursor, x.AnchorCursor),
			cmp.Compare(y.AnchorSlot, x.AnchorSlot),
			cmp.Compare(y.ConversationKey, x.ConversationKey),
			cmp.Compare(y.Kind, x.Kind),
		)
	})
	return unique[:min(limit, len(unique))]
}

// indexedLiteral bounds the scan by the durable cutoff and hydrates only selected short-query hits.
func (s *Service) indexedLiteral(
	ctx context.Context,
	conversations []Conversation,
	filter ChunkFilter,
	query, needle string,
	limit int,
	tail []rankedMatch,
	stale map[string]int64,
) ([]rankedMatch, error) {
	q := LiteralQuery{
		Conversations: conversations,
		Blocks:        filter.Blocks,
		Since:         filter.Since,
		Until:         filter.Until,
		Probe:         query,
		Before:        mo.None[ChunkCursor](),
	}
	if len(tail) >= limit {
		cutoff := tail[limit-1].chunk.CreatedAt
		if q.Since.IsNone() || q.Since.OrEmpty().Before(cutoff) {
			q.Since = mo.Some(cutoff)
		}
	}
	long := utf8.RuneCountInString(query) > passageOverlap
	if long {
		q.Probe = clip(query, passageOverlap)
	}
	indexed, err := s.scanLiteral(ctx, q, needle, long, limit, stale)
	if err != nil {
		return nil, err
	}
	matches := newestLiteral(append(tail, indexed...), limit)
	if long {
		return matches, nil
	}
	var ids []int64
	for i := range matches {
		chunk := &matches[i].chunk
		if chunk.ID != 0 && chunk.mayHaveSiblingPassages() {
			ids = append(ids, chunk.ID)
		}
	}
	if len(ids) == 0 {
		return matches, nil
	}
	passages, err := s.store.LoadBlockPassages(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range matches {
		chunk := &matches[i].chunk
		if block := passages[chunk.ID]; len(block) > 1 {
			chunk.Text = joinPassages(block)
		}
	}
	return matches, nil
}

// verifyLiteralBatch checks complete logical blocks, skipping rows removed since the probe.
func (s *Service) verifyLiteralBatch(
	ctx context.Context,
	matches []rankedMatch,
	batch []Chunk,
	needle string,
) ([]rankedMatch, error) {
	ids := make([]int64, len(batch))
	for i := range batch {
		ids[i] = batch[i].ID
	}
	blocks, err := s.store.LoadBlockPassages(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range batch {
		chunk := &batch[i]
		passages := blocks[chunk.ID]
		if len(passages) == 0 {
			continue
		}
		chunk.Text = joinPassages(passages)
		if containsFolded(chunk.Text, needle) {
			matches = append(matches, literalMatch(*chunk))
		}
	}

	return matches, nil
}

// scanLiteral streams short matches directly and verifies longer probes between keyset pages.
func (s *Service) scanLiteral(
	ctx context.Context,
	q LiteralQuery,
	needle string,
	long bool,
	limit int,
	stale map[string]int64,
) ([]rankedMatch, error) {
	const factor, minimum = 2, 32
	probe := clip(needle, passageOverlap)
	batchSize := max(limit*factor, minimum)
	seen := make(map[blockKey]bool)
	var matches []rankedMatch
	for {
		var batch []Chunk
		var last ChunkCursor
		err := s.store.ScanLiteralCandidates(ctx, q, func(chunk Chunk) bool {
			// Exhaust the cutoff millisecond: row IDs do not determine the final tie order.
			if len(matches) >= limit && chunk.CreatedAt.Before(matches[limit-1].chunk.CreatedAt) {
				return false
			}
			if first, ok := stale[chunk.ConversationKey]; ok && chunk.Turn >= first {
				return true
			}
			key := keyForBlock(&chunk)
			if seen[key] || !containsFolded(chunk.Text, probe) {
				return true
			}
			seen[key] = true
			if !long {
				matches = append(matches, literalMatch(chunk))
				return true
			}
			batch = append(batch, chunk)
			last = ChunkCursor{
				CreatedAt: chunk.CreatedAt,
				ID:        chunk.ID,
			}
			return len(batch) < batchSize
		})
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			return matches, nil
		}
		// The scan must release its reader and lock before loading complete blocks.
		matches, err = s.verifyLiteralBatch(ctx, matches, batch, needle)
		if err != nil {
			return nil, err
		}
		if len(batch) < batchSize ||
			(len(matches) >= limit && last.CreatedAt.Before(matches[limit-1].chunk.CreatedAt)) {
			return matches, nil
		}
		q.Before = mo.Some(last)
	}
}
