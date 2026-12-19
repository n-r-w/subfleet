// Package updates parses ACP session/update notifications and coalesces streaming chunks.
package updates

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

// ACP session/update discriminator values.
const (
	KindAgentMessageChunk = "agent_message_chunk"
	KindAgentThoughtChunk = "agent_thought_chunk"
	KindToolCall          = "tool_call"
	KindToolCallUpdate    = "tool_call_update"
	KindUsageUpdate       = "usage_update"
	KindCommands          = "available_commands_update"
)

// ACP tool_call / tool_call_update terminal status values.
const (
	StatusCompleted = "completed"
	StatusFailed    = "failed"
)

// ToolCallPayload holds decoded tool_call fields for optional profile normalization.
type ToolCallPayload struct {
	ToolID  string
	Tool    string
	Subject string
	Args    map[string]any
	Raw     jsontext.Value
}

// ToolNormalizer allows a profile to normalize vendor-specific tool payloads.
type ToolNormalizer func(ToolCallPayload) ToolCallPayload

// ToolResultNormalizer allows a profile to normalize structured rawOutput values before formatting ToolResult.Text.
type ToolResultNormalizer func(jsontext.Value) string

// BlockFilter inspects a coalesced text or thinking block and returns whether to emit it.
type BlockFilter func(kind execution.OutputKind, text string) (filtered string, keep bool)

// BlockFilterFactory constructs a fresh turn-scoped BlockFilter on initialization and turn reset.
type BlockFilterFactory func() BlockFilter

// Event summarizes the outputs and control signals derived from one session/update frame.
type Event struct {
	Outputs      []execution.Progress
	StepBoundary bool
}

// toolState tracks merged per-call metadata and whether a terminal ToolResult was already emitted.
type toolState struct {
	name          string
	subject       string
	updatedArgs   map[string]any
	rawOutput     string
	contentOutput string
	settled       bool
}

// Coalescer buffers contiguous streaming chunks and tracks active tool metadata for one turn.
type Coalescer struct {
	StreamChunks    bool
	StreamPrefix    func(string) int
	streamed        int
	normalize       ToolNormalizer
	normalizeResult ToolResultNormalizer
	newFilter       BlockFilterFactory
	filter          BlockFilter
	bufKind         execution.OutputKind
	buf             strings.Builder
	answers         []string
	tools           map[string]*toolState
	commands        map[string]map[string]bool
}

// NewCoalescer creates a turn-scoped streaming update coalescer.
func NewCoalescer(
	normalize ToolNormalizer,
	normalizeResult ToolResultNormalizer,
	newFilter BlockFilterFactory,
) *Coalescer {
	var filter BlockFilter
	if newFilter != nil {
		filter = newFilter()
	}
	return &Coalescer{
		StreamChunks:    false,
		StreamPrefix:    nil,
		streamed:        0,
		normalize:       normalize,
		normalizeResult: normalizeResult,
		newFilter:       newFilter,
		filter:          filter,
		bufKind:         "",
		buf:             strings.Builder{},
		answers:         nil,
		tools:           make(map[string]*toolState),
		commands:        make(map[string]map[string]bool),
	}
}

// Reset clears turn-scoped buffers, filter state, and accumulated response text for a new turn.
func (c *Coalescer) Reset() {
	c.answers = nil
	c.PrepareRetry()
}

// PrepareRetry resets active chunk buffers, tool tracking, and block filter while preserving accumulated turn text.
func (c *Coalescer) PrepareRetry() {
	c.bufKind = ""
	c.buf.Reset()
	c.streamed = 0
	clear(c.tools)
	if c.newFilter != nil {
		c.filter = c.newFilter()
	} else {
		c.filter = nil
	}
}

// AccumulatedText returns all emitted assistant text blocks joined by newlines.
func (c *Coalescer) AccumulatedText() string {
	return strings.Join(c.answers, "\n")
}

// LastAnswer returns the most recently completed assistant text block.
func (c *Coalescer) LastAnswer() string {
	if len(c.answers) == 0 {
		return ""
	}
	return c.answers[len(c.answers)-1]
}

// Flush emits any buffered text or thinking block and resets the active buffer.
func (c *Coalescer) Flush() []execution.Progress {
	if c.bufKind == "" || c.buf.Len() == 0 {
		c.bufKind = ""
		c.buf.Reset()
		return nil
	}
	streamed := c.streamed
	c.streamed = 0
	kind := c.bufKind
	text := c.buf.String()
	c.bufKind = ""
	c.buf.Reset()
	if c.filter != nil {
		filtered, keep := c.filter(kind, text)
		if !keep {
			return nil
		}
		text = filtered
	}
	if kind == execution.Text {
		c.answers = append(c.answers, text)
	}
	if streamed >= len(text) {
		return nil
	}
	return chunk(kind, text[streamed:])
}

