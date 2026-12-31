package settlement

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// toolState tracks a tool invocation's canonical identity and finality within one turn.
type toolState struct {
	parentID   string // Root script ID, retained across steering.
	parentName string // Root script tool name.
	server     string // Canonical MCP server, empty without unambiguous identity.
	tool       string // Canonical name, or the original wire name when not qualified.
	settled    bool   // Whether the terminal progress event has been emitted.
	background bool   // Whether a native receipt moved the invocation to the background.
}

// nested routes child observations to the script without settling or backgrounding it.
func (s toolState) nested(progress []execution.Progress) []execution.Progress {
	if s.parentID == "" || len(progress) == 0 {
		return progress
	}
	p := progress[0]
	// A background receipt leaves the child pending until its native completion.
	if p.Background {
		return nil
	}
	child := execution.NestedTool{
		ID:      p.ToolID,
		Name:    p.Tool,
		Command: p.Subject,
		Done:    p.Kind == execution.ToolResult,
		Failed:  p.Failed,
		Output:  p.ToolOutput,
		Raw:     p.Text,
	}
	return []execution.Progress{
		{
			Kind:   execution.ToolCall,
			ToolID: s.parentID,
			Tool:   s.parentName,
			NestedTools: execution.NestedTools{
				child,
			},
			Background: false,
			ToolServer: "",
			Text:       "",
			ToolOutput: "",
			Subject:    "",
			Args:       nil,
			Failed:     false,
		},
	}
}

// resolve prefers explicit extension identity over an already known or wire-derived identity.
func (s toolState) resolve(name string, details toolDetails) toolState {
	if details.Server != "" && details.Tool != "" {
		s.server, s.tool = details.Server, details.Tool
	} else if s.server == "" {
		if fallback := toolStateFromName(name); fallback.server != "" || s.tool == "" {
			s.server, s.tool = fallback.server, fallback.tool
		}
	}
	return s
}

// toolStateFromName resolves a Pi wire name only when there is a unique server/tool split.
func toolStateFromName(name string) toolState {
	const (
		mcpPrefix = "mcp__"
		separator = "__"
	)
	if rest, ok := strings.CutPrefix(name, mcpPrefix); ok {
		// Check overlapping separators too: a run of three underscores can split in two ways.
		if at := strings.Index(rest, separator); at > 0 && at == strings.LastIndex(rest, separator) {
			if tool := rest[at+len(separator):]; tool != "" {
				return toolState{
					parentID:   "",
					parentName: "",
					server:     rest[:at],
					tool:       tool,
					settled:    false,
					background: false,
				}
			}
		}
	}
	return toolState{
		parentID:   "",
		parentName: "",
		server:     "",
		tool:       name,
		settled:    false,
		background: false,
	}
}

// toolOutput selects the result fields used for normalization without replacing the retained wire data.
type toolOutput struct {
	Content           jsontext.Value `json:"content"`           // Raw content blocks.
	Details           jsontext.Value `json:"details"`           // Optional Pi extension metadata and payload.
	StructuredContent jsontext.Value `json:"structuredContent"` // Optional top-level structured payload.
	IsError           bool           `json:"isError"`           // Failure reported by the result envelope.
}

// decodeDetails selects MCP extension metadata when Pi supplies it as an object.
func (r toolOutput) decodeDetails() toolDetails {
	var details toolDetails
	if r.Details.Kind() == jsontext.KindBeginObject && json.Unmarshal(r.Details, &details) == nil {
		return details
	}
	return toolDetails{}
}

// normalize unwraps the MCP extension's nested result without interpreting native application JSON.
func (r toolOutput) normalize(details toolDetails, mcp bool) (string, bool) {
	var nested toolOutput
	if mcp && r.StructuredContent.Kind() == jsontext.KindBeginObject &&
		json.Unmarshal(r.StructuredContent, &nested, json.RejectUnknownMembers(true)) == nil &&
		nested.Details.Kind() == jsontext.KindInvalid && isMCPContent(nested.Content) {
		// If MCP produced no textual payload, Pi can still provide an outer diagnostic.
		if output := nested.payload(toolDetails{}); output != "" {
			return output, r.IsError || nested.IsError
		}
		r.StructuredContent = nil
		r.IsError = r.IsError || nested.IsError
	}
	return r.payload(details), r.IsError
}

// isMCPContent checks the array and block discriminators that identify an MCP result envelope.
func isMCPContent(raw jsontext.Value) bool {
	if raw.Kind() != jsontext.KindBeginArray {
		return false
	}
	var blocks []struct {
		Type string `json:"type"` // MCP content block discriminator.
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return false
	}
	for _, block := range blocks {
		if block.Type == "" {
			return false
		}
	}
	return true
}

// payload prefers structured content, then an extension error, then the wire-ordered text blocks.
func (r toolOutput) payload(details toolDetails) string {
	if kind := r.StructuredContent.Kind(); kind != jsontext.KindInvalid && kind != jsontext.KindNull {
		return string(r.StructuredContent)
	}
	if kind := details.StructuredContent.Kind(); kind != jsontext.KindInvalid && kind != jsontext.KindNull {
		return string(details.StructuredContent)
	}
	if kind := details.Error.Kind(); kind != jsontext.KindInvalid && kind != jsontext.KindNull {
		var text string
		if kind != jsontext.KindString || json.Unmarshal(details.Error, &text) != nil {
			return string(details.Error)
		}
		if text != "" {
			return text
		}
	}
	return toolContentText(r.Content)
}

// toolContentText joins the text blocks of native tool output in wire order.
func toolContentText(raw jsontext.Value) string {
	var blocks []struct {
		Type string `json:"type"` // Pi content block kind.
		Text string `json:"text"` // Payload of a text block.
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if b.Type == blockText {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// toolDetails contains the MCP extension's normalized identity and optional result fields.
type toolDetails struct {
	Server            string         `json:"server"`            // Native MCP server name when supplied.
	Tool              string         `json:"tool"`              // Native MCP tool name when supplied.
	StructuredContent jsontext.Value `json:"structuredContent"` // Structured result forwarded by the extension.
	Error             jsontext.Value `json:"error"`             // Error detail supplied by the extension.
}
