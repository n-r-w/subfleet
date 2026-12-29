//go:build !integration

package transcript

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestManagedToolMerge preserves invocation input through a background marker and folds terminal corrections.
func TestManagedToolMerge(t *testing.T) {
	t.Parallel()
	// Arrange invocation and background observations with distinct input and timestamps.
	start := time.Unix(1, 0)
	invocation := managedToolFact(4, start, execution.ToolCall)
	invocation.Item.Tool, invocation.Item.ToolServer = "search", "example"
	invocation.Item.ToolSubject, invocation.Item.Text = "original subject", "invocation text"
	invocation.Item.ToolArgs = map[string]any{"query": "original"}
	marker := managedToolFact(8, start.Add(time.Second), execution.ToolCall)
	marker.Item.ToolBackground = true
	marker.Item.Text = "background confirmation"
	marker.Item.ToolSubject, marker.Item.ToolArgs = "confirmation", map[string]any{}

	// Act by folding the marker and assert it does not replace the input.
	pending := invocation.Merge(&marker)
	require.Equal(t, invocation.Item.ToolArgs, pending.Item.ToolArgs)
	require.Equal(t, invocation.Item.ToolSubject, pending.Item.ToolSubject)
	require.True(t, pending.CompletedAt.IsNone())

	// Act by applying a terminal result that explicitly replaces the input with an empty map.
	result := managedToolFact(12, start.Add(2*time.Second), execution.ToolResult)
	result.Item.Text, result.Item.ToolOutput, result.Item.Diagnostic = "raw", "display", "failed"
	result.Item.ToolArgs, result.Item.Delta, result.Item.ToolFailed = map[string]any{}, true, true
	settled := pending.Merge(&result)

	// Assert canonical identity, sticky background, and terminal state independent of invocation text.
	require.Equal(t, invocation.Cursor, settled.Cursor)
	require.Equal(t, start, settled.CreatedAt)
	require.Equal(t, result.CreatedAt, settled.CompletedAt.MustGet())
	require.Equal(t, result.Kind, settled.Kind)
	require.Equal(t, invocation.Item.Tool, settled.Item.Tool)
	require.Equal(t, invocation.Item.ToolServer, settled.Item.ToolServer)
	require.True(t, settled.Item.ToolBackground)
	require.Equal(t, map[string]any{}, settled.Item.ToolArgs)
	require.Empty(t, settled.Item.ToolSubject)
	require.Equal(t, "raw", settled.Item.Text)
	require.Equal(t, "display", settled.Item.ToolOutput)
	require.Equal(t, "failed", settled.Item.Diagnostic)
	require.True(t, settled.Item.ToolFailed)
	require.False(t, settled.Item.Delta)
	require.Equal(t, map[string]any{"query": "original"}, invocation.Item.ToolArgs)

	// Act with a continuation that supplies raw text only and then a full successful correction.
	delta := result
	delta.Cursor, delta.CreatedAt = 14, start.Add(3*time.Second)
	delta.Item.ToolArgs, delta.Item.Text, delta.Item.ToolOutput = nil, " continued", ""
	continued := settled.Merge(&delta)
	correction := delta
	correction.Item.Text, correction.Item.Diagnostic = "corrected", ""
	correction.Item.Delta, correction.Item.ToolFailed = false, false
	corrected := continued.Merge(&correction)

	// Assert normalized output follows raw deltas, and a full result replaces stale text and failure.
	require.Equal(t, "raw continued", continued.Item.Text)
	require.Equal(t, "display continued", continued.Item.ToolOutput)
	require.Equal(t, map[string]any{}, continued.Item.ToolArgs)
	require.Equal(t, "corrected", corrected.Item.Text)
	require.Empty(t, corrected.Item.ToolOutput)
	require.Empty(t, corrected.Item.Diagnostic)
	require.False(t, corrected.Item.ToolFailed)
}

// TestManagedToolMergeStartAndCompletion separates earliest-fact identity from terminal timing.
func TestManagedToolMergeStartAndCompletion(t *testing.T) {
	t.Parallel()
	// Arrange an isolated result whose activity exposes a paired start and explicit terminal time.
	result := managedToolFact(7, time.Unix(2, 0), execution.ToolResult)
	result.CompletedAt = mo.Some(time.Unix(3, 0))
	earlier := managedToolFact(3, time.Unix(1, 0), execution.ToolCall)

	// Act by initializing from an isolated result and then merging an earlier-cursor observation.
	var empty ManagedTool
	isolated := empty.Merge(&result)
	merged := isolated.Merge(&earlier)

	// Assert absent arguments stay absent and completion is not reset by a call observation.
	require.Nil(t, isolated.Item.ToolArgs)
	require.Equal(t, result.CompletedAt, isolated.CompletedAt)
	require.Equal(t, earlier.Cursor, merged.Cursor)
	require.Equal(t, earlier.CreatedAt, merged.CreatedAt)
	require.Equal(t, result.CompletedAt, merged.CompletedAt)
}

// managedToolFact creates a native tool observation at a durable cursor with no payload.
func managedToolFact(cursor int64, stamp time.Time, kind execution.OutputKind) ManagedTool {
	return ManagedTool{
		Cursor:      cursor,
		CreatedAt:   stamp,
		CompletedAt: mo.None[time.Time](),
		Kind:        execution.EventKind(kind),
		Item:        chat.Item{},
	}
}
