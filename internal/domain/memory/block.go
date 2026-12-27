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

// IsProse reports whether k represents authored conversation prose eligible for semantic embeddings.
func (k BlockKind) IsProse() bool {
	switch k {
	case BlockUser, BlockAssistant, BlockThinking, BlockOutcome:
		return true
	case BlockToolCall, BlockToolOutput:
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

// ParseBlockFilter validates a retrieval filter.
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
		return kind == BlockUser || kind == BlockAssistant
	case BlockFilterThinking, BlockFilterToolCall, BlockFilterToolOutput:
		return BlockKind(f) == kind
	default:
		return false
	}
}

// HasProse reports whether f admits any embeddable prose block kind.
func (f BlockFilter) HasProse() bool {
	switch f {
	case BlockFilterAll, BlockFilterConversation, BlockFilterThinking:
		return true
	case BlockFilterToolCall, BlockFilterToolOutput:
		return false
	default:
		return false
	}
}
