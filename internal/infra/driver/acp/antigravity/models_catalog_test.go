//go:build !integration

package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseModelThinkingCatalog verifies TSV parsing, canonical ordering, and base-model exclusion.
func TestParseModelThinkingCatalog(t *testing.T) {
	t.Parallel()

	// Arrange representative `agy models` output including non-TSV status lines and orchestrator names.
	const output = `Fetching available models...
gemini-4-neon-high	Gemini Neon (High)
gemini-4-neon-xhigh	Gemini Neon (XHigh)
gemini-4-neon-medium	Gemini Neon (Medium)
gemini-4-neon-low	Gemini Neon (Low)
gemini-4-carbon-medium	Gemini Carbon (Medium)
gemini-4-carbon-high	Gemini Carbon (High)
gemini-4-carbon-low	Gemini Carbon (Low)
gemini-helium-high	Gemini Helium (High)
gemini-helium-xhigh	Gemini Helium (XHigh)
gemini-helium-medium	Gemini Helium (Medium)
gemini-helium-low	Gemini Helium (Low)
gemini-4-hydrogen-high	Gemini Hydrogen (High)
gemini-4-hydrogen-xhigh	Gemini Hydrogen (XHigh)
gemini-4-hydrogen-medium	Gemini Hydrogen (Medium)
gemini-4-hydrogen-low	Gemini Hydrogen (Low)
gemini-pro-orchestrator-neon	Orchestrator (Neon)
gemini-pro-orchestrator	Orchestrator (Carbon)
claude-opus-5-5-low	Claude Opus 5.5 (Low)
claude-opus-5-5-medium	Claude Opus 5.5 (Medium)
claude-opus-5-5-high	Claude Opus 5.5 (High)
claude-sonnet-5-5-low	Claude Sonnet 5.5 (Low)
claude-sonnet-5-5-medium	Claude Sonnet 5.5 (Medium)
claude-sonnet-5-5-high	Claude Sonnet 5.5 (High)

`
	baseModels := []string{
		"gemini-4-neon",
		"gemini-4-carbon",
		"gemini-helium",
		"gemini-4-hydrogen",
		"gemini-pro-orchestrator-neon",
		"gemini-pro-orchestrator",
		"claude-opus-5-5",
		"claude-sonnet-5-5",
	}

	// Act by parsing TSV IDs and mapping them to base model thinking levels.
	ids := parseTSVModelIDs(output)
	got := parseModelThinkingCatalog(ids, baseModels)

	// Assert thinking levels are canonically ordered and orchestrator names produce no false levels.
	require.Equal(t, map[string][]string{
		"gemini-4-neon":     {"low", "medium", "high", "xhigh"},
		"gemini-4-carbon":   {"low", "medium", "high"},
		"gemini-helium":     {"low", "medium", "high", "xhigh"},
		"gemini-4-hydrogen": {"low", "medium", "high", "xhigh"},
		"claude-opus-5-5":   {"low", "medium", "high"},
		"claude-sonnet-5-5": {"low", "medium", "high"},
	}, got)
}
