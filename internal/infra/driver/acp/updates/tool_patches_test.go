//go:build !integration

package updates

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestToolInputSnapshots checks that each supplied object replaces the previous input until settlement.
func TestToolInputSnapshots(t *testing.T) {
	t.Parallel()
	// Arrange a partial call followed by two input snapshots.
	c := NewCoalescer(nil, nil, nil)
	const call = `{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"a","rawInput":{"path":"draft"}}}`
	const patch = `{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"a",`

	// Act: observe the call before any result is available.
	start := c.Handle(jsontext.Value(call), true)
	// Assert immediate visibility of the initial input.
	require.Len(t, start.Outputs, 1)
	require.Equal(t, "draft", start.Outputs[0].Args["path"])

	// Act: refine the input without producing extra calls, then settle without more arguments.
	require.Empty(
		t,
		c.Handle(jsontext.Value(patch+`"kind":"read","rawInput":{"path":"old","extra":true}}}`), true).Outputs,
	)
	require.Empty(t, c.Handle(jsontext.Value(patch+`"rawInput":{"path":"final"}}}`), true).Outputs)
	end := c.Handle(jsontext.Value(patch+`"status":"failed","rawInput":null}}`), true)
	// Assert only the latest object remains on the result, independently of the original event.
	require.Len(t, end.Outputs, 1)
	require.Equal(t, map[string]any{"path": "final"}, end.Outputs[0].Args)
	require.Equal(t, "final", end.Outputs[0].Subject)
	require.Equal(t, "read", end.Outputs[0].Tool)
	require.Empty(t, end.Outputs[0].Text)
	require.Equal(t, "draft", start.Outputs[0].Args["path"])
}

// TestLateCommandTarget checks a title first identifiable as the command on settlement.
func TestLateCommandTarget(t *testing.T) {
	t.Parallel()
	// Arrange an initial single-word title without arguments.
	c := NewCoalescer(nil, nil, nil)
	const call = `{"update":{"sessionUpdate":"tool_call","toolCallId":"a","kind":"execute","title":"pwd"}}`
	c.Handle(jsontext.Value(call), true)

	// Act when the final snapshot identifies that title as the target.
	const end = `{"update":{"sessionUpdate":"tool_call_update","toolCallId":"a",` +
		`"status":"completed","rawInput":{"command":"pwd"}}}`
	out := c.Handle(jsontext.Value(end), true)

	// Assert the result supplies a distinct operation and subject.
	require.Len(t, out.Outputs, 1)
	require.Equal(t, "execute", out.Outputs[0].Tool)
	require.Equal(t, "pwd", out.Outputs[0].Subject)
}

// TestToolContentFallback checks plain and structured results at both ACP completion points.
func TestToolContentFallback(t *testing.T) {
	t.Parallel()
	const object = `{"type":"terminal","terminalId":"standalone"}`
	const diff = `[{"type":"diff","path":"a.go","oldText":null,"newText":"new"}]`
	const annotated = `[{"type":"content","content":{"type":"text","text":"x","annotations":{"priority":1}}}]`
	const mixed = `[{"type":"text","text":"x"},{"type":"terminal","terminalId":"t"}]`
	for _, tc := range []struct{ name, content, want string }{
		{"diff", diff, diff},
		{"object", object, object},
		{"plain object", `{"type":"text","text":"plain"}`, "plain"},
		{"annotated", annotated, annotated},
		{"mixed", mixed, mixed},
		{"plain", `[{"type":"content","content":{"type":"text","text":"x"}},{"type":"text","text":"y"}]`, "x\ny"},
		{"empty", `[]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the same content for immediate completion and a separate status patch.
			c := NewCoalescer(nil, nil, nil)
			const start = `{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"a"`
			const patch = `{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"a"`
			// Act: receive an already completed call.
			out := c.Handle(jsontext.Value(start+`,"status":"completed","content":`+tc.content+`}}`), true)
			// Assert the fallback result follows the call.
			require.Len(t, out.Outputs, 2)
			assert.Equal(t, tc.want, out.Outputs[1].Text)

			// Act: replay the same ID in a new turn and receive content before failure.
			c.Reset()
			c.Handle(jsontext.Value(start+`}}`), true)
			c.Handle(jsontext.Value(patch+`,"content":`+tc.content+`}}`), true)
			end := c.Handle(jsontext.Value(patch+`,"status":"failed"}}`), true)
			// Assert the result survives a status-only patch.
			require.Len(t, end.Outputs, 1)
			require.Equal(t, tc.want, end.Outputs[0].Text)
		})
	}
}
