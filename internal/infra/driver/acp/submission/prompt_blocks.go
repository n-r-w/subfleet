package submission

import (
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// ACP prompt content block types and text delimiters.
const (
	contentTypeText    = "text"
	contentTypeImage   = "image"
	promptBlockSep     = "\n\n"
	instructionsFormat = "<system_instructions>\n%s\n</system_instructions>"
)

// promptParams is the wire payload for ACP session/prompt.
type promptParams struct {
	// SessionID targets the active ACP session.
	SessionID string `json:"sessionId"`
	// Prompt holds the ordered text and image content blocks.
	Prompt []promptBlock `json:"prompt"`
}

// promptBlock represents an ACP text or base64 image content block.
type promptBlock struct {
	// Type is the ACP content block discriminator ("text" or "image").
	Type string `json:"type"`
	// Text carries text content when Type is "text".
	Text string `json:"text,omitempty"`
	// Data carries raw image bytes encoded by JSON as base64 when Type is "image".
	Data []byte `json:"data,omitempty"`
	// MIME carries the image media type when Type is "image".
	MIME string `json:"mimeType,omitempty"`
}

// textBlock constructs an ACP text content block.
func textBlock(text string) promptBlock {
	return promptBlock{
		Type: contentTypeText,
		Text: text,
		Data: nil,
		MIME: "",
	}
}

// appendImageBlocks converts image inputs into ACP image content blocks appended to blocks.
func appendImageBlocks(blocks []promptBlock, images []chat.ImageInput) []promptBlock {
	for _, part := range images {
		blocks = append(blocks, promptBlock{
			Type: contentTypeImage,
			Text: "",
			Data: part.Data,
			MIME: part.MediaType,
		})
	}
	return blocks
}

// composePromptBlocks places user prompt blocks before system instructions so leading
// slash invocations start at offset 0, separating consecutive text blocks with blank lines
// for ACP peers that concatenate text blocks without delimiters.
func composePromptBlocks(prompts []executionuc.Prompt, instructions string) []promptBlock {
	blocks := make([]promptBlock, 0, len(prompts)+1)
	hasText := false
	for _, part := range prompts {
		if part.Text != "" {
			text := part.Text
			if hasText {
				text = promptBlockSep + text
			}
			blocks = append(blocks, textBlock(text))
			hasText = true
		}
		blocks = appendImageBlocks(blocks, part.Images)
	}
	if instructions != "" {
		text := fmt.Sprintf(instructionsFormat, instructions)
		if hasText {
			text = promptBlockSep + text
		}
		blocks = append(blocks, textBlock(text))
	}
	if len(blocks) == 0 {
		return []promptBlock{textBlock("")}
	}
	return blocks
}
