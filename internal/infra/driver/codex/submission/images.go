package submission

import (
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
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
		url := "data:" + part.MediaType + ";base64," + base64.StdEncoding.EncodeToString(part.Data)
		parts = append(parts, inputPart{
			Type:     imageKind,
			Text:     "",
			URL:      url,
			Elements: nil,
		})
	}
	return parts
}

// checkFrame checks the encoded request, including workflow context, before the write barrier.
func checkFrame(params map[string]any) error {
	const envelopeAllowance = 1024
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if len(data)+envelopeAllowance >= framing.MaxRPCFrame {
		return errors.New("image message exceeds Codex frame size")
	}
	return nil
}
