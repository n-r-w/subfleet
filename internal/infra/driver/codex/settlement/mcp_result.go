package settlement

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/n-r-w/subfleet/internal/pkg/toolresult"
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

// mergeMCPFailure keeps distinct native and decoded diagnostic lines without copying the raw envelope.
func mergeMCPFailure(native, output string) string {
	// Unwrap only a standalone error so foreign structured results keep any other data.
	decoded := cmp.Or(toolresult.ErrorMessage(output, json.RejectUnknownMembers(true)), output)
	seen := make(map[string]struct{})
	var lines []string
	for _, cause := range []string{native, decoded} {
		for line := range strings.SplitSeq(cause, "\n") {
			line = strings.TrimSpace(line)
			if _, duplicate := seen[line]; line == "" || duplicate {
				continue
			}
			seen[line] = struct{}{}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
