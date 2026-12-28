package memory

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// Get validation hints convey the corrective action without echoing the request.
const (
	tailRangeHint       = "tail cannot be combined with from or to."
	cursorSelectionHint = "cursor cannot be combined with from, to, or tail."
	cursorFilterHint    = "block_type must be omitted or match the original cursor filter."
	invertedRangeHint   = "to must be greater than or equal to from."
	invalidCursorHint   = "Invalid cursor. Start a new memory_get read without cursor."
	maxCursorLength     = 1024
)

// getCursor preserves the resolved conversation key, end bound, block filter, and passage position.
type getCursor struct {
	Target string             `json:"target"`          // Conversation key or exact input block token.
	Exact  bool               `json:"exact,omitempty"` // Continue one block rather than a turn selection.
	Turn   int64              `json:"turn"`            // Zero-based index of the next chronological turn.
	Block  int                `json:"block_idx"`       // Zero-based block index within Turn.
	Offset int                `json:"rune_offset"`     // Rune offset within that block.
	To     int64              `json:"to"`              // Selected one-based range end, fixed at first read.
	Filter memory.BlockFilter `json:"block_type"`      // Original block filter.
}

// valid checks whether a decoded continuation can address its remaining selection.
func (p getCursor) valid() bool {
	return p.Target != "" && p.To >= 1 && p.Turn >= 0 && p.Turn < p.To && p.Block >= 0 && p.Offset >= 0
}

// getPosition validates mutually exclusive selectors and restores a continuation.
func getPosition(req mcp.GetRequest, target string, total int) (getCursor, error) {
	totalTurns := int64(total)
	if raw, ok := req.Cursor.Get(); ok {
		cursor, err := restoreCursor(req, target, raw)
		if err == nil && cursor.Turn >= totalTurns {
			return getCursor{}, memory.NewQueryError(invalidCursorHint)
		}
		return cursor, err
	}
	filter, err := blockFilter(req.BlockType)
	if err != nil {
		return getCursor{}, err
	}
	from, to, tail := req.From.OrElse(1), req.To.OrElse(totalTurns), req.Tail.OrEmpty()
	hasRange := req.From.IsSome() || req.To.IsSome()
	if req.Tail.IsSome() && hasRange {
		return getCursor{}, memory.NewQueryError(tailRangeHint)
	}
	if rangeErr := validateTurnBounds(from, req.To); rangeErr != nil {
		return getCursor{}, rangeErr
	}
	if req.Tail.IsSome() && tail < 1 {
		return getCursor{}, memory.ErrInvalidQuery
	}
	if tail > 0 {
		from = max(1, totalTurns-tail+1)
	}
	return getCursor{
		Target: target,
		Exact:  false,
		Turn:   from - 1,
		Block:  0,
		Offset: 0,
		To:     min(to, totalTurns),
		Filter: filter,
	}, nil
}

// validateTurnBounds checks one-based inclusive selectors independent of the transcript length.
func validateTurnBounds(from int64, to mo.Option[int64]) error {
	if from < 1 {
		return memory.ErrInvalidQuery
	}
	if end, ok := to.Get(); ok && end < from {
		return memory.NewQueryError(invertedRangeHint)
	}
	return nil
}

