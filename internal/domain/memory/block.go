package memory

import "fmt"

// BlockKind identifies the content of a verbatim history block.
type BlockKind string

// Block kinds identify durable content categories.
const (
	BlockUser       BlockKind = "user"
	BlockAssistant  BlockKind = "assistant"
	BlockThinking   BlockKind = "thinking"
	BlockToolCall   BlockKind = "tool_call"
	BlockToolOutput BlockKind = "tool_output"
	BlockOutcome    BlockKind = "outcome"
)

// IsProse reports whether k represents conversation prose eligible for semantic embeddings.
func (k BlockKind) IsProse() bool {
	switch k {
	case BlockUser, BlockAssistant, BlockOutcome:
		return true
	case BlockThinking, BlockToolCall, BlockToolOutput:
		return false
	default:
		return false
	}
}

// BlockFilter selects a category or allows all block kinds.
type BlockFilter string

// Block filters define the available retrieval categories.
const (
	BlockFilterAll          BlockFilter = "all"
	BlockFilterConversation BlockFilter = "conversation"
	BlockFilterThinking     BlockFilter = "thinking"
	BlockFilterToolCall     BlockFilter = "tool_call"
	BlockFilterToolOutput   BlockFilter = "tool_output"
)

// ParseBlockFilter validates a single-category retrieval filter.
func ParseBlockFilter(value string) (BlockFilter, error) {
	filter := BlockFilter(value)
	switch filter {
	case BlockFilterAll, BlockFilterConversation, BlockFilterThinking, BlockFilterToolCall, BlockFilterToolOutput:
		return filter, nil
	default:
		return "", fmt.Errorf("%w: invalid block filter %q", ErrInvalidQuery, value)
	}
}

// Matches reports whether kind is selected by f.
func (f BlockFilter) Matches(kind BlockKind) bool {
	switch f {
	case BlockFilterAll:
		return true
	case BlockFilterConversation:
		return kind == BlockUser || kind == BlockAssistant || kind == BlockOutcome
	case BlockFilterThinking, BlockFilterToolCall, BlockFilterToolOutput:
		return BlockKind(f) == kind
	default:
		return false
	}
}

// HasProse reports whether f admits any embeddable prose block kind.
func (f BlockFilter) HasProse() bool {
	switch f {
	case BlockFilterAll, BlockFilterConversation:
		return true
	case BlockFilterThinking, BlockFilterToolCall, BlockFilterToolOutput:
		return false
	default:
		return false
	}
}

// BlockSet selects one or more content categories for search retrieval.
type BlockSet uint8

// Bit flags identify each selectable retrieval category.
const (
	blockConversation BlockSet = 1 << iota
	blockThinking
	blockToolCall
	blockToolOutput
)

// DefaultSearchBlocks selects conversation messages and turn outcomes.
func DefaultSearchBlocks() BlockSet { return blockConversation }

// AllBlocks selects every retrievable content category.
func AllBlocks() BlockSet { return blockConversation | blockThinking | blockToolCall | blockToolOutput }

// ParseSearchBlockSet validates multi-category search filters, defaulting a nil slice to conversation messages.
func ParseSearchBlockSet(filters []BlockFilter) (BlockSet, error) {
	if filters == nil {
		return DefaultSearchBlocks(), nil
	}
	if len(filters) == 0 {
		return 0, fmt.Errorf("%w: block filter list cannot be empty", ErrInvalidQuery)
	}
	var set BlockSet
	for _, filter := range filters {
		switch filter {
		case BlockFilterConversation:
			set |= blockConversation
		case BlockFilterThinking:
			set |= blockThinking
		case BlockFilterToolCall:
			set |= blockToolCall
		case BlockFilterToolOutput:
			set |= blockToolOutput
		case BlockFilterAll:
			return 0, fmt.Errorf("%w: invalid search block filter %q", ErrInvalidQuery, filter)
		default:
			return 0, fmt.Errorf("%w: invalid search block filter %q", ErrInvalidQuery, filter)
		}
	}
	return set, nil
}

// Matches reports whether kind is included in s.
func (s BlockSet) Matches(kind BlockKind) bool {
	switch kind {
	case BlockUser, BlockAssistant, BlockOutcome:
		return s&blockConversation != 0
	case BlockThinking:
		return s&blockThinking != 0
	case BlockToolCall:
		return s&blockToolCall != 0
	case BlockToolOutput:
		return s&blockToolOutput != 0
	default:
		return false
	}
}

// HasProse reports whether s admits embeddable prose blocks.
func (s BlockSet) HasProse() bool {
	return s&blockConversation != 0
}

// HasAuxiliary reports whether s admits non-prose reasoning or tool blocks.
func (s BlockSet) HasAuxiliary() bool {
	return s&(blockThinking|blockToolCall|blockToolOutput) != 0
}

// SplitsPools reports whether s mixes embeddable prose with auxiliary reasoning or tool blocks.
func (s BlockSet) SplitsPools() bool {
	return s.HasProse() && s.HasAuxiliary()
}
