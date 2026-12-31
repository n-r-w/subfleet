// Package updates parses ACP session/update notifications and coalesces streaming chunks.
package updates

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"

	"github.com/samber/mo"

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

// ToolNormalizer allows a profile to normalize vendor-specific tool payloads.
type ToolNormalizer func(ToolCallPayload) ToolCallPayload

// ToolResultPayload gives the result normalizer raw output and MCP evidence.
type ToolResultPayload struct {
	// MCP records profile evidence that the invocation belongs to MCP.
	MCP bool
	// Raw is the most recently supplied rawOutput JSON.
	Raw jsontext.Value
}

// ToolResultNormalizer allows a profile to interpret its native rawOutput payloads.
type ToolResultNormalizer func(ToolResultPayload) NormalizedToolResult

// NormalizedToolResult carries a profile's interpretation without exposing its wire format.
type NormalizedToolResult struct {
	// Text retains the diagnostic evidence, or falls back to the standard ACP raw text when empty.
	Text string
	// Output is the optional unwrapped payload.
	Output string
	// Failed records an additional tool-level failure independent of the ACP status.
	Failed bool
}

// BlockFilter inspects a coalesced text or thinking block and returns whether to emit it.
type BlockFilter func(kind execution.OutputKind, text string) (filtered string, keep bool)

// BlockFilterFactory constructs a fresh turn-scoped BlockFilter on initialization and turn reset.
type BlockFilterFactory func() BlockFilter

// AvailableCommand describes one slash command advertised by an ACP available_commands_update notification.
type AvailableCommand struct {
	// Name is the slash command name without a leading slash.
	Name string
	// Description is the human-readable summary advertised by the ACP backend.
	Description string
}

// Event summarizes the outputs and control signals derived from one session/update frame.
type Event struct {
	// Outputs lists progress events emitted by this notification in order.
	Outputs []execution.Progress
	// PriorTurns holds optional prior-turn offsets parallel to Outputs for delayed tool results.
	PriorTurns []int64
	// StepBoundary reports a delegated usage step boundary.
	StepBoundary bool
	// Closed identifies a managed prose block ending before Outputs; empty text means no replacement.
	Closed mo.Option[execution.Progress]
}

// PriorTurn returns the prior-turn offset for Outputs[i], or 0 when attributed to the current turn.
func (e Event) PriorTurn(i int) int64 {
	if i < 0 || i >= len(e.PriorTurns) {
		return 0
	}
	return e.PriorTurns[i]
}

// Coalescer buffers contiguous streaming chunks and tracks active tool metadata for one turn.
type Coalescer struct {
	// StreamChunks enables incremental deltas and explicit block closure for managed output.
	StreamChunks bool
	// StreamPrefix optionally bounds how many leading bytes of buffered text may stream early.
	StreamPrefix func(string) int
	// streamed counts how many bytes of the active buffer have already been emitted.
	streamed int
	// normalize optionally adapts vendor-specific tool_call payloads.
	normalize ToolNormalizer
	// normalizeResult optionally interprets a profile's native rawOutput payload.
	normalizeResult ToolResultNormalizer
	// newFilter constructs a fresh block filter when starting or retrying a turn.
	newFilter BlockFilterFactory
	// filter is the active turn-scoped block filter.
	filter BlockFilter
	// bufKind is the output kind currently buffered in buf.
	bufKind execution.OutputKind
	// buf accumulates contiguous chunks of bufKind until flushed.
	buf strings.Builder
	// answers records completed assistant text blocks emitted during the turn.
	answers []string
	// tools maps active turn toolCallId values to merged metadata and settlement state.
	tools map[string]*toolState
	// commands caches advertised slash command descriptions keyed by session ID and command name.
	commands map[string]map[string]string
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
		commands:        make(map[string]map[string]string),
	}
}

// ResetFilter replaces only the active block filter without touching buffers, answers, or tool state.
func (c *Coalescer) ResetFilter() {
	if c.newFilter != nil {
		c.filter = c.newFilter()
	} else {
		c.filter = nil
	}
}

// PrepareRetry resets active chunk buffers, current-turn tool tracking, and block filter while preserving
// accumulated turn text and unfinished tool calls inherited from an earlier turn across a steer.
func (c *Coalescer) PrepareRetry() {
	c.bufKind = ""
	c.buf.Reset()
	c.streamed = 0
	for id, st := range c.tools {
		if st.settled || st.priorTurns == 0 {
			delete(c.tools, id)
		}
	}
	c.ResetFilter()
}

