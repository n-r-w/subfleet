package memory

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Get character limits bound each page of verbatim history.
const (
	getDefaultChars = 12000
	getMaximumChars = 40000
)

// getCursor preserves the original selected range, block filter, and exact passage position.
type getCursor struct {
	Turn   int64              `json:"turn"`        // Zero-based index of the next chronological turn.
	Block  int                `json:"block_idx"`   // Zero-based block index within Turn.
	Offset int                `json:"rune_offset"` // Rune offset within that block.
	From   int64              `json:"from"`        // Selected one-based range start.
	To     int64              `json:"to"`          // Selected one-based range end, fixed at first read.
	Tail   int64              `json:"tail"`        // Original tail selector if supplied.
	Filter memory.BlockFilter `json:"block_type"`  // Original block filter.
}

// valid checks whether a decoded continuation can address its original selection.
func (p getCursor) valid() bool {
	return p.From >= 1 && p.To >= p.From && p.Turn >= p.From-1 && p.Turn < p.To && p.Block >= 0 && p.Offset >= 0 &&
		p.Tail >= 0
}

// getPosition validates mutually exclusive selectors and restores a continuation.
func getPosition(req mcp.GetRequest, total int) (getCursor, error) {
	totalTurns := int64(total)
	if raw, ok := req.Cursor.Get(); ok {
		return restoreCursor(req, raw)
	}
	filter, err := blockFilter(req.BlockType)
	if err != nil {
		return getCursor{}, err
	}
	from, to, tail := req.From.OrElse(1), req.To.OrElse(totalTurns), req.Tail.OrEmpty()
	hasRange := req.From.IsSome() || req.To.IsSome()
	if from < 1 || req.To.IsSome() && to < from || req.Tail.IsSome() && (tail < 1 || hasRange) {
		return getCursor{}, memory.ErrInvalidQuery
	}
	if tail > 0 {
		from = max(1, totalTurns-tail+1)
	}
	return getCursor{
		Turn:   from - 1,
		Block:  0,
		Offset: 0,
		From:   from,
		To:     min(to, totalTurns),
		Tail:   tail,
		Filter: filter,
	}, nil
}

// restoreCursor decodes an opaque position and rejects malformed coordinates.
func restoreCursor(req mcp.GetRequest, raw string) (getCursor, error) {
	if req.Tail.IsSome() || req.From.IsSome() || req.To.IsSome() || len(raw) > 1024 {
		return getCursor{}, memory.ErrInvalidQuery
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil {
		return getCursor{}, memory.ErrInvalidQuery
	}
	var cursor getCursor
	if json.Unmarshal(data, &cursor) != nil || !cursor.valid() {
		return getCursor{}, memory.ErrInvalidQuery
	}
	if _, err = memory.ParseBlockFilter(string(cursor.Filter)); err != nil {
		return getCursor{}, err
	}
	if req.BlockType != "" && req.BlockType != cursor.Filter {
		return getCursor{}, memory.ErrInvalidQuery
	}
	return cursor, nil
}

// Get reads sanitized text directly from durable history and continues within long blocks.
func (s *Service) Get(ctx context.Context, caller mcp.CallerContext, req mcp.GetRequest) (mcp.GetResponse, error) {
	c, root, err := s.resolveTarget(ctx, s.snapshot(), caller, req.TargetID)
	if err != nil {
		return mcp.GetResponse{}, err
	}
	limit, err := requestLimit(req.MaxChars, getDefaultChars, getMaximumChars)
	if err != nil {
		return mcp.GetResponse{}, err
	}
	history, err := s.readHistory(ctx, c, Watermark{}, true)
	if err != nil {
		return mcp.GetResponse{}, err
	}
	turns := readableTurns(history.turns)
	cursor, err := getPosition(req, len(turns))
	if err != nil {
		return mcp.GetResponse{}, err
	}
	out := mcp.GetResponse{
		TargetID:   encodeRef(c.Key, c.ParentID.IsSome()),
		Title:      sanitize(root.Title),
		Role:       c.Role,
		TotalTurns: len(turns),
		Turns:      nil,
		Truncated:  false,
		NextCursor: mo.None[string](),
	}
	return getPage(turns, cursor, limit, out)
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
			out.Truncated, out.NextCursor = true, mo.Some(base64.RawURLEncoding.EncodeToString(token))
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
		Turn:   0,
		Block:  -1,
		Offset: 0,
		From:   0,
		To:     0,
		Tail:   0,
		Filter: "",
	}
	if len(turn.blocks) == 0 {
		return result, next, nil
	}
	result.Timestamp = turn.blocks[0].stamp
	if start >= len(turn.blocks) {
		return result, next, memory.ErrInvalidQuery
	}
	for j := start; j < len(turn.blocks); j++ {
		block := &turn.blocks[j]
		if !filter.Matches(block.kind) {
			offset = 0
			continue
		}
		runes := []rune(block.text)
		if offset >= len(runes) {
			return result, next, memory.ErrInvalidQuery
		}
		taken := min(len(runes)-offset, *limit)
		if taken > 0 {
			result.Blocks = append(result.Blocks, mcp.GetBlock{
				BlockType:   block.kind,
				Text:        string(runes[offset : offset+taken]),
				SubagentRef: block.child,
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
