package memory

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// BlockReferences looks up the settled content behind a stream context menu.
func (s *Service) BlockReferences(
	ctx context.Context,
	ref string,
	cursor int64,
	slot int,
) ([]web.BlockReference, error) {
	if !s.Enabled() {
		return nil, memory.ErrMemoryDisabled
	}
	key, delegated, ok := memory.DecodeRef(ref)
	if !ok || cursor < 1 || slot < 0 {
		return nil, memory.ErrInvalidQuery
	}
	c, root, err := s.referenceOwner(ctx, key, mo.Some(delegated))
	if err != nil {
		return nil, err
	}
	if root.MemoryExcluded {
		return nil, memory.ErrTargetNotFound
	}
	// Use the same settled projection as memory_get, not the eventually consistent index.
	history, err := s.readHistory(ctx, c, Watermark{}, true)
	if err != nil {
		return nil, err
	}
	var refs []web.BlockReference
	for _, turn := range readableTurns(history.turns) {
		for _, block := range turn.blocks {
			if block.cursor == cursor && block.slot == slot {
				anchor := memory.BlockAnchor{
					Cursor: cursor,
					Slot:   slot,
					Kind:   block.kind,
				}
				refs = append(refs, web.BlockReference{
					Kind:      block.kind,
					Reference: anchor.Reference(key, delegated),
				})
			}
		}
	}
	return refs, nil
}
