package submission

import (
	"encoding/base64"
	"encoding/json/jsontext"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// inputPart keeps the text and image variants distinct, including the empty text-elements array.
type inputPart struct {
	// Type selects either the "text" or "image" content part variant.
	Type string `json:"type"`
	// Text carries the prompt body when Type is "text".
	Text string `json:"text,omitempty"`
	// URL carries the base64 data URI when Type is "image".
	URL string `json:"url,omitempty"`
	// Elements holds the text_elements array required on text parts.
	Elements []jsontext.Value `json:"text_elements,omitzero"`
}

// inputParts encodes optional prompt text and attached images into Codex wire input parts.
func inputParts(text string, images []chat.ImageInput) []inputPart {
	const textKind, imageKind = "text", "image"
	const dataScheme, base64Separator = "data:", ";base64,"
	parts := make([]inputPart, 0, len(images)+1)
	if text != "" || len(images) == 0 {
		parts = append(parts, inputPart{
			Type:     textKind,
			Text:     text,
			URL:      "",
			Elements: []jsontext.Value{},
		})
	}
	for _, part := range images {
		url := dataScheme + part.MediaType + base64Separator + base64.StdEncoding.EncodeToString(part.Data)
		parts = append(parts, inputPart{
			Type:     imageKind,
			Text:     "",
			URL:      url,
			Elements: nil,
		})
	}
	return parts
}
