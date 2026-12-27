package memory

import (
	"context"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Sketch budget bounds the response and each edge turn's share.
const (
	edgeShare   = 4
	sketchGap   = "\n…\n"
	sketchEdges = 2
)

// Sketch samples stored-vector novelty or evenly spaced milestones without provider calls.
func (s *Service) Sketch(
	ctx context.Context,
	caller mcp.CallerContext,
	req mcp.SketchRequest,
) (mcp.SketchResponse, error) {
	g := s.snapshot()
	c, root, err := s.resolveTarget(ctx, g, caller, req.TargetID)
	if err != nil {
		return mcp.SketchResponse{}, err
	}
	budget, err := requestLimit(req.MaxChars, subfleetmcp.SketchDefaultChars, subfleetmcp.SketchMaxChars)
	if err != nil {
		return mcp.SketchResponse{}, err
	}
	history, err := s.readHistory(ctx, c, Watermark{}, true)
	if err != nil {
		return mcp.SketchResponse{}, err
	}
	turns := readableTurns(history.turns)
	other, err := s.otherTargetWorktree(ctx, root, caller.RootID)
	if err != nil {
		return mcp.SketchResponse{}, err
	}
	out := mcp.SketchResponse{
		Branch:        worktreeBranch(root),
		OtherWorktree: other,

		Title:      sanitize(root.Title),
		Subagent:   c.Role,
		TotalTurns: len(turns),
		Entries:    nil,
	}
	var means map[int64][]float32
	if g.fingerprint != "" {
		chunks, readErr := s.store.LoadConversationVectors(ctx, c.Key, g.fingerprint)
		if readErr != nil {
			s.recordStorage(ctx, readErr)
		} else {
			means = turnVectors(turns, chunks)
		}
	}
	// Use structural spacing unless stored vectors cover at least half the readable turns.
	useVectors := len(means) > 0 && len(means)*2 >= len(turns)
	out.Entries = sketchEntries(turns, means, useVectors, budget)
	return out, nil
}

// turnVectors forms one normalized mean per covered turn using a consistent dimensionality.
func turnVectors(turns []historyTurn, chunks []VectorChunk) map[int64][]float32 {
	means := make(map[int64][]float32)
	available := make(map[int64]bool, len(turns))
	for _, turn := range turns {
		available[turn.number] = true
	}
	dims := 0
	for i := range chunks {
		chunk := &chunks[i]
		turn := chunk.Chunk.Turn
		if !available[turn] || len(chunk.Vector) == 0 {
			continue
		}
		if dims == 0 {
			dims = len(chunk.Vector)
		}
		if len(chunk.Vector) != dims {
			continue
		}
		mean := means[turn]
		if mean == nil {
			mean = make([]float32, dims)
			means[turn] = mean
		}
		for i, value := range chunk.Vector {
			mean[i] += value
		}
	}
	for key, mean := range means {
		normalizedMean, ok := normalized(mean)
		if !ok {
			delete(means, key)
		} else {
			means[key] = normalizedMean
		}
	}
	return means
}

// sketchEntries reserves first and last turns, then samples milestones under a shared rune budget.
func sketchEntries(turns []historyTurn, means map[int64][]float32, useVectors bool, budget int) []mcp.SketchEntry {
	if len(turns) == 0 {
		return nil
	}
	selected := make(map[int]mcp.SketchEntry)
	add := func(i, capRunes int) {
		if len(turns[i].blocks) == 0 || capRunes <= 0 {
			return
		}
		excerpt, representative := sketchExcerpt(turns[i], capRunes, i == 0, i == len(turns)-1)
		if excerpt == "" {
			return
		}
		selected[i] = mcp.SketchEntry{
			Turn:      int64(i + 1),
			Timestamp: representative.stamp,
			BlockType: representative.kind,
			Excerpt:   excerpt,
		}
		budget -= utf8.RuneCountInString(excerpt)
	}
	edgeBudget := max(1, budget/edgeShare)
	add(0, edgeBudget)
	if len(turns) > 1 {
		add(len(turns)-1, min(edgeBudget, budget))
	}
	used := map[int]bool{0: true, len(turns) - 1: true}
	for budget > 0 && len(used) < len(turns) {
		next := nextMilestone(turns, means, useVectors, used)
		if next < 0 {
			break
		}
		used[next] = true
		add(next, min(budget, max(1, edgeBudget)))
	}
	indices := make([]int, 0, len(selected))
	for i := range selected {
		indices = append(indices, i)
	}
	slices.Sort(indices)
	out := make([]mcp.SketchEntry, 0, len(indices))
	for _, i := range indices {
		out = append(out, selected[i])
	}
	return out
}

// sketchExcerpt takes the relevant edge of a turn, or both edges when there is only one turn.
func sketchExcerpt(turn historyTurn, limit int, first, last bool) (string, historyBlock) {
	opening := turn.blocks[0]
	if !last {
		return turnExcerpt(turn, limit), opening
	}
	if !first {
		return sketchClosing(turn, limit)
	}
	prefix := turnExcerpt(turn, limit+1)
	if utf8.RuneCountInString(prefix) <= limit {
		return prefix, opening
	}
	available := limit - utf8.RuneCountInString(sketchGap)
	if available < sketchEdges {
		return clip(prefix, limit), opening
	}
	left := available / sketchEdges
	closing, _ := sketchClosing(turn, available-left)
	return turnExcerpt(turn, left) + sketchGap + closing, opening
}

// sketchClosing anchors the closing excerpt to the last answer or outcome, skipping trailing tool chatter.
func sketchClosing(turn historyTurn, limit int) (string, historyBlock) {
	end := len(turn.blocks) - 1
	for i := end; i >= 0; i-- {
		kind := turn.blocks[i].kind
		if kind == memory.BlockAssistant || kind == memory.BlockOutcome {
			end = i
			break
		}
	}
	var pieces []string
	for i := end; i >= 0 && limit > 0; i-- {
		text := turn.blocks[i].text
		start := len(text)
		for start > 0 && limit > 0 {
			_, size := utf8.DecodeLastRuneInString(text[:start])
			start -= size
			limit--
		}
		pieces = append(pieces, text[start:])
		limit-- // Separator before any earlier piece.
	}
	slices.Reverse(pieces)
	return joinText(pieces...), turn.blocks[end]
}

// nextMilestone maximizes minimum distance to existing milestones, using time spacing when no vector pairs exist.
func nextMilestone(turns []historyTurn, means map[int64][]float32, useVectors bool, used map[int]bool) int {
	best, bestNovel, bestSpacing := -1, -1.0, -1
	for i, turn := range turns {
		if used[i] {
			continue
		}
		vector := means[turn.number]
		novelty, spacing := math.Inf(1), len(turns)
		for j := range used {
			spacing = min(spacing, max(i-j, j-i))
			other := means[turns[j].number]
			if useVectors && len(vector) != 0 && len(vector) == len(other) {
				novelty = min(novelty, 1-cosine(vector, other))
			}
		}
		if math.IsInf(novelty, 1) {
			novelty = -1
			if useVectors && len(vector) != 0 {
				novelty = 2
			}
		}
		if best < 0 || novelty > bestNovel || novelty == bestNovel && spacing > bestSpacing {
			best, bestNovel, bestSpacing = i, novelty, spacing
		}
	}
	return best
}
