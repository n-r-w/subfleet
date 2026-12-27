package memory

import (
	"cmp"
	"context"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Sketch excerpt sizing keeps long histories compact while giving short histories room for context.
const (
	edgeShare         = 4
	sketchEntryTarget = 360
	sketchMinEntry    = 60
	sketchSides       = 2
	minBalancedSide   = 2
	sketchSeparator   = "\n"
)

// gapWindowDivisor trims a quarter of the interior eligible turns from each end of a wide gap before novelty ranking.
const gapWindowDivisor = 4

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
	out.Entries = sketchEntries(turns, means, budget)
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

// sketchTurn holds only the conversation blocks eligible to represent one turn in the sketch.
type sketchTurn struct {
	// ordinal is the one-based position in the readable history, including skipped turns.
	ordinal int
	// number is the durable turn key used by stored vectors.
	number int64
	// prompt is the first user block, when present.
	prompt historyBlock
	// reply is the last assistant block, or the last outcome if there was no answer.
	reply historyBlock
}

// sketchTurns projects readable history onto eligible turns without renumbering it.
func sketchTurns(turns []historyTurn) []sketchTurn {
	var eligible []sketchTurn
	for i, turn := range turns {
		var prompt, answer, outcome historyBlock
		for _, block := range turn.blocks {
			if !block.kind.IsProse() {
				continue
			}
			switch {
			case block.kind == memory.BlockUser && prompt.text == "":
				prompt = block
			case block.kind == memory.BlockAssistant:
				answer = block
			case block.kind == memory.BlockOutcome:
				outcome = block
			}
		}
		if answer.text == "" {
			answer = outcome
		}
		if prompt.text != "" || answer.text != "" {
			eligible = append(eligible, sketchTurn{
				ordinal: i + 1,
				number:  turn.number,
				prompt:  prompt,
				reply:   answer,
			})
		}
	}
	return eligible
}

// entry shares space between the prompt and reply, favoring a trailing reply at the closing anchor.
func (turn sketchTurn) entry(limit int, first, last bool) mcp.SketchEntry {
	closing := last && !first
	primary := turn.prompt
	if primary.text == "" || closing && turn.reply.text != "" {
		primary = turn.reply
	}
	var excerpt string
	available := limit - utf8.RuneCountInString(sketchSeparator)
	if turn.prompt.text == "" || turn.reply.text == "" || available < sketchSides*minBalancedSide {
		excerpt = clipSnippet(primary.text, limit, closing)
	} else {
		// Reserve half for each side, then give spare space to longer text.
		replySize := utf8.RuneCountInString(turn.reply.text)
		promptCap := max(available/sketchSides, available-replySize)
		prompt := clipSnippet(turn.prompt.text, promptCap, false)
		reply := clipSnippet(turn.reply.text, available-utf8.RuneCountInString(prompt), last)
		excerpt = prompt + sketchSeparator + reply
	}
	return mcp.SketchEntry{
		Turn:      int64(turn.ordinal),
		Timestamp: primary.stamp,
		BlockType: primary.kind,
		Excerpt:   excerpt,
	}
}

// sketchEntries reserves anchors before sampling milestones under a shared rune budget.
func sketchEntries(turns []historyTurn, means map[int64][]float32, budget int) []mcp.SketchEntry {
	eligible := sketchTurns(turns)
	n := len(eligible)
	if n == 0 || budget <= 0 {
		return nil
	}
	// Give short histories larger shares, while leaving budget for anchors in tight sketches.
	entryCap := min(max(sketchEntryTarget, budget/n), max(1, budget/min(n, edgeShare)))
	anchors := sketchAnchors(eligible)
	// Base the count on full shares so short exchanges do not make a long sketch a transcript.
	maxEntries := max(len(anchors), budget/entryCap)
	floor := max(1, min(entryCap, sketchMinEntry))
	used := make(map[int]bool)
	var entries []mcp.SketchEntry
	add := func(i int) {
		used[i] = true
		entry := eligible[i].entry(min(entryCap, budget), i == 0, i == n-1)
		entries = append(entries, entry)
		budget -= utf8.RuneCountInString(entry.Excerpt)
	}
	for _, i := range anchors {
		if budget == 0 {
			break
		}
		add(i)
	}

	useVectors := hasSketchVectorCoverage(eligible, means)
	for budget >= floor && len(used) < n && len(entries) < maxEntries {
		next := nextMilestone(eligible, means, useVectors, used)
		if next < 0 {
			break
		}
		add(next)
	}
	slices.SortFunc(entries, compareSketchEntries)
	return entries
}

// sketchAnchors prioritizes the endpoints, then the last earlier answer if the conclusion lacks one.
func sketchAnchors(turns []sketchTurn) []int {
	anchors := []int{0}
	last := len(turns) - 1
	if last == 0 {
		return anchors
	}
	anchors = append(anchors, last)
	if turns[last].reply.kind != memory.BlockAssistant {
		for i := last - 1; i > 0; i-- {
			if turns[i].reply.kind == memory.BlockAssistant {
				return append(anchors, i)
			}
		}
	}
	return anchors
}

// hasSketchVectorCoverage requires vectors for at least half of the excerpt-eligible turns.
func hasSketchVectorCoverage(turns []sketchTurn, means map[int64][]float32) bool {
	var covered int
	for i := range turns {
		if len(means[turns[i].number]) > 0 {
			covered++
		}
	}
	return covered*2 >= len(turns)
}

// compareSketchEntries orders sketch entries by their position in the readable history.
func compareSketchEntries(a, b mcp.SketchEntry) int {
	return cmp.Compare(a.Turn, b.Turn)
}

// nextMilestone picks the most novel candidate inside the middle window of the largest uncovered gap.
func nextMilestone(turns []sketchTurn, means map[int64][]float32, useVectors bool, used map[int]bool) int {
	left, right, ok := largestUncoveredGap(turns, used)
	if !ok {
		return -1
	}
	// Restrict wide gaps to their central band so novelty cannot clump adjacent turns against one anchor.
	width := right - left
	margin := (width - 1) / gapWindowDivisor
	start := left + 1 + margin
	end := right - 1 - margin

	best, bestNovel, bestSpacing := -1, -1.0, -1
	for i := start; i <= end; i++ {
		turn := &turns[i]
		vector := means[turn.number]
		novelty, spacing := math.Inf(1), turns[len(turns)-1].ordinal
		for j := range used {
			distance := turn.ordinal - turns[j].ordinal
			spacing = min(spacing, max(distance, -distance))
			other := means[turns[j].number]
			if useVectors && len(vector) != 0 && len(vector) == len(other) {
				novelty = min(novelty, 1-cosine(vector, other))
			}
		}
		if math.IsInf(novelty, 1) {
			novelty = -1
			if useVectors && len(vector) != 0 {
				// Select an unpaired vector ahead of missing vectors to establish a comparison point.
				novelty = 2
			}
		}
		if best < 0 || novelty > bestNovel || novelty == bestNovel && spacing > bestSpacing {
			best, bestNovel, bestSpacing = i, novelty, spacing
		}
	}
	return best
}

// largestUncoveredGap returns the consecutive selected indices bounding the widest uncovered span.
func largestUncoveredGap(turns []sketchTurn, used map[int]bool) (left, right int, ok bool) {
	selected := make([]int, 0, len(used))
	for i := range used {
		selected = append(selected, i)
	}
	slices.Sort(selected)
	bestOrdinalSpan, bestIndexSpan := -1, -1
	for i := range len(selected) - 1 {
		l, r := selected[i], selected[i+1]
		indexSpan := r - l
		if indexSpan <= 1 {
			continue
		}
		ordinalSpan := turns[r].ordinal - turns[l].ordinal
		// Tie-break by index span, then keep the earlier gap left by strict comparison.
		if !ok || ordinalSpan > bestOrdinalSpan || ordinalSpan == bestOrdinalSpan && indexSpan > bestIndexSpan {
			left, right, ok = l, r, true
			bestOrdinalSpan, bestIndexSpan = ordinalSpan, indexSpan
		}
	}
	return left, right, ok
}