// Reset clears turn-scoped buffers, tool tracking, filter state, and accumulated response text for a new turn.
func (c *Coalescer) Reset() {
	c.answers = nil
	c.bufKind = ""
	c.buf.Reset()
	c.streamed = 0
	clear(c.tools)
	c.ResetFilter()
}

// ResetForSteer resets text buffers, accumulated answers, and the block filter across a delegated steer
// while keeping unfinished tool calls correlated to their originating prompt.
func (c *Coalescer) ResetForSteer() {
	c.answers = nil
	c.bufKind = ""
	c.buf.Reset()
	c.streamed = 0
	for id, st := range c.tools {
		if st.settled {
			delete(c.tools, id)
			continue
		}
		st.priorTurns++
	}
	c.ResetFilter()
}

// AnswerCount reports how many completed assistant text blocks have accumulated in the active turn.
func (c *Coalescer) AnswerCount() int {
	return len(c.answers)
}

// AccumulatedText returns all emitted assistant text blocks joined by newlines.
func (c *Coalescer) AccumulatedText() string {
	return strings.Join(c.answers, "\n")
}

// PeekOpenText returns unfinished raw assistant text in the active prose buffer without flushing.
func (c *Coalescer) PeekOpenText() string {
	if c.bufKind != execution.Text || c.buf.Len() == 0 {
		return ""
	}
	return c.buf.String()
}

// AccumulatedTextFrom returns emitted assistant text blocks from index start onward, joined by newlines.
func (c *Coalescer) AccumulatedTextFrom(start int) string {
	if start <= 0 {
		return c.AccumulatedText()
	}
	if start >= len(c.answers) {
		return ""
	}
	return strings.Join(c.answers[start:], "\n")
}

// LastAnswer returns the most recently completed assistant text block.
func (c *Coalescer) LastAnswer() string {
	if len(c.answers) == 0 {
		return ""
	}
	return c.answers[len(c.answers)-1]
}

// Flush emits any buffered text or thinking suffix and resets the active buffer.
func (c *Coalescer) Flush() []execution.Progress {
	streamed := c.streamed
	kind, text := c.finishBlock()
	if streamed >= len(text) {
		return nil
	}
	return []execution.Progress{prose(kind, text[streamed:])}
}

// finishBlock filters and records the complete buffered answer before resetting its state.
func (c *Coalescer) finishBlock() (kind execution.OutputKind, text string) {
	kind, text = c.bufKind, c.buf.String()
	c.bufKind, c.streamed = "", 0
	c.buf.Reset()
	if kind == "" || text == "" {
		return kind, ""
	}
	if c.filter != nil {
		filtered, keep := c.filter(kind, text)
		if !keep {
			return kind, ""
		}
		text = filtered
	}
	if kind == execution.Text {
		c.answers = append(c.answers, text)
	}
	return kind, text
}

// CloseStreamedBlock closes managed prose, replacing the whole block only when the streamed text differs.
func (c *Coalescer) CloseStreamedBlock() mo.Option[execution.Progress] {
	if !c.StreamChunks || c.bufKind == "" {
		return mo.None[execution.Progress]()
	}
	streamed := c.buf.String()[:c.streamed]
	kind, text := c.finishBlock()
	if streamed == text {
		text = ""
	}
	return mo.Some(prose(kind, text))
}

// prose constructs text or thinking progress for a chunk or full block.
func prose(kind execution.OutputKind, text string) execution.Progress {
	return execution.Progress{
		NestedTools: nil,
		Background:  false,
		Kind:        kind,
		ToolServer:  "",
		ToolOutput:  "",
		Text:        text,
		Tool:        "",
		ToolID:      "",
		Subject:     "",
		Args:        nil,
		Failed:      false,
	}
}

// sessionUpdateParams is the wire envelope of ACP session/update notifications.
type sessionUpdateParams struct {
	// SessionID identifies the session that produced the update.
	SessionID string `json:"sessionId"`
	// Update holds the raw JSON update variant payload.
	Update jsontext.Value `json:"update"`
}

