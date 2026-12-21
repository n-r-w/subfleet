package mcptool

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
)

// resultEnvelope recognizes the MCP payload inside native Antigravity result fields.
type resultEnvelope struct {
	// Content carries MCP content blocks; an empty array is valid.
	Content []contentBlock `json:"content"`
	// Structured preserves the encoded structured object when present.
	Structured jsontext.Value `json:"structuredContent"`
	// IsError denotes a tool-level MCP failure independently of native status.
	IsError bool `json:"isError"`
}

// contentBlock holds the fields used to recognize and extract MCP text blocks.
type contentBlock struct {
	// Type discriminates text from other MCP content.
	Type string `json:"type"`
	// Text holds the payload of a text block.
	Text string `json:"text"`
}

// Result extracts optional payload text and failure from an MCP envelope without changing the raw evidence.
func Result(raw jsontext.Value) (output string, failed bool) {
	if raw.Kind() == jsontext.KindString {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return "", false
		}
		raw = jsontext.Value(text)
	}
	if raw.Kind() != jsontext.KindBeginObject {
		return "", false
	}
	var result resultEnvelope
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", false
	}
	structured := result.Structured.Kind() == jsontext.KindBeginObject
	// A lone isError member is ordinary application JSON, not evidence of an MCP envelope.
	if result.Content == nil && !structured {
		return "", false
	}
	var text []string
	const textBlock = "text"
	for _, block := range result.Content {
		if block.Type == "" {
			return "", false
		}
		if block.Type == textBlock && block.Text != "" {
			text = append(text, block.Text)
		}
	}
	if structured {
		return string(result.Structured), result.IsError
	}
	return strings.Join(text, "\n"), result.IsError
}
