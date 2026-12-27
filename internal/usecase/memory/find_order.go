package memory

import (
	"cmp"
	"slices"
)

// findBlock retains a block's turn attribution separately from its timeline position.
type findBlock struct {
	turn  int64         // Owning turn, or zero for independent events.
	block *historyBlock // Text and durable display position.
}

// orderedFindBlocks follows display order even when a child settlement is independent of every turn.
func orderedFindBlocks(turns []historyTurn) []findBlock {
	var entries []findBlock
	for _, turn := range turns {
		for i := range turn.blocks {
			entries = append(entries, findBlock{
				turn:  turn.number,
				block: &turn.blocks[i],
			})
		}
	}
	slices.SortStableFunc(entries, func(a, b findBlock) int {
		return cmp.Or(cmp.Compare(a.block.cursor, b.block.cursor), cmp.Compare(a.block.slot, b.block.slot))
	})
	return entries
}