// updateBody extracts the common fields of ACP session/update variants.
type updateBody struct {
	// Commands carries the replacement slash command inventory for available_commands_update.
	Commands []struct {
		// Name is the slash command name without a leading slash.
		Name string `json:"name"`
		// Description is the optional human-readable command summary.
		Description string `json:"description"`
	} `json:"availableCommands"`
	// SessionUpdate is the ACP update variant discriminator.
	SessionUpdate string `json:"sessionUpdate"`
	// Content carries the content block or array for message, thought, or tool updates.
	Content jsontext.Value `json:"content"`
	// ToolCallID identifies the tool invocation for tool_call and tool_call_update.
	ToolCallID string `json:"toolCallId"`
	// Title is the human-readable tool title when supplied.
	Title string `json:"title"`
	// Kind is the coarse tool category fallback when Title is empty.
	Kind string `json:"kind"`
	// Status tracks tool invocation lifecycle (for example, in_progress, completed, failed).
	Status string `json:"status"`
	// RawInput carries the raw JSON tool arguments.
	RawInput jsontext.Value `json:"rawInput"`
	// RawOutput carries the raw JSON tool output.
	RawOutput jsontext.Value `json:"rawOutput"`
}

// textContent represents an ACP content block carrying text.
type textContent struct {
	// Type is the ACP content block discriminator (empty or "text" for plain text).
	Type string `json:"type"`
	// Text holds the block's text payload.
	Text string `json:"text"`
}

// ResetCommands discards inventories from an unsuccessful session handshake.
func (c *Coalescer) ResetCommands() {
	clear(c.commands)
}

// Commands returns nil until the session advertises its first inventory, which may be empty.
func (c *Coalescer) Commands(id string) []AvailableCommand {
	if c.commands[id] == nil {
		return nil
	}
	names := slices.Sorted(maps.Keys(c.commands[id]))
	out := make([]AvailableCommand, 0, len(names))
	for _, name := range names {
		out = append(out, AvailableCommand{
			Name:        name,
			Description: c.commands[id][name],
		})
	}
	return out
}

// IsCommand checks the latest native commands for this conversation, including setup notifications.
func (c *Coalescer) IsCommand(id, text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	name, slash := strings.CutPrefix(fields[0], "/")
	if !slash {
		return false
	}
	_, ok := c.commands[id][name]
	return ok
}

// Handle processes one session/update notification payload.
func (c *Coalescer) Handle(raw jsontext.Value, active bool) Event {
	var params sessionUpdateParams
	if err := json.Unmarshal(raw, &params); err != nil || len(params.Update) == 0 {
		return Event{}
	}
	var body updateBody
	if err := json.Unmarshal(params.Update, &body); err != nil {
		return Event{}
	}
	if body.SessionUpdate == KindCommands {
		commands := make(map[string]string, len(body.Commands))
		for _, command := range body.Commands {
			commands[command.Name] = strings.TrimSpace(command.Description)
		}
		c.commands[params.SessionID] = commands
	}
	if !active {
		return Event{}
	}

	switch body.SessionUpdate {
	case KindAgentMessageChunk:
		return c.handleChunk(execution.Text, extractTextContent(body.Content))
	case KindAgentThoughtChunk:
		return c.handleChunk(execution.Thinking, extractTextContent(body.Content))
	case KindToolCall, KindToolCallUpdate:
		closed := mo.None[execution.Progress]()
		if body.SessionUpdate == KindToolCall {
			closed = c.CloseStreamedBlock()
		}
		outputs, priorTurns := c.handleToolCall(body, params.Update)
		return Event{
			Outputs:      outputs,
			PriorTurns:   priorTurns,
			StepBoundary: false,
			Closed:       closed,
		}
	case KindUsageUpdate:
		if c.StreamChunks {
			return Event{}
		}
		return Event{
			Outputs:      c.Flush(),
			PriorTurns:   nil,
			StepBoundary: true,
			Closed:       mo.None[execution.Progress](),
		}
	default:
		return Event{}
	}
}

// handleChunk closes managed prose at real text/thinking transitions, before the next kind streams.
func (c *Coalescer) handleChunk(kind execution.OutputKind, text string) Event {
	closed := mo.None[execution.Progress]()
	if text != "" && kind != c.bufKind {
		closed = c.CloseStreamedBlock()
	}
	return Event{
		Outputs:      c.appendChunk(kind, text),
		PriorTurns:   nil,
		StepBoundary: false,
		Closed:       closed,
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
			flushed = append(flushed, prose(kind, unsent[:n]))
			c.streamed += n
		}
	}
	return flushed
}

