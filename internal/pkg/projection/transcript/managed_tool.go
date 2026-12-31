package transcript

import (
	"cmp"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// ManagedTool folds one logical tool. Callers group observations by identity and pass them in durable order.
type ManagedTool struct {
	// Cursor anchors the tool to its earliest observed fact.
	Cursor int64
	// CreatedAt retains the start time associated with that anchor.
	CreatedAt time.Time
	// CompletedAt records the most recent known terminal time.
	CompletedAt mo.Option[time.Time]
	// Kind identifies the latest observation.
	Kind execution.EventKind
	// Item carries the latest observation with its projected input and result.
	Item chat.Item
}

// Merge applies the next observation without modifying either input; argument maps are shared read-only.
func (tool *ManagedTool) Merge(next *ManagedTool) ManagedTool {
	// Child updates after script return do not replace the script result.
	if next.Kind == execution.EventKind(execution.ToolCall) && len(next.Item.NestedTools) > 0 &&
		tool.Kind == execution.EventKind(execution.ToolResult) {
		merged := *tool
		merged.Item.NestedTools = next.Item.NestedTools
		return merged
	}
	merged := *next
	if tool.Cursor != 0 && tool.Cursor < next.Cursor {
		merged.Cursor, merged.CreatedAt = tool.Cursor, tool.CreatedAt
	}
	if merged.CompletedAt.IsNone() {
		if next.Kind == execution.EventKind(execution.ToolResult) {
			merged.CompletedAt = mo.Some(next.CreatedAt)
		} else {
			merged.CompletedAt = tool.CompletedAt
		}
	}
	merged.Item.Tool = cmp.Or(next.Item.Tool, tool.Item.Tool)
	merged.Item.ToolServer = cmp.Or(next.Item.ToolServer, tool.Item.ToolServer)
	merged.Item.ToolBackground = tool.Item.ToolBackground || next.Item.ToolBackground
	// A background confirmation describes the running invocation, not replacement input.
	if next.Kind == execution.EventKind(execution.ToolCall) && next.Item.ToolBackground {
		merged.Item.ToolSubject = cmp.Or(tool.Item.ToolSubject, next.Item.ToolSubject)
		if tool.Item.ToolArgs != nil {
			merged.Item.ToolArgs = tool.Item.ToolArgs
		}
	} else if next.Item.ToolArgs == nil {
		merged.Item.ToolArgs = tool.Item.ToolArgs
		merged.Item.ToolSubject = cmp.Or(next.Item.ToolSubject, tool.Item.ToolSubject)
	}
	merged.appendBodyDelta(tool)
	merged.Item.Delta = false
	return merged
}

// appendBodyDelta joins body fragments without treating invocation text as result output.
func (tool *ManagedTool) appendBodyDelta(previous *ManagedTool) {
	result := tool.Kind == execution.EventKind(execution.ToolResult)
	if !tool.Item.Delta || (result && previous.Kind == execution.EventKind(execution.ToolCall)) {
		return
	}
	// Later result deltas may switch between raw and normalized output.
	if result && (tool.Item.ToolOutput != "" || previous.Item.ToolOutput != "") {
		tool.Item.ToolOutput = cmp.Or(previous.Item.ToolOutput, previous.Item.Text) +
			cmp.Or(tool.Item.ToolOutput, tool.Item.Text)
	}
	tool.Item.Text = previous.Item.Text + tool.Item.Text
}
