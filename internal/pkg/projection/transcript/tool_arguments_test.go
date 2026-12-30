//go:build !integration

package transcript

import (
	"strings"
	"testing"
	"unicode/utf8"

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

// TestFormatToolArguments verifies canonical ordering and display spelling.
func TestFormatToolArguments(t *testing.T) {
	t.Parallel()
	// Arrange arguments with original key and newline spelling and an explicit empty string.
	args := map[string]any{"z": 12, "b  key": "one\r\ntwo", "a": ""}

	// Act by formatting the arguments.
	got := FormatToolArguments(args)

	// Assert canonical pairs and no display pairs for empty or absent maps.
	require.Equal(
		t,
		[]ToolArgument{{Key: "a", Value: `""`}, {Key: "b key", Value: "one\ntwo"}, {Key: "z", Value: "12"}},
		got,
	)
	require.Empty(t, FormatToolArguments(nil))
	require.Empty(t, FormatToolArguments(map[string]any{}))
}

// TestBuildToolPreview checks display precedence, whitespace, and the Unicode rune budget.
func TestBuildToolPreview(t *testing.T) {
	t.Parallel()
	// Arrange canonical sorted arguments and an oversized non-ASCII result.
	args := FormatToolArguments(map[string]any{"z": "one\r\ntwo", "a": ""})
	result := strings.Repeat("界", 201)

	// Act by building a preview from each input source.
	subjectPreview := BuildToolPreview(" subject\tfirst ", args, result, 200)
	argsPreview := BuildToolPreview(" \r\n", args, result, 200)
	blankValuePreview := BuildToolPreview("", FormatToolArguments(map[string]any{"space": " \n"}), result, 200)
	resultPreview := BuildToolPreview("", nil, " output\n only  ", 200)

	// Assert each fallback respects precedence and normalizes whitespace.
	require.Equal(t, "subject first", subjectPreview)
	require.Equal(t, `a: "", z: one two`, argsPreview)
	require.Equal(t, "space:", blankValuePreview)
	require.Equal(t, "output only", resultPreview)

	// Act by varying the rune budget around the truncation boundary.
	preview := BuildToolPreview("", nil, result, 200)
	exact := BuildToolPreview("", nil, result, 201)
	oneRune := BuildToolPreview("", nil, result, 1)
	zeroRunes := BuildToolPreview("", nil, result, 0)

	// Assert the ellipsis counts toward the limit and exact fits stay intact.
	require.Equal(t, 200, utf8.RuneCountInString(preview))
	require.Equal(t, strings.Repeat("界", 199)+"…", preview)
	require.Equal(t, result, exact)
	require.Equal(t, "…", oneRune)
	require.Empty(t, zeroRunes)
}