func chunk(kind execution.OutputKind, text string) []execution.Progress {
	return []execution.Progress{{
		Kind:    kind,
		Text:    text,
		Tool:    "",
		ToolID:  "",
		Subject: "",
		Args:    nil,
		Failed:  false,
	}}
}

// sessionUpdateParams is the wire envelope of ACP session/update notifications.
type sessionUpdateParams struct {
	SessionID string         `json:"sessionId"`
	Update    jsontext.Value `json:"update"`
}

// updateBody extracts the common fields of ACP session/update variants.
type updateBody struct {
	Commands []struct {
		Name string `json:"name"`
	} `json:"availableCommands"`
	SessionUpdate string         `json:"sessionUpdate"`
	Content       jsontext.Value `json:"content"`
	ToolCallID    string         `json:"toolCallId"`
	Title         string         `json:"title"`
	Kind          string         `json:"kind"`
	Status        string         `json:"status"`
	RawInput      jsontext.Value `json:"rawInput"`
	RawOutput     jsontext.Value `json:"rawOutput"`
}

// textContent represents an ACP content block carrying text.
type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Commands returns a stable replacement inventory scoped to a native session.
func (c *Coalescer) Commands(id string) []string { return slices.Sorted(maps.Keys(c.commands[id])) }

// IsCommand checks the latest native commands for this conversation, including setup notifications.
func (c *Coalescer) IsCommand(id, text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	name, slash := strings.CutPrefix(fields[0], "/")
	return slash && c.commands[id][name]
}

// Handle processes one session/update notification payload.
func (c *Coalescer) Handle(raw jsontext.Value, active bool) Event {
	var params sessionUpdateParams
	if err := json.Unmarshal(raw, &params); err != nil || len(params.Update) == 0 {
		return Event{
			Outputs:      nil,
			StepBoundary: false,
		}
	}
	var body updateBody
	if err := json.Unmarshal(params.Update, &body); err != nil {
		return Event{
			Outputs:      nil,
			StepBoundary: false,
		}
	}
	if body.SessionUpdate == KindCommands {
		commands := make(map[string]bool, len(body.Commands))
		for _, command := range body.Commands {
			commands[command.Name] = true
		}
		c.commands[params.SessionID] = commands
	}
	if !active {
		return Event{}
	}

	switch body.SessionUpdate {
	case KindAgentMessageChunk:
		return Event{
			Outputs:      c.appendChunk(execution.Text, extractTextContent(body.Content)),
			StepBoundary: false,
		}
	case KindAgentThoughtChunk:
		return Event{
			Outputs:      c.appendChunk(execution.Thinking, extractTextContent(body.Content)),
			StepBoundary: false,
		}
	case KindToolCall, KindToolCallUpdate:
		return Event{
			Outputs:      c.handleToolCall(body, params.Update),
			StepBoundary: false,
		}
	case KindUsageUpdate:
		return Event{
			Outputs:      c.Flush(),
			StepBoundary: true,
		}
	default:
		return Event{
			Outputs:      nil,
			StepBoundary: false,
		}
	}
}

// appendChunk appends text to the active buffer, flushing first on kind transitions.
func (c *Coalescer) appendChunk(kind execution.OutputKind, text string) []execution.Progress {
	if text == "" {
		return nil
	}
	var flushed []execution.Progress
	if c.bufKind != "" && c.bufKind != kind {
		flushed = c.Flush()
	}
	c.bufKind = kind
	c.buf.WriteString(text)
	if c.StreamChunks {
		unsent := c.buf.String()[c.streamed:]
		n := len(unsent)
		if kind == execution.Text && c.StreamPrefix != nil {
			n = c.StreamPrefix(unsent)
		}
		if n > 0 {
			flushed = append(flushed, chunk(kind, unsent[:n])...)
			c.streamed += n
		}
	}
	return flushed
}

// handleToolCall publishes the initial call immediately and its merged result once at settlement.
func (c *Coalescer) handleToolCall(body updateBody, raw jsontext.Value) []execution.Progress {
	// A patch can arrive after its turn settled. Only a call in this turn owns the result.
	if body.SessionUpdate == KindToolCallUpdate && c.tools[body.ToolCallID] == nil {
		return nil
	}
	payload := c.toolPayload(body, raw)
	st := c.mergeToolState(body, payload)
	var out []execution.Progress
	if body.SessionUpdate == KindToolCall {
		out = append(c.Flush(), execution.Progress{
			Kind:    execution.ToolCall,
			Text:    "",
			Tool:    payload.Tool,
			ToolID:  payload.ToolID,
			Subject: payload.Subject,
			Args:    payload.Args,
			Failed:  false,
		})
	}
	if !isTerminalStatus(body.Status) || st.settled {
		return out
	}
	st.settled = true
	if body.SessionUpdate == KindToolCallUpdate {
		out = c.Flush()
	}
	subject := ""
	if st.updatedArgs != nil {
		subject = st.subject
	}
	return append(out, execution.Progress{
		Kind:    execution.ToolResult,
		Text:    cmp.Or(st.rawOutput, st.contentOutput),
		Tool:    st.name,
		ToolID:  payload.ToolID,
		Subject: subject,
		Args:    st.updatedArgs,
		Failed:  body.Status == StatusFailed,
	})
}

