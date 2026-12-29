package updates

import (
	"cmp"
	"encoding/json/jsontext"
	"regexp"
	"strings"
)

// neutralTool labels an invocation until the peer supplies a name or meaningful category.
const neutralTool = "tool"

// ACP titles can be operation identifiers or descriptions of a single invocation.
var operationName = regexp.MustCompile(`^[[:alpha:]_][[:alnum:]_.-]*$`)

// ToolCallPayload holds decoded tool_call fields for optional profile normalization.
type ToolCallPayload struct {
	// ToolID is the peer-assigned toolCallId correlating updates and results.
	ToolID string
	// Tool is the normalized or peer-provided tool name.
	Tool string
	// ToolServer identifies the canonical MCP server when known.
	ToolServer string
	// MCP records profile evidence of an MCP invocation even without a known server.
	MCP bool
	// Subject is the brief target summary derived from tool arguments.
	Subject string
	// Args holds decoded tool invocation arguments.
	Args map[string]any
	// Raw preserves the raw JSON update body for profile-specific inspection.
	Raw jsontext.Value
}

// resolveTitle prefers a structured target and keeps descriptive titles out of the operation name.
func (p *ToolCallPayload) resolveTitle() {
	title := strings.TrimSpace(p.Tool)
	if operationName.MatchString(title) {
		p.Tool = title
		return
	}
	p.Tool = ""
	p.Subject = cmp.Or(p.Subject, title)
}

// toolState tracks merged per-call metadata and whether a terminal ToolResult was already emitted.
type toolState struct {
	// name is the latest known tool name for this toolCallId.
	name string
	// category retains a fallback when a later input identifies the title as a target.
	category string
	// toolServer is the latest known canonical MCP server for this toolCallId.
	toolServer string
	// mcp retains positive invocation evidence across partial updates.
	mcp bool
	// subject is the latest derived summary for this tool invocation.
	subject string
	// updatedArgs stores the most recent replacement rawInput object from updates.
	updatedArgs map[string]any
	// rawOutput stores the latest rawOutput until invocation metadata is complete.
	rawOutput jsontext.Value
	// contentOutput stores the extracted content fallback text when supplied.
	contentOutput string
	// settled reports whether a terminal ToolResult has already been emitted.
	settled bool
	// priorTurns counts how many delegated steering promotions elapsed since this call started.
	priorTurns int64
}

// mergeIdentity accepts stronger MCP evidence without letting a later label replace it.
func (st *toolState) mergeIdentity(body updateBody, payload ToolCallPayload) {
	if payload.ToolServer != "" {
		st.toolServer = payload.ToolServer
		st.name = payload.Tool
	} else if body.SessionUpdate == KindToolCall || (!st.mcp && payload.MCP && payload.Tool != "") {
		st.name = payload.Tool
	}
	st.mcp = st.mcp || payload.MCP || payload.ToolServer != ""
	if st.mcp {
		return
	}
	st.category = cmp.Or(st.category, toolCategory(body.Kind))
	// The initial title can precede the argument that identifies it as the target.
	if matchesTarget(st.name, payload.Subject) {
		st.name = ""
	}
}

// label uses a category only in the absence of a known name.
func (st *toolState) label() string {
	return cmp.Or(st.name, st.category, neutralTool)
}

// matchesTarget recognizes verbatim subjects and file names on either platform.
func matchesTarget(title, subject string) bool {
	return title != "" && (title == subject || strings.HasSuffix(subject, "/"+title) ||
		strings.HasSuffix(subject, `\`+title))
}

// toolCategory excludes the ACP catch-all, which carries no operation information.
func toolCategory(kind string) string {
	const other = "other"
	if kind == other {
		return ""
	}
	return kind
}