// handleToolCall publishes the initial call immediately and its merged result once at settlement.
func (c *Coalescer) handleToolCall(
	body updateBody, raw jsontext.Value,
) (outputs []execution.Progress, priorTurns []int64) {
	// A patch can arrive after its turn settled. Only a call in this turn owns the result.
	if body.SessionUpdate == KindToolCallUpdate && c.tools[body.ToolCallID] == nil {
		return nil, nil
	}
	payload := c.toolPayload(body, raw)
	st := c.mergeToolState(body, payload)
	var out []execution.Progress
	if body.SessionUpdate == KindToolCall {
		out = append(c.Flush(), execution.Progress{
			NestedTools: nil,
			Background:  false,
			ToolServer:  payload.ToolServer,
			ToolOutput:  "",
			Kind:        execution.ToolCall,
			Text:        "",
			Tool:        st.label(),
			ToolID:      payload.ToolID,
			Subject:     payload.Subject,
			Args:        payload.Args,
			Failed:      false,
		})
	}
	if !isTerminalStatus(body.Status) || st.settled {
		return out, nil
	}
	st.settled = true
	// A late tool result does not end a managed prose block already in progress.
	if body.SessionUpdate == KindToolCallUpdate && !c.StreamChunks {
		out = c.Flush()
	}
	subject := ""
	if st.updatedArgs != nil {
		subject = st.subject
	}
	result := c.formatRawOutput(st)
	text := cmp.Or(result.Text, st.contentOutput)
	output := result.Output
	if output == text {
		output = ""
	}
	out = append(out, execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  st.toolServer,
		ToolOutput:  output,
		Kind:        execution.ToolResult,
		Text:        text,
		Tool:        st.label(),
		ToolID:      payload.ToolID,
		Subject:     subject,
		Args:        st.updatedArgs,
		Failed:      body.Status == StatusFailed || result.Failed,
	})
	if st.priorTurns > 0 {
		prior := make([]int64, len(out))
		prior[len(out)-1] = st.priorTurns
		return out, prior
	}
	return out, nil
}

// toolPayload applies the same profile rules to initial and refined arguments.
func (c *Coalescer) toolPayload(body updateBody, raw jsontext.Value) ToolCallPayload {
	payload := ToolCallPayload{
		ToolID:     body.ToolCallID,
		Tool:       strings.TrimSpace(body.Title),
		ToolServer: "",
		MCP:        false,
		Subject:    "",
		Args:       common.ToolArguments(body.RawInput),
		Raw:        raw,
	}
	if body.SessionUpdate == KindToolCallUpdate {
		if existing := c.tools[body.ToolCallID]; existing != nil {
			payload.MCP = existing.mcp
		}
	}
	if c.normalize != nil {
		payload = c.normalize(payload)
	}
	if payload.Subject == "" {
		payload.Subject = common.DefaultToolSubject(payload.Args)
	}
	if !payload.MCP && body.SessionUpdate == KindToolCall {
		payload.resolveTitle()
	}
	return payload
}

// mergeToolState applies the supplied fields to the tracked state for one toolCallId.
func (c *Coalescer) mergeToolState(body updateBody, payload ToolCallPayload) *toolState {
	st := c.tools[payload.ToolID]
	if st == nil || (body.SessionUpdate == KindToolCall && st.priorTurns > 0) {
		st = &toolState{}
		if payload.ToolID != "" {
			c.tools[payload.ToolID] = st
		}
	}
	st.mergeIdentity(body, payload)
	if body.SessionUpdate == KindToolCall {
		st.subject = payload.Subject
	} else if payload.Args != nil {
		// ACP patches replace the whole input, even when the new object is empty.
		st.updatedArgs = payload.Args
		st.subject = payload.Subject
	}
	if len(body.RawOutput) != 0 && body.RawOutput.Kind() != jsontext.KindNull {
		st.rawOutput = body.RawOutput
	}
	if len(body.Content) != 0 && body.Content.Kind() != jsontext.KindNull {
		st.contentOutput = extractContentText(body.Content)
	}
	return st
}

// formatRawOutput fills in the default diagnostic text when the profile does not supply one.
func (c *Coalescer) formatRawOutput(st *toolState) NormalizedToolResult {
	var normalized NormalizedToolResult
	if c.normalizeResult != nil && len(st.rawOutput) != 0 {
		normalized = c.normalizeResult(ToolResultPayload{
			MCP: st.mcp,
			Raw: st.rawOutput,
		})
	}
	if normalized.Text == "" {
		normalized.Text = extractJSONText(st.rawOutput)
	}
	return normalized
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
