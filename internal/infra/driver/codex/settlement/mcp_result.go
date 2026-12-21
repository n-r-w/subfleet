package settlement

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
)

// normalizeMCPResult extracts a display payload and the MCP failure flag from a native MCP result.
func normalizeMCPResult(raw jsontext.Value) (string, bool) {
	var result struct {
		Content []struct {
			Type string `json:"type"` // MCP content block kind.
			Text string `json:"text"` // Payload of a text block.
		} `json:"content"` // MCP content blocks in wire order.
		StructuredContent jsontext.Value `json:"structuredContent"` // Structured payload kept at wire precision.
		IsError           bool           `json:"isError"`           // MCP-level failure independent of native status.
	}
	if json.Unmarshal(raw, &result) != nil {
		return "", false
	}
	if kind := result.StructuredContent.Kind(); kind != jsontext.KindInvalid && kind != jsontext.KindNull {
		return string(result.StructuredContent), result.IsError
	}
	const textBlock = "text"
	parts := make([]string, 0, len(result.Content))
	for _, block := range result.Content {
		if block.Type == textBlock {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n"), result.IsError
}
