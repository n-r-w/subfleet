//go:build !integration

package submission

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestModelTelemetry keeps optional capacity independent of model discovery.
func TestModelTelemetry(t *testing.T) {
	t.Parallel()
	// Arrange an inventory with an unusable token capacity.
	const raw = `{"models":[{"provider":"custom","id":"other","contextWindow":128000.5}]}`
	var registry nativeRegistry
	// Act through Pi's catalog decoder.
	err := json.Unmarshal([]byte(raw), &registry)
	// Assert the model remains selectable.
	require.NoError(t, err)
	require.Equal(t, "other", registry.Models[0].ID)
}

// TestSessionUsage distinguishes absent telemetry, explicit invalidation, and a known empty window.
func TestSessionUsage(t *testing.T) {
	t.Parallel()
	// Act and assert each stats response has a distinct effect.
	_, reported := sessionUsage(nil, 100)
	require.False(t, reported)
	cleared, reported := sessionUsage(jsontext.Value("null"), 100)
	require.True(t, reported)
	require.True(t, cleared.IsNone())
	empty, reported := sessionUsage(jsontext.Value("0"), 100)
	require.True(t, reported)
	require.Equal(t, mo.Some(int64(0)), empty.MustGet().UsedTokens)
}

// TestAssistantUsage includes cached tokens only when the total needs reconstruction.
func TestAssistantUsage(t *testing.T) {
	t.Parallel()
	// Arrange complete, partial, and unrelated native messages.
	const complete = `{"role":"assistant","usage":{"input":1,"output":2,"cacheRead":3,"cacheWrite":4}}`
	const zeroTotal = `{"role":"assistant","usage":{"totalTokens":0,"input":1,"output":2,"cacheRead":3,"cacheWrite":4}}`
	const aborted = `{"role":"assistant","stopReason":"aborted","usage":{"totalTokens":100}}`
	const failed = `{"role":"assistant","stopReason":"error","usage":{"totalTokens":100}}`
	const partial = `{"role":"assistant","usage":{"input":1}}`
	const tool = `{"role":"toolResult","usage":{"totalTokens":99}}`
	// Act and assert only the complete assistant message supplies an estimate.
	require.Equal(t, mo.Some(int64(10)), assistantUsage(jsontext.Value(complete), 100).MustGet().UsedTokens)
	require.True(t, assistantUsage(jsontext.Value(partial), 100).IsNone())
	require.True(t, assistantUsage(jsontext.Value(tool), 100).IsNone())
	require.True(t, assistantUsage(jsontext.Value(aborted), 100).IsNone())
	require.True(t, assistantUsage(jsontext.Value(failed), 100).IsNone())
	require.Equal(t, mo.Some(int64(10)), assistantUsage(jsontext.Value(zeroTotal), 100).MustGet().UsedTokens)
}