// toolPayload applies the same profile rules to initial and refined arguments.
func (c *Coalescer) toolPayload(body updateBody, raw jsontext.Value) ToolCallPayload {
	payload := ToolCallPayload{
		ToolID:  body.ToolCallID,
		Tool:    cmp.Or(body.Title, body.Kind),
		Subject: "",
		Args:    common.ToolArguments(body.RawInput),
		Raw:     raw,
	}
	if body.SessionUpdate == KindToolCallUpdate && payload.Args == nil {
		if payload.Tool == "" {
			return payload
		}
		if existing := c.tools[body.ToolCallID]; existing != nil {
			payload.Subject = existing.subject
		}
	}
	if c.normalize != nil {
		payload = c.normalize(payload)
	}
	if payload.Subject == "" {
		payload.Subject = common.DefaultToolSubject(payload.Args)
	}
	return payload
}

// mergeToolState applies the supplied fields to the tracked state for one toolCallId.
func (c *Coalescer) mergeToolState(body updateBody, payload ToolCallPayload) *toolState {
	st := c.tools[payload.ToolID]
	if st == nil {
		st = &toolState{}
		if payload.ToolID != "" {
			c.tools[payload.ToolID] = st
		}
	}
	if payload.Tool != "" {
		st.name = payload.Tool
	}
	if body.SessionUpdate == KindToolCall {
		st.subject = payload.Subject
	} else if payload.Args != nil {
		// ACP patches replace the whole input, even when the new object is empty.
		st.updatedArgs = payload.Args
		st.subject = payload.Subject
	}
	if len(body.RawOutput) != 0 && body.RawOutput.Kind() != jsontext.KindNull {
		st.rawOutput = c.formatRawOutput(body.RawOutput)
	}
	if len(body.Content) != 0 && body.Content.Kind() != jsontext.KindNull {
		st.contentOutput = extractContentText(body.Content)
	}
	return st
}

// formatRawOutput applies an optional profile result normalizer before falling back to extractJSONText.
func (c *Coalescer) formatRawOutput(rawOutput jsontext.Value) string {
	if c.normalizeResult != nil {
		if normalized := c.normalizeResult(rawOutput); normalized != "" {
			return normalized
		}
	}
	return extractJSONText(rawOutput)
}

// isTerminalStatus reports whether an ACP tool call status represents completion or failure.
func isTerminalStatus(status string) bool {
	return status == StatusCompleted || status == StatusFailed
}

// extractTextContent reads text from an ACP content block object.
func extractTextContent(raw jsontext.Value) string {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return ""
	}
	var block textContent
	if err := json.Unmarshal(raw, &block); err != nil {
		return ""
	}
	return block.Text
}

// extractJSONText returns a string value directly or the raw JSON text for structured values.
func extractJSONText(raw jsontext.Value) string {
	if len(raw) == 0 || raw.Kind() == jsontext.KindNull {
		return ""
	}
	if raw.Kind() == jsontext.KindString {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s
		}
	}
	return strings.TrimSpace(string(raw))
}

// isPlain reports whether a content block carries only text, including untyped text blocks.
func (b textContent) isPlain() bool {
	const plain = "text"
	return b.Type == "" || b.Type == plain
}

// extractContentText joins plain text but keeps the whole payload when flattening would lose fields.
func extractContentText(raw jsontext.Value) string {
	const wrapped = "content"
	if raw.Kind() == jsontext.KindBeginObject {
		var block textContent
		if err := json.Unmarshal(raw, &block, json.RejectUnknownMembers(true)); err != nil || !block.isPlain() {
			return string(raw)
		}
		return block.Text
	}
	var items []struct {
		textContent
		Content textContent `json:"content"`
	}
	if err := json.Unmarshal(raw, &items, json.RejectUnknownMembers(true)); err != nil {
		return string(raw)
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		switch {
		case item.isPlain() && item.Content == (textContent{}):
			if item.Text != "" {
				parts = append(parts, item.Text)
			}
		case (item.Type == wrapped || item.Type == "") && item.Text == "" && item.Content.isPlain():
			if item.Content.Text != "" {
				parts = append(parts, item.Content.Text)
			}
		default:
			return string(raw)
		}
	}
	return strings.Join(parts, "\n")
}
