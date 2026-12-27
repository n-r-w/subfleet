//go:build !integration

package transcript

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestUnconditionalOrchestratorTokenOmission verifies recursive orchestrator_token omission on calls and results.
func TestUnconditionalOrchestratorTokenOmission(t *testing.T) {
	t.Parallel()

	// Arrange a non-workflow call, matched result, and orphan result carrying nested orchestrator_token fields.
	var p Projector
	nestedArgs := func(token string) map[string]any {
		return map[string]any{
			"orchestrator_token": token,
			"query":              "status",
			"nested": map[string]any{
				"orchestrator_token": token + "_nested",
				"keep":               "ok",
			},
			"items": []any{
				map[string]any{
					"orchestrator_token": token + "_slice",
					"name":               "item-1",
				},
			},
			"typed_items": []map[string]any{
				{
					"orchestrator_token": token + "_typed",
					"name":               "item-2",
				},
			},
		}
	}

	assertNoToken := func(args []ToolArgument, token string) {
		require.NotEmpty(t, args)
		for _, arg := range args {
			require.NotEqual(t, "orchestrator_token", arg.Key)
			require.NotContains(t, arg.Value, "orchestrator_token")
			require.NotContains(t, arg.Value, token)
		}
	}

	// Act 1: non-workflow OutputToolCall.
	callRes := p.Apply(makeToolEvent(
		1, 1, execution.ToolCall, "custom_tool", "tc-1", "", "", nestedArgs("sfo_call"), mo.None[bool](),
	))
	// Assert token is stripped at every nesting level.
	require.Len(t, callRes.Patches, 1)
	assertNoToken(callRes.Patches[0].Entry.ToolArgs, "sfo_call")

	// Act 2: matched OutputToolResult refining args with another token.
	matchedRes := p.Apply(makeToolEvent(
		2, 1, execution.ToolResult, "custom_tool", "tc-1", "", "done", nestedArgs("sfo_matched"), mo.Some(false),
	))
	// Assert token is stripped on matched result.
	require.Len(t, matchedRes.Patches, 1)
	require.Equal(t, PatchUpdate, matchedRes.Patches[0].Op)
	assertNoToken(matchedRes.Patches[0].Entry.ToolArgs, "sfo_matched")

	// Act 3: orphan OutputToolResult with no prior ToolCall.
	orphanRes := p.Apply(makeToolEvent(
		3, 1, execution.ToolResult, "another_tool", "tc-orphan", "", "done", nestedArgs("sfo_orphan"), mo.Some(false),
	))
	// Assert token is stripped on orphan result.
	require.Len(t, orphanRes.Patches, 1)
	require.Equal(t, PatchAppend, orphanRes.Patches[0].Op)
	assertNoToken(orphanRes.Patches[0].Entry.ToolArgs, "sfo_orphan")

	// Act 4: empty string argument stays visible as "".
	emptyRes := p.Apply(makeToolEvent(
		4, 1, execution.ToolCall, "echo", "tc-empty", "", "",
		map[string]any{"empty_val": ""},
		mo.None[bool](),
	))
	// Assert empty string argument formats as quoted empty string.
	require.Equal(t, []ToolArgument{{Key: "empty_val", Value: `""`}}, emptyRes.Patches[0].Entry.ToolArgs)
}
