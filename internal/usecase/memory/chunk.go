package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

// Passage dimensions are measured in runes, not UTF-8 bytes.
const (
	passageTarget   = 1200
	passageCap      = 1600
	passageOverlap  = 160
	passageMinBreak = passageTarget - passageOverlap
)

// splitPassage partitions a logical block into overlapping rune-bounded passages.
func splitPassage(text string) []string {
	var passages []string
	runes := []rune(text)
	for len(runes) > passageCap {
		end := passageBoundary(runes)
		passages = append(passages, string(runes[:end]))
		runes = runes[end-passageOverlap:]
	}
	if len(runes) != 0 {
		passages = append(passages, string(runes))
	}
	return passages
}

// joinPassages reverses splitPassage for one complete, ordered block.
func joinPassages(passages []string) string {
	var text strings.Builder
	text.WriteString(passages[0])
	for i := 1; i < len(passages); i++ {
		text.WriteString(string([]rune(passages[i])[passageOverlap:]))
	}
	return text.String()
}

// passageBoundary chooses a preferred break near the target.
func passageBoundary(runes []rune) int {
	var newline, word int
	for end := passageTarget; end >= passageMinBreak; end-- {
		switch r := runes[end-1]; {
		case r == '\n':
			if runes[end-2] == '\n' {
				return end
			}
			if newline == 0 {
				newline = end
			}
		case word == 0 && (unicode.IsSpace(r) || (unicode.Is(unicode.STerm, r) && unicode.IsSpace(runes[end]))):
			word = end
		}
	}
	if newline != 0 {
		return newline
	}
	if word != 0 {
		return word
	}
	return passageTarget
}

// chunksFor projects sanitized blocks into the derived store's replacement rows.
func chunksFor(conversation Conversation, turns []historyTurn) []Chunk {
	var chunks []Chunk
	ordinals := make(map[blockKey]int)
	for _, turn := range turns {
		for _, block := range turn.blocks {
			key := blockKey{
				conversation: conversation.Key,
				cursor:       block.cursor,
				slot:         block.slot,
				kind:         block.kind,
			}
			for _, passage := range splitPassage(block.text) {
				hash := sha256.Sum256([]byte(passage))
				chunks = append(chunks, Chunk{
					ID:              0,
					ConversationKey: conversation.Key,
					RootID:          conversation.RootID,
					ProjectKey:      conversation.ProjectKey,
					Turn:            turn.number,
					Index:           ordinals[key],
					AnchorCursor:    block.cursor,
					AnchorSlot:      block.slot,
					Kind:            block.kind,
					CreatedAt:       block.stamp,
					Text:            passage,
					ContentHash:     hex.EncodeToString(hash[:]),
				})
				ordinals[key]++
			}
		}
	}
	return chunks
}