// restoreCursor decodes an opaque position and rejects malformed or cross-conversation coordinates.
func restoreCursor(req mcp.GetRequest, target, raw string) (getCursor, error) {
	if req.Tail.IsSome() || req.From.IsSome() || req.To.IsSome() {
		return getCursor{}, memory.NewQueryError(cursorSelectionHint)
	}
	if len(raw) > maxCursorLength {
		return getCursor{}, memory.NewQueryError(invalidCursorHint)
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil {
		return getCursor{}, memory.NewQueryError(invalidCursorHint)
	}
	var cursor getCursor
	if json.Unmarshal(data, &cursor) != nil || !cursor.valid() {
		return getCursor{}, memory.NewQueryError(invalidCursorHint)
	}
	if cursor.Target != target {
		return getCursor{}, memory.NewQueryError(invalidCursorHint)
	}
	if _, err = memory.ParseBlockFilter(string(cursor.Filter)); err != nil {
		return getCursor{}, memory.NewQueryError(invalidCursorHint)
	}
	if req.BlockType != "" && req.BlockType != cursor.Filter {
		return getCursor{}, memory.NewQueryError(cursorFilterHint)
	}
	return cursor, nil
}

// Get reads sanitized text directly from durable history and continues within long blocks.
func (s *Service) Get(ctx context.Context, caller mcp.CallerContext, req mcp.GetRequest) (mcp.GetResponse, error) {
	c, root, err := s.resolveTarget(ctx, s.snapshot(), caller, req.TargetID)
	if err != nil {
		return mcp.GetResponse{}, err
	}
	limit, err := requestLimit(req.MaxChars, subfleetmcp.GetDefaultChars, subfleetmcp.GetMaxChars)
	if err != nil {
		return mcp.GetResponse{}, err
	}
	history, err := s.readHistory(ctx, c, Watermark{}, true)
	if err != nil {
		return mcp.GetResponse{}, err
	}
	turns := readableTurns(history.turns)
	cursor, err := selectRead(req, c.Key, turns)
	if err != nil {
		return mcp.GetResponse{}, err
	}
	other, err := s.otherTargetWorktree(ctx, root, caller.RootID)
	if err != nil {
		return mcp.GetResponse{}, err
	}
	out := mcp.GetResponse{
		Branch:        worktreeBranch(root),
		OtherWorktree: other,

		Title:      sanitize(root.Title),
		Subagent:   c.Role,
		TotalTurns: len(turns),
		Turns:      nil,
		NextCursor: mo.None[string](),
	}
	return getPage(turns, cursor, limit, out)
}

// selectRead binds continuations to their original target and limits exact reads to one block.
func selectRead(req mcp.GetRequest, key string, turns []historyTurn) (getCursor, error) {
	ref := req.TargetID.OrEmpty()
	anchor, block := memory.DecodeAnchor(ref)
	if block {
		key = ref
	}
	p, err := getPosition(req, key, len(turns))
	if err != nil {
		return getCursor{}, err
	}
	if req.Cursor.IsNone() {
		p.Exact = block && req.From.IsNone() && req.To.IsNone() && req.Tail.IsNone()
	}
	if !p.Exact {
		return p, nil
	}
	if !block {
		return getCursor{}, memory.NewQueryError(invalidCursorHint)
	}
	// Keep original turn numbering and use the selected block's own timestamp.
	for i, turn := range turns {
		for _, candidate := range turn.blocks {
			if candidate.cursor == anchor.Cursor && candidate.slot == anchor.Slot && candidate.kind == anchor.Kind {
				turns[i].blocks = []historyBlock{candidate}
				p.Turn, p.To = int64(i), int64(i+1)
				return p, nil
			}
		}
	}
	return getCursor{}, memory.ErrTargetNotFound
}

// getPage walks complete blocks and emits a continuation before the next unreturned rune.
func getPage(turns []historyTurn, p getCursor, limit int, out mcp.GetResponse) (mcp.GetResponse, error) {
	for i := p.Turn; i < min(p.To, int64(len(turns))); i++ {
		start, offset := 0, 0
		if i == p.Turn {
			start, offset = p.Block, p.Offset
		}
		result, next, err := readGetTurn(&turns[i], i, p.Filter, start, offset, &limit)
		if err != nil {
			return mcp.GetResponse{}, err
		}
		if len(result.Blocks) != 0 {
			out.Turns = append(out.Turns, result)
		}
		if next.Block >= 0 {
			p.Turn, p.Block, p.Offset = i, next.Block, next.Offset
			token, marshalErr := json.Marshal(p)
			if marshalErr != nil {
				return mcp.GetResponse{}, marshalErr
			}
			out.NextCursor = mo.Some(base64.RawURLEncoding.EncodeToString(token))
			return out, nil
		}
	}
	return out, nil
}

// readGetTurn returns the selected blocks and, if interrupted, the next rune position.
func readGetTurn(
	turn *historyTurn,
	index int64,
	filter memory.BlockFilter,
	start, offset int,
	limit *int,
) (mcp.GetTurn, getCursor, error) {
	result := mcp.GetTurn{
		Turn:      index + 1,
		Timestamp: time.Time{},
		Blocks:    nil,
	}
	next := getCursor{
		Target: "",
		Exact:  false,
		Turn:   0,
		Block:  -1,
		Offset: 0,
		To:     0,
		Filter: "",
	}
	if len(turn.blocks) == 0 {
		return result, next, nil
	}
	result.Timestamp = turn.blocks[0].stamp
	if start >= len(turn.blocks) {
		return result, next, memory.NewQueryError(invalidCursorHint)
	}
	for j := start; j < len(turn.blocks); j++ {
		block := &turn.blocks[j]
		if !filter.Matches(block.kind) {
			offset = 0
			continue
		}
		runes := []rune(block.text)
		if offset >= len(runes) {
			return result, next, memory.NewQueryError(invalidCursorHint)
		}
		taken := min(len(runes)-offset, *limit)
		if taken > 0 {
			result.Blocks = append(result.Blocks, mcp.GetBlock{
				BlockType:        block.kind,
				Text:             string(runes[offset : offset+taken]),
				SubagentTargetID: block.child,
			})
			*limit -= taken
		}
		if offset+taken < len(runes) {
			next.Block, next.Offset = j, offset+taken
			return result, next, nil
		}
		offset = 0
	}
	return result, next, nil
}
